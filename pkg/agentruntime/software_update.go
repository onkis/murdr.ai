package agentruntime

// This file upgrades the system and language packages in the sandboxes that already exist.
//
// A sandbox that exists never receives a new image, so it keeps the apt, pip, uv, and npm packages of
// its creation time. An admin starts this upgrade with POST /api/admin/update-sandbox-software, which
// pushes a software-update job onto the SANDBOX_MAINTENANCE channel (see sandbox_maintenance.go).
//
// The upgrade does not touch these items:
//   - The opencode binary. The opencode-update task installs it from S3.
//   - /root/.config/opencode/node_modules. @opencode-ai/plugin there must stay at OPENCODE_VERSION,
//     because a different version breaks each run (see infra/agent-base.Dockerfile).
//   - The Go toolchain, which is a pinned tarball, and the Claude Code and OpenHands CLIs.

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"tiga-bot/pkg/model"
)

// softwareUpdateTimeout limits the upgrade of one sandbox.
// apt and pip can be slow, so this value is larger than opencodeUpdateTimeout.
const softwareUpdateTimeout = 15 * time.Minute

// softwarePipPackages are the python libraries that the image bakes.
// The list must agree with the `pip install` step of infra/agent-base.Dockerfile.
var softwarePipPackages = []string{
	"pandas", "openpyxl", "requests", "lxml", "beautifulsoup4", "python-dateutil", "python-dotenv",
	"phonenumbers", "email-validator", "tldextract", "dnspython",
	"pypdf", "pdfplumber", "csvkit",
}

// SoftwareUpdateResult reports the outcome of one sandbox.
type SoftwareUpdateResult string

const (
	// SoftwareUpdated means that the upgrade script completed. apt and pip are idempotent, so this
	// result also covers a sandbox that was already current.
	SoftwareUpdated SoftwareUpdateResult = "updated"
	// SoftwareSkipped means that the sandbox does not run.
	SoftwareSkipped SoftwareUpdateResult = "skipped"
	// SoftwareFailed means that the script or the transport failed.
	SoftwareFailed SoftwareUpdateResult = "failed"
)

// softwareUpdateCmd returns the bash script that upgrades the packages of one sandbox.
//
// The process API does not give the environment of the image, so the script sets the variables itself.
// The dpkg lock timeout prevents a failure when an agent runs apt at the same time.
// --force-confold keeps each changed configuration file, so that apt never asks a question.
// `uv self update` fails if uv came from a different installer, and that failure must not stop the script.
func softwareUpdateCmd() string {
	lines := []string{
		"set -e",
		"export DEBIAN_FRONTEND=noninteractive PIP_BREAK_SYSTEM_PACKAGES=1 PIP_DISABLE_PIP_VERSION_CHECK=1 PIP_NO_CACHE_DIR=1",
		"export PATH=/usr/local/go/bin:/root/go/bin:/root/.local/bin:/usr/local/bin:/usr/bin:/bin",
		"apt-get -o DPkg::Lock::Timeout=120 update -qq",
		"apt-get -o DPkg::Lock::Timeout=120 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold upgrade -y -qq",
		"rm -rf /var/lib/apt/lists/*",
		"pip install -U " + strings.Join(softwarePipPackages, " "),
		"uv self update || true",
		"npm install -g npm@latest",
		// The pi agent, at the version this server expects. A sandbox created
		// before the image carried pi gets it here.
		"npm install -g --ignore-scripts --no-audit --no-fund " + piPackage + "@" + PiVersion,
		"npm cache clean --force",
	}
	return strings.Join(lines, "\n")
}

// updateSandboxSoftware upgrades the packages of one sandbox.
//
// The result is always valid. An error gives SoftwareFailed or SoftwareSkipped with the reason.
func updateSandboxSoftware(ctx context.Context, sandbox string) (SoftwareUpdateResult, error) {
	if sandbox == "" {
		return SoftwareFailed, fmt.Errorf("empty sandbox name")
	}
	if status := LiveStatus(ctx, sandbox); status != model.OH_AGENT_STATUS_RUNNING {
		return SoftwareSkipped, fmt.Errorf("sandbox %q does not run (status %d)", sandbox, status)
	}

	bx, err := sandboxClient()
	if err != nil {
		return SoftwareFailed, err
	}

	procName := "software-update-" + shortSandboxID(sandbox)
	code, err := runSandboxCmd(ctx, bx, sandbox, procName, softwareUpdateCmd(), softwareUpdateTimeout)
	if err != nil {
		return SoftwareFailed, fmt.Errorf("sandbox %q: %w", sandbox, err)
	}
	if code != 0 {
		out := logSandboxProcessOutput(ctx, bx, sandbox, procName)
		return SoftwareFailed, fmt.Errorf("sandbox %q: upgrade exited %d: %s", sandbox, code, snippet(out))
	}
	return SoftwareUpdated, nil
}

// updateSoftwareAll upgrades the packages of each agent sandbox and each warm-pool sandbox.
//
// It logs a sandbox failure and continues, so one faulty sandbox cannot stop the complete job.
// It returns an error only when it cannot list the sandboxes.
func updateSoftwareAll(ctx context.Context) error {
	targets, err := opencodeUpdateTargets()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		log.Print("software update: no sandboxes to update")
		return nil
	}

	var updated, skipped, failed int
	for _, name := range targets {
		result, err := updateSandboxSoftware(ctx, name)
		switch {
		case result == SoftwareSkipped:
			skipped++
			log.Printf("software update: %s skipped: %v", name, err)
		case err != nil:
			failed++
			log.Printf("software update: %s FAILED: %v", name, err)
		default:
			updated++
			log.Printf("software update: %s updated", name)
		}
	}

	log.Printf("software update: done — %d updated, %d skipped, %d failed", updated, skipped, failed)
	return nil
}
