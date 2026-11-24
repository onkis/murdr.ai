package blaxelagent

// This file installs the current opencode binary in the Blaxel sandboxes that already exist.
//
// The binary comes from our opencode fork (anomalyco/opencode), not from the upstream installer.
// The fork makes `opencode run --format json` follow the child sessions that the `task` tool creates.
// Therefore, the work of a subagent reaches the Tiga message feed.
//
// `make push-agent-image` puts that binary in the agent base image, but a sandbox that exists never
// receives a new image. It keeps the opencode binary of its creation time, so an image rebuild reaches
// only new sandboxes. This file closes that gap without a rebuild.
//
// The binary comes from S3, because the server has no build artifact on disk. `make push-opencode`
// puts it there. An admin starts the update with POST /api/admin/update-opencode, which pushes an
// opencode-update job onto the SANDBOX_MAINTENANCE channel (see sandbox_maintenance.go).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sort"
	"strings"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

const (
	// opencodeS3KeyPrefix starts the object key of the linux binary under $S3_BUCKET;
	// the engine's architecture (x64 or arm64) completes it. It must agree with
	// OPENCODE_S3_KEY of the Makefile, which `make push-opencode` uploads.
	opencodeS3KeyPrefix = "bin/opencode-linux-"

	// opencodePoolScanLimit limits the pool rows that one run reads. The pool holds a small number of sandboxes.
	opencodePoolScanLimit = 500
)

// updateOpencodeAll installs the S3 opencode binary in each tracked sandbox.
// It returns an error if any sandbox failed.
//
// One transfer is approximately 133 MB, so the sandboxes run one after another. This does not slow a
// repeated run: a sandbox that already has this binary is skipped without a transfer.
func updateOpencodeAll(ctx context.Context) error {
	raw, wantSHA, err := opencodeBinaryFromS3(ctx)
	if err != nil {
		return err
	}

	targets, err := opencodeUpdateTargets()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		log.Print("opencode update: no sandboxes to update")
		return nil
	}

	var updated, current, skipped int
	var failures []string
	for _, name := range targets {
		result, err := UpdateSandboxOpencode(ctx, name, raw, wantSHA)
		switch {
		case result == OpencodeSkipped:
			skipped++
			log.Printf("opencode update: %s skipped: %v", name, err)
		case err != nil:
			failures = append(failures, name)
			log.Printf("opencode update: %s FAILED: %v", name, err)
		case result == OpencodeAlreadyCurrent:
			current++
			log.Printf("opencode update: %s already current", name)
		default:
			updated++
			log.Printf("opencode update: %s updated", name)
		}
	}

	log.Printf("opencode update: done — %d updated, %d already current, %d skipped, %d failed",
		updated, current, skipped, len(failures))

	if len(failures) > 0 {
		return fmt.Errorf("%d sandbox(es) failed: %s", len(failures), strings.Join(failures, ", "))
	}
	return nil
}

// opencodeBinaryFromS3 gets the binary and its full hexadecimal SHA-256.
// The caller reads both one time and uses them for each sandbox.
func opencodeBinaryFromS3(ctx context.Context) ([]byte, string, error) {
	opencodeS3Key := opencodeS3KeyPrefix + sandboxOpencodeArch(ctx)
	raw, err := readS3Object(ctx, opencodeS3Key)
	if err != nil {
		return nil, "", fmt.Errorf("read opencode binary from s3: %w; run `make push-opencode`", err)
	}
	if len(raw) == 0 {
		return nil, "", fmt.Errorf("s3 object %q is empty; run `make push-opencode`", opencodeS3Key)
	}
	sum := sha256.Sum256(raw)
	wantSHA := hex.EncodeToString(sum[:])
	log.Printf("opencode update: %s is %d bytes, sha256=%s", opencodeS3Key, len(raw), wantSHA)
	return raw, wantSHA, nil
}

// opencodeUpdateTargets returns the sandbox names to update, without duplicates and in a stable order.
//
// It collects two sets:
//   - The sandbox of each agent, from agent_configs.settings->>'sandbox_name'.
//   - The warm pool, from the kv_store rows with the sandboxPoolKeyPrefix prefix.
//
// The pool part overlaps with the hourly PoolDigestSyncWorker, which deletes a pool sandbox whose
// image digest differs from the current :latest. That worker replaces a pool sandbox within an hour
// of an image rebuild. This function only closes that interval.
func opencodeUpdateTargets() ([]string, error) {
	db := database.DB

	var agentNames []string
	if err := db.Model(&model.AgentConfig{}).
		Where("COALESCE(settings->>'sandbox_name', '') <> ''").
		Distinct().
		Pluck("settings->>'sandbox_name'", &agentNames).Error; err != nil {
		return nil, fmt.Errorf("list agent sandboxes: %w", err)
	}

	poolRows, err := model.KVEntriesByPrefix(db, sandboxPoolKeyPrefix, opencodePoolScanLimit)
	if err != nil {
		return nil, fmt.Errorf("list pool sandboxes: %w", err)
	}

	seen := map[string]bool{}
	targets := make([]string, 0, len(agentNames)+len(poolRows))
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		targets = append(targets, name)
	}
	for _, name := range agentNames {
		add(name)
	}
	for _, row := range poolRows {
		// The key holds the sandbox name. The value can add a ":sha256:<digest>" suffix, so the key is the reliable source.
		add(strings.TrimPrefix(row.Key, sandboxPoolKeyPrefix))
	}

	sort.Strings(targets)
	log.Printf("opencode update: %d agent sandbox(es), %d pool sandbox(es), %d unique",
		len(agentNames), len(poolRows), len(targets))
	return targets, nil
}
