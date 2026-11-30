package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/system"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/docker/go-connections/nat"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"gorm.io/gorm"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/sandboxd/api"
)

// A sandbox is one container on its own network, created through the Docker
// Engine API and run under the gVisor runtime (runsc). The layout below is the
// one that passed the isolation and restart tests recorded in
// docs/research/2026-11-23-sandbox-runtime-test-results.md:
//
//   - One network per sandbox, so sandboxes cannot reach each other. sandboxd
//     inside the sandbox has no authentication; the network is its only guard.
//   - The tiga-bot server and service containers ("peers") join each sandbox
//     network at fixed addresses. They reach the sandbox by container name.
//   - The sandbox is told the server's address with an extra hosts entry, because
//     Docker's name lookup does not work under gVisor.
//   - Addresses are fixed because Docker hands them out again in a different
//     order after a restart.
const (
	// sandboxRuntimeEnvVar names the container runtime for sandboxes, for example
	// "runsc" (gVisor) or "runc". It is also the on-switch: while it is unset,
	// sandboxClient returns an error and sandbox features turn themselves off,
	// which is how unit tests and a server with no engine run.
	sandboxRuntimeEnvVar = "SANDBOX_RUNTIME"
	// sandboxSubnetPoolEnvVar is the range sandbox networks are cut from.
	sandboxSubnetPoolEnvVar  = "SANDBOX_SUBNET_POOL"
	defaultSandboxSubnetPool = "10.201.0.0/16"
	// sandboxDNSEnvVar lists the resolvers the image entrypoint writes into
	// /etc/resolv.conf (comma separated).
	sandboxDNSEnvVar  = "SANDBOX_DNS"
	defaultSandboxDNS = "1.1.1.1"
	// sandboxServerPortEnvVar is the port the server container listens on.
	sandboxServerPortEnvVar  = "SANDBOX_SERVER_PORT"
	defaultSandboxServerPort = "3000"
	// sandboxSELinuxDisableEnvVar turns SELinux labelling off for sandboxes.
	// gVisor refuses to start on an enforcing SELinux host (Fedora, RHEL) without it.
	sandboxSELinuxDisableEnvVar = "SANDBOX_SELINUX_DISABLE"

	// sandboxLabel marks a sandbox's container and network; the value is the sandbox name.
	sandboxLabel = "tiga.sandbox"
	// sandboxPeerLabel marks the tiga-bot containers that talk to sandboxes; the
	// value is the peer's role. docker-compose.yml sets it.
	sandboxPeerLabel = "tiga.sandbox-peer"
	// sandboxInstanceLabel names the tiga-bot instance a sandbox belongs to.
	// Two instances can share one engine (a compose stack and a test run, say);
	// the reaper and the network reconcile only touch their own instance's sandboxes.
	sandboxInstanceLabel = "tiga.instance"
	peerRoleServer       = "server"

	// sandboxServerAlias is the name a sandbox uses for the server.
	sandboxServerAlias = "tiga-server"
	sandboxAPIPort     = api.Port
	sandboxNetPrefix   = "tiga-sbx-"

	// Each sandbox network is a /28. Host numbers inside it:
	sandboxSubnetBits = 28
	hostGateway       = 1
	hostServer        = 2
	// 3 was the background service, which is now part of the server. Sandbox
	// networks made before that still hold the address, so it stays unused.
	hostReserved = 3
	hostSandbox  = 4

	sandboxShmBytes  = 1 << 30 // headless Chromium needs a real /dev/shm
	sandboxPidsLimit = 2048
	// sandboxReadyTimeout bounds the wait for sandboxd after a start.
	sandboxReadyTimeout = 90 * time.Second
)

// engineAPI is the part of the Docker Engine client the sandbox code uses.
// *client.Client implements it; tests use a fake.
type engineAPI interface {
	Info(ctx context.Context) (system.Info, error)
	ContainerCreate(ctx context.Context, config *container.Config, hostConfig *container.HostConfig, networkingConfig *network.NetworkingConfig, platform *ocispec.Platform, containerName string) (container.CreateResponse, error)
	ContainerStart(ctx context.Context, containerID string, options container.StartOptions) error
	ContainerInspect(ctx context.Context, containerID string) (container.InspectResponse, error)
	ContainerList(ctx context.Context, options container.ListOptions) ([]container.Summary, error)
	ContainerRemove(ctx context.Context, containerID string, options container.RemoveOptions) error
	NetworkCreate(ctx context.Context, name string, options network.CreateOptions) (network.CreateResponse, error)
	NetworkList(ctx context.Context, options network.ListOptions) ([]network.Summary, error)
	NetworkConnect(ctx context.Context, networkID, containerID string, config *network.EndpointSettings) error
	NetworkDisconnect(ctx context.Context, networkID, containerID string, force bool) error
	NetworkRemove(ctx context.Context, networkID string) error
	ImageInspect(ctx context.Context, imageID string, inspectOpts ...client.ImageInspectOption) (image.InspectResponse, error)
	ImagePull(ctx context.Context, refStr string, options image.PullOptions) (io.ReadCloser, error)
}

// sandboxPeer is a tiga-bot container that joins sandbox networks.
type sandboxPeer struct {
	ID   string
	Role string
}

// sandboxSettings holds the environment-derived sandbox configuration.
type sandboxSettings struct {
	Runtime        string
	SubnetPool     netip.Prefix
	DNS            string
	ServerPort     string
	SELinuxDisable bool
	// Instance identifies this tiga-bot instance; see sandboxInstanceLabel.
	Instance string
}

// sandboxInstanceID is the id stored in the database the server uses: that
// database holds the agent configs that say which sandboxes are in use. With
// no database open (unit tests that fake the engine) it is "default".
//
// The id is remembered per database handle, so the first call is the only one
// that writes. Later calls may come from inside a transaction, where a write
// on another connection would wait for the lock that transaction holds.
func sandboxInstanceID() (string, error) {
	db := database.DB
	if db == nil {
		return "default", nil
	}
	instanceIDCache.Lock()
	defer instanceIDCache.Unlock()
	if instanceIDCache.db == db {
		return instanceIDCache.id, nil
	}
	id, err := model.InstanceID(db)
	if err != nil {
		return "", err
	}
	instanceIDCache.db, instanceIDCache.id = db, id
	return id, nil
}

var instanceIDCache struct {
	sync.Mutex
	db *gorm.DB
	id string
}

func loadSandboxSettings() (sandboxSettings, error) {
	s := sandboxSettings{
		Runtime:        strings.TrimSpace(os.Getenv(sandboxRuntimeEnvVar)),
		DNS:            envOr(sandboxDNSEnvVar, defaultSandboxDNS),
		ServerPort:     envOr(sandboxServerPortEnvVar, defaultSandboxServerPort),
		SELinuxDisable: isTruthy(os.Getenv(sandboxSELinuxDisableEnvVar)),
	}
	instance, err := sandboxInstanceID()
	if err != nil {
		return s, err
	}
	s.Instance = instance
	if s.Runtime == "" {
		return s, errors.New(sandboxRuntimeEnvVar + " is not set; set it to the container runtime for agent sandboxes (runsc for gVisor)")
	}
	pool, err := netip.ParsePrefix(envOr(sandboxSubnetPoolEnvVar, defaultSandboxSubnetPool))
	if err != nil || !pool.Addr().Is4() || pool.Bits() > sandboxSubnetBits {
		return s, fmt.Errorf("%s must be an IPv4 range of /%d or larger, for example %s", sandboxSubnetPoolEnvVar, sandboxSubnetBits, defaultSandboxSubnetPool)
	}
	s.SubnetPool = pool.Masked()
	return s, nil
}

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func isTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// sandboxLabels are the labels on a sandbox's container and network.
func (b *SandboxClient) sandboxLabels(sandbox string) map[string]string {
	return map[string]string{sandboxLabel: sandbox, sandboxInstanceLabel: b.cfg.Instance}
}

// ownSandboxes filters engine listings to this instance's sandboxes.
func (b *SandboxClient) ownSandboxes() filters.Args {
	return filters.NewArgs(
		filters.Arg("label", sandboxLabel),
		filters.Arg("label", sandboxInstanceLabel+"="+b.cfg.Instance),
	)
}

// sandboxNetworkName is the name of the network that belongs to a sandbox.
func sandboxNetworkName(sandbox string) string { return sandboxNetPrefix + sandbox }

// hostAddr returns the address with host number n inside subnet.
func hostAddr(subnet netip.Prefix, n int) netip.Addr {
	a := subnet.Masked().Addr()
	for i := 0; i < n; i++ {
		a = a.Next()
	}
	return a
}

// peerHost maps a peer role to its fixed host number, or 0 for an unknown role.
func peerHost(role string) int {
	switch role {
	case peerRoleServer:
		return hostServer
	}
	return 0
}

// nextFreeSubnet returns the first /28 in pool that overlaps none of used.
func nextFreeSubnet(pool netip.Prefix, used []netip.Prefix) (netip.Prefix, error) {
	step := 1 << (32 - sandboxSubnetBits)
	for cand := netip.PrefixFrom(pool.Masked().Addr(), sandboxSubnetBits); pool.Contains(cand.Addr()); {
		free := true
		for _, u := range used {
			if u.Overlaps(cand) {
				free = false
				break
			}
		}
		if free {
			return cand, nil
		}
		a := cand.Addr()
		for i := 0; i < step; i++ {
			a = a.Next()
		}
		if !a.IsValid() {
			break
		}
		cand = netip.PrefixFrom(a, sandboxSubnetBits)
	}
	return netip.Prefix{}, fmt.Errorf("no free sandbox subnet left in %s; widen %s or delete unused sandboxes", pool, sandboxSubnetPoolEnvVar)
}

// networkSubnet returns the first IPv4 subnet of a network.
func networkSubnet(n network.Summary) (netip.Prefix, bool) {
	for _, c := range n.IPAM.Config {
		if p, err := netip.ParsePrefix(c.Subnet); err == nil && p.Addr().Is4() {
			return p.Masked(), true
		}
	}
	return netip.Prefix{}, false
}

// newEngineClient connects to the Docker engine named by DOCKER_HOST, or the
// default socket.
func newEngineClient() (engineAPI, error) {
	return client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
}

// findSelfPeer returns this process's own container if it is a sandbox peer.
// Inside a container the hostname is the start of the container ID. A process
// that is not a peer (a test, or a server run directly on the host) reaches
// sandboxes through a port published on 127.0.0.1 instead.
func findSelfPeer(peers []sandboxPeer, hostname string) (sandboxPeer, bool) {
	if len(hostname) < 12 {
		return sandboxPeer{}, false
	}
	for _, p := range peers {
		if strings.HasPrefix(p.ID, hostname) {
			return p, true
		}
	}
	return sandboxPeer{}, false
}

// listPeers returns the running tiga-bot containers that join sandbox networks.
func (b *SandboxClient) listPeers(ctx context.Context) ([]sandboxPeer, error) {
	cs, err := b.eng.ContainerList(ctx, container.ListOptions{
		Filters: filters.NewArgs(filters.Arg("label", sandboxPeerLabel)),
	})
	if err != nil {
		return nil, fmt.Errorf("list sandbox peers: %w", err)
	}
	peers := make([]sandboxPeer, 0, len(cs))
	for _, c := range cs {
		if role := c.Labels[sandboxPeerLabel]; peerHost(role) != 0 {
			peers = append(peers, sandboxPeer{ID: c.ID, Role: role})
		}
	}
	return peers, nil
}

// connectPeer joins one peer to a sandbox network at its fixed address.
// A peer that is already connected is left as it is.
func (b *SandboxClient) connectPeer(ctx context.Context, networkID string, subnet netip.Prefix, p sandboxPeer) error {
	err := b.eng.NetworkConnect(ctx, networkID, p.ID, &network.EndpointSettings{
		IPAMConfig: &network.EndpointIPAMConfig{IPv4Address: hostAddr(subnet, peerHost(p.Role)).String()},
	})
	if err != nil && !isAlreadyConnected(err) {
		return fmt.Errorf("connect %s to sandbox network: %w", p.Role, err)
	}
	return nil
}

func isAlreadyConnected(err error) bool {
	return errdefs.IsConflict(err) || strings.Contains(err.Error(), "already exists") || strings.Contains(err.Error(), "already attached")
}

// ensureImage pulls ref only when the engine does not have it. A locally built
// image (make build-agent-image) is used as it is and never needs a registry.
func (b *SandboxClient) ensureImage(ctx context.Context, ref string) error {
	img, err := b.eng.ImageInspect(ctx, ref)
	if err == nil {
		return b.checkImage(ctx, ref, img)
	}
	if !errdefs.IsNotFound(err) {
		return fmt.Errorf("inspect image %q: %w", ref, err)
	}
	// A first pull of the agent image is several GB and can take minutes; the
	// create call waits for it, so say so in the log.
	log.Printf("sandbox image %q is not on the engine; pulling it (this can take minutes)", ref)
	reportSetupStage(ctx, SetupStageImage)
	pullStart := time.Now()
	rc, err := b.eng.ImagePull(ctx, ref, image.PullOptions{})
	if err != nil {
		return fmt.Errorf("pull image %q: %w", ref, err)
	}
	defer rc.Close()
	// The pull runs while the stream is read; an error arrives as its last message.
	if _, err := io.Copy(io.Discard, rc); err != nil {
		return fmt.Errorf("pull image %q: %w", ref, err)
	}
	img, err = b.eng.ImageInspect(ctx, ref)
	if err != nil {
		return fmt.Errorf("pull image %q: image is still missing: %w", ref, err)
	}
	log.Printf("sandbox image %q pulled in %s", ref, time.Since(pullStart).Round(time.Millisecond))
	return b.checkImage(ctx, ref, img)
}

// checkImage refuses an image a sandbox could not run from.
func (b *SandboxClient) checkImage(ctx context.Context, ref string, img image.InspectResponse) error {
	var labels map[string]string
	if img.Config != nil {
		labels = img.Config.Labels
	}
	if err := checkImageDaemon(ref, labels); err != nil {
		return err
	}
	return b.checkImageArch(ctx, ref, img.Architecture)
}

// sandboxdAPILabelValue is the api.ImageLabel value of an image this server can use.
var sandboxdAPILabelValue = strconv.Itoa(api.APIVersion)

// runsSandboxd reports whether an image or container with these labels runs
// sandboxd with the API this server speaks. A container has its image's labels.
func runsSandboxd(labels map[string]string) bool {
	return labels[api.ImageLabel] == sandboxdAPILabelValue
}

// checkImageDaemon refuses an image whose daemon this server cannot talk to.
// Without the check such a sandbox would be created and then never become ready.
func checkImageDaemon(ref string, labels map[string]string) error {
	if runsSandboxd(labels) {
		return nil
	}
	if got := labels[api.ImageLabel]; got != "" {
		return fmt.Errorf("image %q has sandboxd API %s but this server speaks API %s; rebuild it with `make build-agent-image`", ref, got, sandboxdAPILabelValue)
	}
	return fmt.Errorf("image %q has no sandboxd (it lacks the %s label): it was built before tiga-bot had its own sandbox daemon, or on a base image without it; rebuild it with `make build-agent-image`", ref, api.ImageLabel)
}

// checkImageArch refuses an image built for another CPU architecture than the
// engine's. Such a container fails at exec ("Exec format error") and, with the
// restart policy, restarts forever, so the create would only time out.
// An unknown architecture on either side passes.
func (b *SandboxClient) checkImageArch(ctx context.Context, ref, imageArch string) error {
	info, err := b.eng.Info(ctx)
	if err != nil {
		return nil
	}
	want, got := goArch(info.Architecture), goArch(imageArch)
	if want == "" || got == "" || want == got {
		return nil
	}
	return fmt.Errorf("image %q is built for %s but the sandbox engine runs %s; build it for this engine with `make build-agent-image` and set %s to that image", ref, got, want, agentImageEnvVar)
}

// goArch normalizes an architecture name from `docker info` or an image to Go's name.
func goArch(arch string) string {
	switch a := strings.ToLower(strings.TrimSpace(arch)); a {
	case "aarch64", "arm64":
		return "arm64"
	case "x86_64", "amd64":
		return "amd64"
	default:
		return a
	}
}

// ensureNetwork returns the sandbox's network, creating it with a free subnet
// when it does not exist. The server and the service can create sandboxes at
// the same time, so a subnet that was taken in between is skipped and the
// next one is tried.
func (b *SandboxClient) ensureNetwork(ctx context.Context, sandbox string) (id string, subnet netip.Prefix, err error) {
	name := sandboxNetworkName(sandbox)
	for attempt := 0; attempt < 8; attempt++ {
		nets, err := b.eng.NetworkList(ctx, network.ListOptions{})
		if err != nil {
			return "", netip.Prefix{}, fmt.Errorf("list networks: %w", err)
		}
		used := make([]netip.Prefix, 0, len(nets))
		for _, n := range nets {
			p, ok := networkSubnet(n)
			if n.Name == name {
				if !ok {
					return "", netip.Prefix{}, fmt.Errorf("sandbox network %q has no IPv4 subnet", name)
				}
				return n.ID, p, nil
			}
			if ok {
				used = append(used, p)
			}
		}
		cand, err := nextFreeSubnet(b.cfg.SubnetPool, used)
		if err != nil {
			return "", netip.Prefix{}, err
		}
		resp, err := b.eng.NetworkCreate(ctx, name, network.CreateOptions{
			Driver: "bridge",
			IPAM: &network.IPAM{Config: []network.IPAMConfig{{
				Subnet:  cand.String(),
				Gateway: hostAddr(cand, hostGateway).String(),
			}}},
			Labels: b.sandboxLabels(sandbox),
		})
		if err == nil {
			return resp.ID, cand, nil
		}
		if !errdefs.IsConflict(err) && !strings.Contains(err.Error(), "overlap") && !strings.Contains(err.Error(), "already exists") {
			return "", netip.Prefix{}, fmt.Errorf("create sandbox network %q: %w", name, err)
		}
	}
	return "", netip.Prefix{}, fmt.Errorf("create sandbox network %q: gave up after repeated subnet conflicts", name)
}

// CreateSandbox creates and starts the sandbox named `name` from `image` with
// `memoryMB` of RAM, and returns once sandboxd answers inside it.
// It returns nil if the sandbox already exists.
func (b *SandboxClient) CreateSandbox(ctx context.Context, name, imageRef string, memoryMB int64) (err error) {
	// One log line per step with the time since the start, so a slow or stuck
	// create shows which step it is in. The last line is the outcome.
	start := time.Now()
	step := func(format string, args ...any) {
		log.Printf("sandbox %q create [%s]: %s", name, time.Since(start).Round(time.Millisecond), fmt.Sprintf(format, args...))
	}
	step("start: image=%s runtime=%s networked=%t memory=%dMB", imageRef, b.cfg.Runtime, b.networked, memoryMB)
	defer func() {
		if err != nil {
			step("FAILED: %v", err)
		}
	}()

	if _, err := b.eng.ContainerInspect(ctx, name); err == nil {
		step("container already exists; nothing to do")
		return nil
	} else if !errdefs.IsNotFound(err) {
		return fmt.Errorf("create sandbox %q: %w", name, err)
	}
	if err := b.ensureImage(ctx, imageRef); err != nil {
		return fmt.Errorf("create sandbox %q: %w", name, err)
	}
	step("image ready")
	reportSetupStage(ctx, SetupStageContainer)
	netID, subnet, err := b.ensureNetwork(ctx, name)
	if err != nil {
		return fmt.Errorf("create sandbox %q: %w", name, err)
	}
	step("network ready: subnet=%s", subnet)

	init := true
	pids := int64(sandboxPidsLimit)
	memory := memoryMB << 20
	hostCfg := &container.HostConfig{
		Runtime: b.cfg.Runtime,
		Init:    &init,
		ShmSize: sandboxShmBytes,
		// Swap equal to memory means no swap: the limit is the real ceiling.
		Resources:     container.Resources{Memory: memory, MemorySwap: memory, PidsLimit: &pids},
		RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyAlways},
		ExtraHosts:    []string{sandboxServerAlias + ":" + hostAddr(subnet, hostServer).String()},
	}
	if b.cfg.SELinuxDisable {
		hostCfg.SecurityOpt = []string{"label=disable"}
	}
	cfg := &container.Config{
		Image:  imageRef,
		Labels: b.sandboxLabels(name),
		Env:    []string{sandboxDNSEnvVar + "=" + b.cfg.DNS},
	}
	if !b.networked {
		// No peer container to join the network: publish sandboxd on the
		// engine host's loopback, which other sandboxes cannot reach.
		port := nat.Port(sandboxAPIPort + "/tcp")
		cfg.ExposedPorts = nat.PortSet{port: {}}
		hostCfg.PortBindings = nat.PortMap{port: {{HostIP: "127.0.0.1", HostPort: "0"}}}
	}
	netCfg := &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{
		sandboxNetworkName(name): {
			NetworkID:  netID,
			IPAMConfig: &network.EndpointIPAMConfig{IPv4Address: hostAddr(subnet, hostSandbox).String()},
		},
	}}
	if _, err := b.eng.ContainerCreate(ctx, cfg, hostCfg, netCfg, nil, name); err != nil {
		if errdefs.IsConflict(err) {
			return nil // Created by a concurrent call.
		}
		return fmt.Errorf("create sandbox %q: %w", name, err)
	}
	if err := b.eng.ContainerStart(ctx, name, container.StartOptions{}); err != nil {
		return fmt.Errorf("start sandbox %q: %w", name, err)
	}
	step("container started")
	reportSetupStage(ctx, SetupStageRuntime)
	if b.networked {
		peers, err := b.listPeers(ctx)
		if err != nil {
			return fmt.Errorf("create sandbox %q: %w", name, err)
		}
		for _, p := range peers {
			if err := b.connectPeer(ctx, netID, subnet, p); err != nil {
				return fmt.Errorf("create sandbox %q: %w", name, err)
			}
		}
		step("joined by %d tiga-bot container(s)", len(peers))
	}
	if err := sandboxReady(ctx, b, name); err != nil {
		return fmt.Errorf("create sandbox %q: %w", name, err)
	}
	step("done: sandboxd answers; subnet=%s", subnet)
	return nil
}

// sandboxReady waits until sandboxd answers in the named sandbox. Tests replace it.
var sandboxReady = func(ctx context.Context, b *SandboxClient, name string) error {
	deadline := time.Now().Add(sandboxReadyTimeout)
	lastLog := time.Now()
	var last error
	for {
		base, err := b.sandboxURL(ctx, name)
		if err == nil {
			err = b.pingSandboxd(ctx, base)
		}
		if err == nil {
			return nil
		}
		last = err
		if time.Now().After(deadline) {
			return fmt.Errorf("sandboxd did not answer within %s (container %s): %w", sandboxReadyTimeout, b.containerStateSummary(ctx, name), last)
		}
		if time.Since(lastLog) >= sandboxReadyLogEvery {
			lastLog = time.Now()
			log.Printf("sandbox %q: still waiting for sandboxd (container %s): %v", name, b.containerStateSummary(ctx, name), err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// sandboxReadyLogEvery is how often the readiness wait logs that it is still waiting.
const sandboxReadyLogEvery = 10 * time.Second

// containerStateSummary describes a sandbox container's state for a log line:
// status, restart count and, when it has exited, the exit code and error.
// A container that keeps restarting points at a broken image or entrypoint.
func (b *SandboxClient) containerStateSummary(ctx context.Context, name string) string {
	info, err := b.eng.ContainerInspect(ctx, name)
	if err != nil {
		return "state unknown: " + err.Error()
	}
	if info.ContainerJSONBase == nil || info.State == nil {
		return "state unknown"
	}
	out := fmt.Sprintf("status=%s restarts=%d", info.State.Status, info.RestartCount)
	if info.State.ExitCode != 0 {
		out += fmt.Sprintf(" exit=%d", info.State.ExitCode)
	}
	if info.State.Error != "" {
		out += " error=" + info.State.Error
	}
	return out
}

// pingSandboxd checks that sandboxd answers at base and speaks this server's API.
func (b *SandboxClient) pingSandboxd(ctx context.Context, base string) error {
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := b.health(rctx, base)
	return err
}

// sandboxURL returns the base URL of sandboxd in the named sandbox.
// It returns ErrSandboxNotFound when the sandbox does not exist.
func (b *SandboxClient) sandboxURL(ctx context.Context, name string) (string, error) {
	in, err := b.eng.ContainerInspect(ctx, name)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return "", ErrSandboxNotFound
		}
		return "", fmt.Errorf("inspect sandbox %q: %w", name, err)
	}
	if b.networked {
		return "http://" + name + ":" + sandboxAPIPort, nil
	}
	if in.NetworkSettings != nil {
		// The host port is chosen again on every start, so read it each time.
		for _, bind := range in.NetworkSettings.Ports[nat.Port(sandboxAPIPort+"/tcp")] {
			if bind.HostPort != "" {
				return "http://127.0.0.1:" + bind.HostPort, nil
			}
		}
	}
	return "", fmt.Errorf("sandbox %q publishes no port and this process is not on its network; run tiga-bot with docker compose so it can join sandbox networks", name)
}

// GetSandbox returns nil if the sandbox exists.
// It returns ErrSandboxNotFound for a missing sandbox or another error for an engine failure.
func (b *SandboxClient) GetSandbox(ctx context.Context, name string) error {
	if _, err := b.eng.ContainerInspect(ctx, name); err != nil {
		if errdefs.IsNotFound(err) {
			return ErrSandboxNotFound
		}
		return fmt.Errorf("get sandbox %q: %w", name, err)
	}
	return nil
}

// sandboxStatusNotFound is the SandboxStatus value for a missing sandbox.
const sandboxStatusNotFound = "not-found"

// SandboxStatus returns the container state of the sandbox, such as "running",
// "restarting" or "exited". It returns "not-found" when the sandbox does not
// exist, so callers can map a missing sandbox without separate error handling.
func (b *SandboxClient) SandboxStatus(ctx context.Context, name string) (string, error) {
	in, err := b.eng.ContainerInspect(ctx, name)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return sandboxStatusNotFound, nil
		}
		return "", fmt.Errorf("sandbox status %q: %w", name, err)
	}
	if in.ContainerJSONBase == nil || in.State == nil {
		return "", fmt.Errorf("sandbox status %q: engine returned no state", name)
	}
	return string(in.State.Status), nil
}

// DeleteSandbox removes the sandbox's container and network.
// It is idempotent and returns nil for a missing sandbox.
func (b *SandboxClient) DeleteSandbox(ctx context.Context, name string) error {
	err := b.eng.ContainerRemove(ctx, name, container.RemoveOptions{Force: true, RemoveVolumes: true})
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("delete sandbox %q: %w", name, err)
	}
	netName := sandboxNetworkName(name)
	// A network with attached containers cannot be removed, so detach the peers first.
	if peers, perr := b.listPeers(ctx); perr == nil {
		for _, p := range peers {
			_ = b.eng.NetworkDisconnect(ctx, netName, p.ID, true)
		}
	}
	if err := b.eng.NetworkRemove(ctx, netName); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("delete sandbox %q: remove network: %w", name, err)
	}
	return nil
}

// sandboxImageID returns the ID of the image the named sandbox was created from.
func (b *SandboxClient) sandboxImageID(ctx context.Context, name string) (string, error) {
	in, err := b.eng.ContainerInspect(ctx, name)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return "", ErrSandboxNotFound
		}
		return "", fmt.Errorf("inspect sandbox %q: %w", name, err)
	}
	if in.ContainerJSONBase == nil {
		return "", fmt.Errorf("inspect sandbox %q: engine returned no image", name)
	}
	return in.Image, nil
}

// imageID returns the engine's current ID for an image reference.
func (b *SandboxClient) imageID(ctx context.Context, ref string) (string, error) {
	in, err := b.eng.ImageInspect(ctx, ref)
	if err != nil {
		return "", fmt.Errorf("inspect image %q: %w", ref, err)
	}
	return in.ID, nil
}

// engineSandbox is a sandbox as the engine knows it.
type engineSandbox struct {
	Name    string
	Created time.Time
}

// listEngineSandboxes returns every sandbox the engine holds a container or a
// network for. A sandbox whose container is gone but whose network remains is
// included, so the reaper can remove the leftover network.
func (b *SandboxClient) listEngineSandboxes(ctx context.Context) ([]engineSandbox, error) {
	byName := map[string]time.Time{}
	cs, err := b.eng.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: b.ownSandboxes(),
	})
	if err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	for _, c := range cs {
		if name := c.Labels[sandboxLabel]; name != "" {
			byName[name] = time.Unix(c.Created, 0)
		}
	}
	nets, err := b.eng.NetworkList(ctx, network.ListOptions{Filters: b.ownSandboxes()})
	if err != nil {
		return nil, fmt.Errorf("list sandbox networks: %w", err)
	}
	for _, n := range nets {
		name := n.Labels[sandboxLabel]
		if name == "" {
			continue
		}
		if _, ok := byName[name]; !ok {
			byName[name] = n.Created
		}
	}
	out := make([]engineSandbox, 0, len(byName))
	for name, created := range byName {
		out = append(out, engineSandbox{Name: name, Created: created})
	}
	return out, nil
}

// reconcilePeers joins this container to every sandbox network at its fixed
// address. `docker compose up --build` replaces the server and service
// containers, and a new container starts with none of the old one's network
// attachments, so each of them calls this at startup.
func (b *SandboxClient) reconcilePeers(ctx context.Context) (joined int, err error) {
	if !b.networked {
		return 0, nil
	}
	nets, err := b.eng.NetworkList(ctx, network.ListOptions{Filters: b.ownSandboxes()})
	if err != nil {
		return 0, fmt.Errorf("list sandbox networks: %w", err)
	}
	var firstErr error
	for _, n := range nets {
		subnet, ok := networkSubnet(n)
		if !ok {
			continue
		}
		if err := b.connectPeer(ctx, n.ID, subnet, b.self); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("network %s: %w", n.Name, err)
			}
			continue
		}
		joined++
	}
	return joined, firstErr
}

// ReconcileSandboxNetworks reconnects this process's container to every sandbox
// network. The server and the service call it once at startup. It does nothing
// when sandboxes are turned off or this process is not a compose container.
func ReconcileSandboxNetworks(ctx context.Context) {
	bx, err := sandboxClient()
	if err != nil {
		return
	}
	n, err := bx.reconcilePeers(ctx)
	if err != nil {
		log.Printf("⚠️ sandbox networks: joined %d, first failure: %v", n, err)
		return
	}
	if bx.networked {
		log.Printf("sandbox networks: %s joined %d", bx.self.Role, n)
	}
}

// SandboxesOff reports whether this process is configured without a sandbox
// runtime. That is a deliberate choice, for work on the app with no engine;
// agents cannot run in it.
func SandboxesOff() bool {
	return strings.TrimSpace(os.Getenv(sandboxRuntimeEnvVar)) == ""
}

// CheckSandboxEngine reports why agent sandboxes cannot run: the runtime is
// not configured, the engine is unreachable, or the engine does not have the
// configured runtime. Startup uses it to fail early with a clear message.
func CheckSandboxEngine(ctx context.Context) error {
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	info, err := bx.eng.Info(ctx)
	if err != nil {
		return fmt.Errorf("cannot reach the Docker engine (DOCKER_HOST or /var/run/docker.sock): %w", err)
	}
	if _, ok := info.Runtimes[bx.cfg.Runtime]; !ok {
		return fmt.Errorf("the Docker engine has no runtime %q (%s); run `make sandbox-host` to install gVisor, or set %s=runc to run sandboxes without it", bx.cfg.Runtime, sandboxRuntimeEnvVar, sandboxRuntimeEnvVar)
	}
	return nil
}

// sandboxServerBase is the URL a sandbox uses to call the tiga-bot server: the
// API (TIGA_BASE) and the LLM proxy. Sandboxes on a network the server has
// joined call it directly by its fixed address. Otherwise they use the public
// URLs, as a sandbox on another machine would.
func sandboxServerBase() (base string, direct bool) {
	bx, err := sandboxClient()
	if err != nil || !bx.networked {
		return "", false
	}
	return "http://" + sandboxServerAlias + ":" + bx.cfg.ServerPort, true
}
