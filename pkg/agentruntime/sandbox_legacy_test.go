package agentruntime

import (
	"context"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

// addLegacySandbox puts a sandbox on the fake engine as an old server left it:
// running, labelled as this instance's, from an image without sandboxd.
func addLegacySandbox(b *SandboxClient, eng *fakeEngine, name string) time.Time {
	created := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	eng.containers[name] = &fakeContainer{
		id:      "old-" + name,
		cfg:     &container.Config{Image: "agent:old", Labels: b.sandboxLabels(name)},
		state:   "running",
		created: created,
	}
	return created
}

func seedSandboxAgent(t *testing.T, sandbox, image string) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId: uuid.New(), UserId: uuid.New(), Name: "legacy-" + uuid.NewString()[:6], Status: model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{SandboxName: sandbox, ContainerImage: image},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

func TestCreateSandbox_RefusesImageWithoutSandboxd(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleService)
	eng.images["agent:old"] = "sha256:old"
	eng.legacyImages = map[string]bool{"agent:old": true}

	err := b.CreateSandbox(context.Background(), "oh-new", "agent:old", 4096)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "make build-agent-image")
	assert.NotContains(t, eng.containers, "oh-new", "no container may be created from an image the server cannot talk to")

	assert.Error(t, checkImageDaemon("img", map[string]string{"tiga.sandboxd.api": "99"}), "another API version is refused too")
	assert.NoError(t, checkImageDaemon("img", map[string]string{"tiga.sandboxd.api": "1"}))
}

func TestRecreateLegacySandboxes(t *testing.T) {
	t.Setenv(agentImageEnvVar, "agent:test")
	b, eng := newTestSandboxClient(t, peerRoleService)
	eng.images["agent:old"] = "sha256:old"
	eng.legacyImages = map[string]bool{"agent:old": true}
	ctx := context.Background()
	id := uuid.NewString()[:8]

	// An agent on the default image: its old sandbox is replaced.
	replaced := "oh-replaced-" + id
	addLegacySandbox(b, eng, replaced)
	seedSandboxAgent(t, replaced, "")

	// An agent pinned to an image that has no sandboxd either: left alone.
	pinned := "oh-pinned-" + id
	addLegacySandbox(b, eng, pinned)
	seedSandboxAgent(t, pinned, "agent:old")

	// A warm-pool sandbox: removed with its row.
	pooled := "oh-pooled-" + id
	addLegacySandbox(b, eng, pooled)
	expire := time.Now().Add(time.Hour)
	require.NoError(t, model.KVSet(database.DB, sandboxPoolKeyPrefix+pooled, pooled, &expire))

	// A sandbox nothing names: the reaper's business.
	orphan := "oh-orphan-" + id
	addLegacySandbox(b, eng, orphan)

	// A current sandbox: untouched.
	current := "oh-current-" + id
	require.NoError(t, b.CreateSandbox(ctx, current, "agent:test", 4096))
	seedSandboxAgent(t, current, "")
	currentCreated := eng.containers[current].created

	// Another instance's legacy sandbox on the same engine: not ours to touch.
	foreign := "oh-foreign-" + id
	addLegacySandbox(b, eng, foreign)
	eng.containers[foreign].cfg.Labels[sandboxInstanceLabel] = "inst-b"
	seedSandboxAgent(t, foreign, "")

	names, err := b.legacySandboxes(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{replaced, pinned, pooled, orphan}, names)

	b.recreateLegacySandboxes(ctx, database.DB)

	require.Contains(t, eng.containers, replaced)
	assert.Equal(t, "agent:test", eng.containers[replaced].cfg.Image, "recreated under the same name from the current image")
	assert.Equal(t, "running", eng.containers[replaced].state)
	assert.Contains(t, eng.networks, sandboxNetworkName(replaced))

	require.Contains(t, eng.containers, pinned)
	assert.Equal(t, "agent:old", eng.containers[pinned].cfg.Image, "no usable image, so the old sandbox stays")

	assert.NotContains(t, eng.containers, pooled)
	var rows int64
	require.NoError(t, database.DB.Model(&model.KVStore{}).Where("key = ?", sandboxPoolKeyPrefix+pooled).Count(&rows).Error)
	assert.Zero(t, rows, "the pool row goes with its sandbox")

	assert.Contains(t, eng.containers, orphan)
	assert.Equal(t, "agent:old", eng.containers[foreign].cfg.Image)
	assert.Equal(t, currentCreated, eng.containers[current].created, "a current sandbox is not recreated")

	// A second pass finds only what the first one had to leave.
	names, err = b.legacySandboxes(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{pinned, orphan}, names)
}
