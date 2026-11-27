package agentruntime

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"

	"tiga-bot/pkg/model"

	"github.com/google/uuid"
)

// agentImageEnvVar names the agent image that `make build-agent-image` built,
// for example tiga-bot-agent:latest.
const agentImageEnvVar = "AGENT_IMAGE"

// errNoAgentImage is returned when a sandbox needs the default image and
// AGENT_IMAGE is unset.
var errNoAgentImage = errors.New(agentImageEnvVar + " is not set; build the agent image with `make build-agent-image` and set " + agentImageEnvVar + " to the same name")

// DefaultSandboxImage supplies the image when AgentConfig.Settings.ContainerImage is empty.
// It is read from AGENT_IMAGE on each call; an empty result means no image is configured.
// The image contains opencode and skills, so it does not require a runtime bootstrap.
func DefaultSandboxImage() string {
	return strings.TrimSpace(os.Getenv(agentImageEnvVar))
}

// provisionMemoryMB is the fixed sandbox memory limit in MB.
const provisionMemoryMB = 4096

// statusUnknown means that LiveStatus received a temporary transport error.
// The caller keeps the cached status instead of replacing it.
const statusUnknown = -1

// ProvisionSandbox creates the sandbox for cfg and stores its name in cfg.Settings.SandboxName.
// The caller stores cfg.
// The function does nothing while sandboxes are turned off (SANDBOX_RUNTIME unset).
// Thus, development and test environments can create an agent without a container engine.
// This agent has no sandbox.
func ProvisionSandbox(ctx context.Context, cfg *model.AgentConfig) error {
	bx, err := sandboxClient()
	if err != nil {
		log.Printf("sandbox: provision skipped for %s: %v", cfg.ID, err)
		return nil
	}
	if cfg.Settings.SandboxName == "" {
		cfg.Settings.SandboxName = "oh-" + uuid.NewString()
	}
	image := cfg.Settings.ContainerImage
	if image == "" {
		image = DefaultSandboxImage()
	}
	if image == "" {
		return errNoAgentImage
	}
	return bx.CreateSandbox(ctx, cfg.Settings.SandboxName, image, provisionMemoryMB)
}

// DeleteSandbox deletes the named sandbox.
// It does nothing when name is empty or the client is unavailable.
func DeleteSandbox(ctx context.Context, name string) error {
	if name == "" {
		return nil
	}
	bx, err := sandboxClient()
	if err != nil {
		return nil
	}
	return bx.DeleteSandbox(ctx, name)
}

// LiveStatus gets the live sandbox state and maps it to an OH_AGENT_STATUS_* value.
// A missing sandbox or unavailable client maps to NOTFOUND.
// A temporary transport error returns statusUnknown, so the caller can keep its cached value.
func LiveStatus(ctx context.Context, name string) int {
	if name == "" {
		return model.OH_AGENT_STATUS_NOTFOUND
	}
	bx, err := sandboxClient()
	if err != nil {
		return model.OH_AGENT_STATUS_NOTFOUND
	}
	raw, err := bx.SandboxStatus(ctx, name)
	if err != nil {
		return statusUnknown
	}
	return MapSandboxStatus(raw)
}

// MapSandboxStatus maps a container state from SandboxStatus to an OH_AGENT_STATUS_* value.
func MapSandboxStatus(raw string) int {
	switch strings.ToLower(raw) {
	case "running":
		return model.OH_AGENT_STATUS_RUNNING
	case "created", "restarting":
		return model.OH_AGENT_STATUS_STARTING
	case "exited", "dead":
		return model.OH_AGENT_STATUS_ERRORED
	case "removing":
		return model.OH_AGENT_STATUS_DELETING
	case "paused":
		return model.OH_AGENT_STATUS_DEACTIVATED
	case sandboxStatusNotFound, "":
		return model.OH_AGENT_STATUS_NOTFOUND
	default:
		// Treat an unknown state as starting instead of errored.
		return model.OH_AGENT_STATUS_STARTING
	}
}
