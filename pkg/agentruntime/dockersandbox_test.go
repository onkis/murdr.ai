package agentruntime

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/system"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/docker/go-connections/nat"
	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/sandboxd/api"
)

// fakeEngine is an in-memory Docker engine for the calls the sandbox code makes.
type fakeEngine struct {
	containers map[string]*fakeContainer // by name
	networks   map[string]*fakeNetwork   // by name
	images     map[string]string         // ref -> ID
	pulled     []string
	engineArch string            // reported by Info
	imageArch  map[string]string // ref -> architecture
	connects   []fakeConnect
	// hostPorts maps a container name to the loopback port its sandboxd is
	// published on, for tests that put a real HTTP server behind a sandbox.
	hostPorts map[string]string
	// legacyImages are images built before sandboxd: they lack its label.
	legacyImages map[string]bool
}

// imageLabels returns the labels of an image. Every image runs sandboxd
// unless the test listed it in legacyImages.
func (f *fakeEngine) imageLabels(ref string) map[string]string {
	if f.legacyImages[ref] {
		return map[string]string{}
	}
	return map[string]string{api.ImageLabel: sandboxdAPILabelValue}
}

// containerLabels returns a container's labels as the engine reports them:
// its own plus those of its image.
func (f *fakeEngine) containerLabels(c *fakeContainer) map[string]string {
	out := f.imageLabels(c.cfg.Image)
	for k, v := range c.cfg.Labels {
		out[k] = v
	}
	return out
}

type fakeContainer struct {
	id      string
	cfg     *container.Config
	host    *container.HostConfig
	net     *network.NetworkingConfig
	state   string
	created time.Time
}

type fakeNetwork struct {
	id      string
	subnet  string
	labels  map[string]string
	created time.Time
	members map[string]bool
}

type fakeConnect struct{ network, container, ip string }

func newFakeEngine() *fakeEngine {
	return &fakeEngine{
		containers: map[string]*fakeContainer{},
		networks:   map[string]*fakeNetwork{},
		images:     map[string]string{},
	}
}

type notFoundErr struct{ error }

func (notFoundErr) NotFound() {}

func missing(what string) error { return notFoundErr{errors.New("no such " + what)} }

func (f *fakeEngine) addPeer(id, role string) {
	f.containers["peer-"+role] = &fakeContainer{
		id:    id,
		cfg:   &container.Config{Labels: map[string]string{sandboxPeerLabel: role}},
		state: "running",
	}
}

func (f *fakeEngine) Info(context.Context) (system.Info, error) {
	return system.Info{Architecture: f.engineArch}, nil
}

func (f *fakeEngine) ContainerCreate(_ context.Context, cfg *container.Config, host *container.HostConfig, netCfg *network.NetworkingConfig, _ *ocispec.Platform, name string) (container.CreateResponse, error) {
	f.containers[name] = &fakeContainer{id: "id-" + name, cfg: cfg, host: host, net: netCfg, state: "created", created: time.Now()}
	return container.CreateResponse{ID: "id-" + name}, nil
}

func (f *fakeEngine) ContainerStart(_ context.Context, name string, _ container.StartOptions) error {
	c, ok := f.containers[name]
	if !ok {
		return missing("container")
	}
	c.state = "running"
	return nil
}

func (f *fakeEngine) ContainerInspect(_ context.Context, name string) (container.InspectResponse, error) {
	c, ok := f.containers[name]
	if !ok {
		return container.InspectResponse{}, missing("container")
	}
	settings := &container.NetworkSettings{}
	if port := f.hostPorts[name]; port != "" {
		settings.Ports = nat.PortMap{nat.Port(sandboxAPIPort + "/tcp"): {{HostIP: "127.0.0.1", HostPort: port}}}
	}
	return container.InspectResponse{
		ContainerJSONBase: &container.ContainerJSONBase{
			ID:    c.id,
			Image: f.images[c.cfg.Image],
			State: &container.State{Status: container.ContainerState(c.state)},
		},
		Config:          c.cfg,
		NetworkSettings: settings,
	}, nil
}

func hasLabels(labels map[string]string, opts interface{ Get(string) []string }) bool {
	for _, want := range opts.Get("label") {
		k, v, hasValue := strings.Cut(want, "=")
		got, ok := labels[k]
		if !ok || (hasValue && got != v) {
			return false
		}
	}
	return true
}

func (f *fakeEngine) ContainerList(_ context.Context, o container.ListOptions) ([]container.Summary, error) {
	var out []container.Summary
	for _, c := range f.containers {
		labels := f.containerLabels(c)
		if !hasLabels(labels, o.Filters) || (!o.All && c.state != "running") {
			continue
		}
		out = append(out, container.Summary{ID: c.id, Labels: labels, Created: c.created.Unix()})
	}
	return out, nil
}

func (f *fakeEngine) ContainerRemove(_ context.Context, name string, _ container.RemoveOptions) error {
	if _, ok := f.containers[name]; !ok {
		return missing("container")
	}
	delete(f.containers, name)
	return nil
}

func (f *fakeEngine) NetworkCreate(_ context.Context, name string, o network.CreateOptions) (network.CreateResponse, error) {
	f.networks[name] = &fakeNetwork{id: "net-" + name, subnet: o.IPAM.Config[0].Subnet, labels: o.Labels, created: time.Now(), members: map[string]bool{}}
	return network.CreateResponse{ID: "net-" + name}, nil
}

func (f *fakeEngine) NetworkList(_ context.Context, o network.ListOptions) ([]network.Summary, error) {
	var out []network.Summary
	for name, n := range f.networks {
		if !hasLabels(n.labels, o.Filters) {
			continue
		}
		out = append(out, network.Summary{
			Name: name, ID: n.id, Labels: n.labels, Created: n.created,
			IPAM: network.IPAM{Config: []network.IPAMConfig{{Subnet: n.subnet}}},
		})
	}
	return out, nil
}

func (f *fakeEngine) netByRef(ref string) (*fakeNetwork, bool) {
	if n, ok := f.networks[ref]; ok {
		return n, true
	}
	for _, n := range f.networks {
		if n.id == ref {
			return n, true
		}
	}
	return nil, false
}

func (f *fakeEngine) NetworkConnect(_ context.Context, netRef, containerID string, s *network.EndpointSettings) error {
	n, ok := f.netByRef(netRef)
	if !ok {
		return missing("network")
	}
	if n.members[containerID] {
		return errdefs.Conflict(errors.New("endpoint already exists in network"))
	}
	n.members[containerID] = true
	f.connects = append(f.connects, fakeConnect{network: n.id, container: containerID, ip: s.IPAMConfig.IPv4Address})
	return nil
}

func (f *fakeEngine) NetworkDisconnect(_ context.Context, netRef, containerID string, _ bool) error {
	if n, ok := f.netByRef(netRef); ok {
		delete(n.members, containerID)
	}
	return nil
}

func (f *fakeEngine) NetworkRemove(_ context.Context, ref string) error {
	n, ok := f.netByRef(ref)
	if !ok {
		return missing("network")
	}
	if len(n.members) > 0 {
		return errors.New("network has active endpoints")
	}
	for name, cand := range f.networks {
		if cand == n {
			delete(f.networks, name)
		}
	}
	return nil
}

func (f *fakeEngine) ImageInspect(_ context.Context, ref string, _ ...client.ImageInspectOption) (image.InspectResponse, error) {
	id, ok := f.images[ref]
	if !ok {
		return image.InspectResponse{}, missing("image")
	}
	cfg := &dockerspec.DockerOCIImageConfig{}
	cfg.Labels = f.imageLabels(ref)
	return image.InspectResponse{ID: id, Architecture: f.imageArch[ref], Config: cfg}, nil
}

func (f *fakeEngine) ImagePull(_ context.Context, ref string, _ image.PullOptions) (io.ReadCloser, error) {
	f.pulled = append(f.pulled, ref)
	f.images[ref] = "sha256:pulled"
	return io.NopCloser(strings.NewReader("{}")), nil
}

// newTestSandboxClient returns a client on a fake engine. networkedAs names the
// peer role this process plays, or "" for a process outside compose.
func newTestSandboxClient(t *testing.T, networkedAs string) (*SandboxClient, *fakeEngine) {
	t.Helper()
	eng := newFakeEngine()
	eng.images["agent:test"] = "sha256:aaa"
	b := newSandboxClient(eng, sandboxSettings{
		Runtime:    "runsc",
		SubnetPool: netip.MustParsePrefix("10.201.0.0/16"),
		DNS:        "1.1.1.1",
		ServerPort: "3000",
		Instance:   "inst-a",
	})
	if networkedAs != "" {
		eng.addPeer("serverid000000000000", peerRoleServer)
		eng.addPeer("serviceid00000000000", peerRoleService)
		b.networked = true
		b.self = sandboxPeer{ID: map[string]string{peerRoleServer: "serverid000000000000", peerRoleService: "serviceid00000000000"}[networkedAs], Role: networkedAs}
	}
	prev := sandboxReady
	sandboxReady = func(context.Context, *SandboxClient, string) error { return nil }
	t.Cleanup(func() { sandboxReady = prev })
	return b, eng
}

func TestNextFreeSubnet(t *testing.T) {
	pool := netip.MustParsePrefix("10.201.0.0/24")
	got, err := nextFreeSubnet(pool, nil)
	require.NoError(t, err)
	assert.Equal(t, "10.201.0.0/28", got.String())

	used := []netip.Prefix{
		netip.MustParsePrefix("10.201.0.0/28"),
		netip.MustParsePrefix("10.201.0.16/28"),
		netip.MustParsePrefix("172.17.0.0/16"), // unrelated network
	}
	got, err = nextFreeSubnet(pool, used)
	require.NoError(t, err)
	assert.Equal(t, "10.201.0.32/28", got.String())

	// A wider network that covers part of the pool blocks every /28 inside it.
	got, err = nextFreeSubnet(pool, []netip.Prefix{netip.MustParsePrefix("10.201.0.0/25")})
	require.NoError(t, err)
	assert.Equal(t, "10.201.0.128/28", got.String())

	_, err = nextFreeSubnet(netip.MustParsePrefix("10.201.0.0/28"), used)
	require.Error(t, err, "a full pool must fail, not wrap around")
	assert.Contains(t, err.Error(), sandboxSubnetPoolEnvVar)
}

func TestHostAddrAndPeerHost(t *testing.T) {
	subnet := netip.MustParsePrefix("10.201.3.16/28")
	assert.Equal(t, "10.201.3.17", hostAddr(subnet, hostGateway).String())
	assert.Equal(t, "10.201.3.18", hostAddr(subnet, peerHost(peerRoleServer)).String())
	assert.Equal(t, "10.201.3.19", hostAddr(subnet, peerHost(peerRoleService)).String())
	assert.Equal(t, "10.201.3.20", hostAddr(subnet, hostSandbox).String())
	assert.Zero(t, peerHost("other"))
}

func TestLoadSandboxSettings(t *testing.T) {
	t.Setenv(sandboxRuntimeEnvVar, "")
	_, err := loadSandboxSettings()
	require.Error(t, err, "an unset runtime turns sandboxes off")

	t.Setenv(sandboxRuntimeEnvVar, "runsc")
	t.Setenv(sandboxSubnetPoolEnvVar, "")
	t.Setenv(sandboxDNSEnvVar, "")
	s, err := loadSandboxSettings()
	require.NoError(t, err)
	assert.Equal(t, "runsc", s.Runtime)
	assert.Equal(t, defaultSandboxSubnetPool, s.SubnetPool.String())
	assert.Equal(t, defaultSandboxDNS, s.DNS)

	t.Setenv(sandboxSubnetPoolEnvVar, "10.9.0.0/30")
	_, err = loadSandboxSettings()
	require.Error(t, err, "a pool smaller than one sandbox network is rejected")
}

func TestFindSelfPeer(t *testing.T) {
	peers := []sandboxPeer{{ID: "abcdef0123456789", Role: peerRoleServer}}
	got, ok := findSelfPeer(peers, "abcdef012345")
	require.True(t, ok)
	assert.Equal(t, peerRoleServer, got.Role)
	_, ok = findSelfPeer(peers, "mikes-macbook")
	assert.False(t, ok, "a host process is not a peer")
	_, ok = findSelfPeer(peers, "abc")
	assert.False(t, ok, "a short hostname must not match by prefix")
}

func TestCreateSandbox_Networked(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleServer)
	ctx := context.Background()
	require.NoError(t, b.CreateSandbox(ctx, "oh-one", "agent:test", 4096))

	c := eng.containers["oh-one"]
	require.NotNil(t, c)
	assert.Equal(t, "running", c.state)
	assert.Equal(t, "runsc", c.host.Runtime)
	assert.True(t, *c.host.Init)
	assert.EqualValues(t, 4096<<20, c.host.Memory)
	assert.Equal(t, c.host.Memory, c.host.MemorySwap, "swap equal to memory means no swap")
	assert.EqualValues(t, 1<<30, c.host.ShmSize)
	assert.EqualValues(t, "always", c.host.RestartPolicy.Name)
	assert.Empty(t, c.host.PortBindings, "a networked sandbox publishes nothing")
	assert.Equal(t, []string{"tiga-server:10.201.0.2"}, c.host.ExtraHosts)
	assert.Contains(t, c.cfg.Env, "SANDBOX_DNS=1.1.1.1")
	assert.Equal(t, "oh-one", c.cfg.Labels[sandboxLabel])
	assert.Equal(t, "inst-a", c.cfg.Labels[sandboxInstanceLabel])
	assert.Equal(t, "10.201.0.4", c.net.EndpointsConfig["tiga-sbx-oh-one"].IPAMConfig.IPv4Address)

	n := eng.networks["tiga-sbx-oh-one"]
	require.NotNil(t, n)
	assert.Equal(t, "10.201.0.0/28", n.subnet)
	assert.ElementsMatch(t, []fakeConnect{
		{network: n.id, container: "serverid000000000000", ip: "10.201.0.2"},
		{network: n.id, container: "serviceid00000000000", ip: "10.201.0.3"},
	}, eng.connects)
	assert.Empty(t, eng.pulled, "a local image is not pulled")

	// A second sandbox gets the next subnet and its own server address.
	require.NoError(t, b.CreateSandbox(ctx, "oh-two", "agent:test", 4096))
	assert.Equal(t, "10.201.0.16/28", eng.networks["tiga-sbx-oh-two"].subnet)
	assert.Equal(t, []string{"tiga-server:10.201.0.18"}, eng.containers["oh-two"].host.ExtraHosts)

	// Creating an existing sandbox is a no-op.
	before := len(eng.connects)
	require.NoError(t, b.CreateSandbox(ctx, "oh-one", "agent:test", 4096))
	assert.Len(t, eng.connects, before)

	url, err := b.sandboxURL(ctx, "oh-one")
	require.NoError(t, err)
	assert.Equal(t, "http://oh-one:8080", url)
}

func TestCreateSandbox_NotNetworkedPublishesLoopbackPort(t *testing.T) {
	b, eng := newTestSandboxClient(t, "")
	require.NoError(t, b.CreateSandbox(context.Background(), "oh-host", "agent:test", 2048))
	c := eng.containers["oh-host"]
	binds := c.host.PortBindings["8080/tcp"]
	require.Len(t, binds, 1)
	assert.Equal(t, "127.0.0.1", binds[0].HostIP, "never publish sandboxd on a routable address")
	assert.Empty(t, eng.connects)
}

func TestCreateSandbox_PullsMissingImage(t *testing.T) {
	b, eng := newTestSandboxClient(t, "")
	require.NoError(t, b.CreateSandbox(context.Background(), "oh-pull", "registry.example/agent:v2", 4096))
	assert.Equal(t, []string{"registry.example/agent:v2"}, eng.pulled)
}

func TestSandboxStatusAndNotFound(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleService)
	ctx := context.Background()

	st, err := b.SandboxStatus(ctx, "oh-none")
	require.NoError(t, err)
	assert.Equal(t, sandboxStatusNotFound, st)
	assert.ErrorIs(t, b.GetSandbox(ctx, "oh-none"), ErrSandboxNotFound)
	_, err = b.sandboxURL(ctx, "oh-none")
	assert.ErrorIs(t, err, ErrSandboxNotFound)
	_, err = b.GetProcess(ctx, "oh-none", "any")
	assert.ErrorIs(t, err, ErrSandboxNotFound)

	require.NoError(t, b.CreateSandbox(ctx, "oh-up", "agent:test", 4096))
	st, err = b.SandboxStatus(ctx, "oh-up")
	require.NoError(t, err)
	assert.Equal(t, "running", st)
	eng.containers["oh-up"].state = "restarting"
	st, _ = b.SandboxStatus(ctx, "oh-up")
	assert.Equal(t, "restarting", st)
}

func TestDeleteSandbox_RemovesContainerAndNetwork(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleServer)
	ctx := context.Background()
	require.NoError(t, b.CreateSandbox(ctx, "oh-del", "agent:test", 4096))

	require.NoError(t, b.DeleteSandbox(ctx, "oh-del"))
	assert.NotContains(t, eng.containers, "oh-del")
	assert.NotContains(t, eng.networks, "tiga-sbx-oh-del", "peers must be detached so the network can go")

	require.NoError(t, b.DeleteSandbox(ctx, "oh-del"), "deleting a missing sandbox is not an error")
}

func TestReconcilePeers_JoinsOwnInstanceNetworksOnly(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleServer)
	ctx := context.Background()
	require.NoError(t, b.CreateSandbox(ctx, "oh-a", "agent:test", 4096))
	require.NoError(t, b.CreateSandbox(ctx, "oh-b", "agent:test", 4096))
	// Another instance's sandbox network on the same engine.
	eng.networks["tiga-sbx-oh-other"] = &fakeNetwork{id: "net-other", subnet: "10.201.9.0/28", members: map[string]bool{},
		labels: map[string]string{sandboxLabel: "oh-other", sandboxInstanceLabel: "inst-b"}}

	// A replaced server container starts with no attachments.
	const newServer = "newserver00000000000"
	delete(eng.containers, "peer-"+peerRoleServer)
	eng.addPeer(newServer, peerRoleServer)
	b.self = sandboxPeer{ID: newServer, Role: peerRoleServer}
	eng.connects = nil

	joined, err := b.reconcilePeers(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, joined)
	assert.ElementsMatch(t, []fakeConnect{
		{network: "net-tiga-sbx-oh-a", container: newServer, ip: "10.201.0.2"},
		{network: "net-tiga-sbx-oh-b", container: newServer, ip: "10.201.0.18"},
	}, eng.connects)

	// Running it again changes nothing and is not an error.
	joined, err = b.reconcilePeers(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, joined)
	assert.Len(t, eng.connects, 2)
}

func TestReapOrphans(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleService)
	ctx := context.Background()
	for _, name := range []string{"oh-agent", "oh-pool", "oh-orphan", "oh-new"} {
		require.NoError(t, b.CreateSandbox(ctx, name, "agent:test", 4096))
	}
	old := time.Now().Add(-3 * time.Hour)
	for _, name := range []string{"oh-agent", "oh-pool", "oh-orphan"} {
		eng.containers[name].created = old
	}
	// A leftover network whose container is already gone.
	eng.networks["tiga-sbx-oh-netonly"] = &fakeNetwork{id: "net-only", subnet: "10.201.8.0/28", created: old, members: map[string]bool{},
		labels: map[string]string{sandboxLabel: "oh-netonly", sandboxInstanceLabel: "inst-a"}}
	// Another instance's old sandbox must be left alone.
	eng.containers["oh-foreign"] = &fakeContainer{id: "id-foreign", state: "running", created: old,
		cfg: &container.Config{Labels: map[string]string{sandboxLabel: "oh-foreign", sandboxInstanceLabel: "inst-b"}}}

	prev := reaperReferenced
	t.Cleanup(func() { reaperReferenced = prev })
	reaperReferenced = func() ([]string, error) { return []string{"oh-agent", "oh-pool"}, nil }

	n, err := b.reapOrphans(ctx, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.NotContains(t, eng.containers, "oh-orphan")
	assert.NotContains(t, eng.networks, "tiga-sbx-oh-orphan")
	assert.NotContains(t, eng.networks, "tiga-sbx-oh-netonly")
	for _, kept := range []string{"oh-agent", "oh-pool", "oh-new", "oh-foreign"} {
		assert.Contains(t, eng.containers, kept)
	}

	// If the names in use cannot be read, nothing is deleted.
	require.NoError(t, b.CreateSandbox(ctx, "oh-orphan2", "agent:test", 4096))
	eng.containers["oh-orphan2"].created = old
	reaperReferenced = func() ([]string, error) { return nil, errors.New("db down") }
	n, err = b.reapOrphans(ctx, time.Now())
	require.Error(t, err)
	assert.Zero(t, n)
	assert.Contains(t, eng.containers, "oh-orphan2")
}

func TestOpencodeArch(t *testing.T) {
	assert.Equal(t, "arm64", opencodeArch("aarch64"))
	assert.Equal(t, "arm64", opencodeArch("arm64"))
	assert.Equal(t, "x64", opencodeArch("x86_64"))
	assert.Equal(t, "x64", opencodeArch(""))
}

func TestEnsureImageRefusesOtherArchitecture(t *testing.T) {
	eng := newFakeEngine()
	eng.engineArch = "aarch64"
	eng.images["amd:v1"] = "sha256:a"
	eng.images["arm:v1"] = "sha256:b"
	eng.imageArch = map[string]string{"amd:v1": "amd64", "arm:v1": "arm64"}
	b := &SandboxClient{eng: eng}

	err := b.ensureImage(context.Background(), "amd:v1")
	if err == nil || !strings.Contains(err.Error(), "built for amd64") || !strings.Contains(err.Error(), "runs arm64") {
		t.Fatalf("want an architecture error, got %v", err)
	}
	if err := b.ensureImage(context.Background(), "arm:v1"); err != nil {
		t.Fatalf("matching architecture: %v", err)
	}
	// An image that reports no architecture passes.
	eng.images["unknown:v1"] = "sha256:c"
	if err := b.ensureImage(context.Background(), "unknown:v1"); err != nil {
		t.Fatalf("unknown architecture: %v", err)
	}
}
