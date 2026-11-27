package agentruntime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// waitSetupDone waits for the background create's done callback.
func waitSetupDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("sandbox setup did not finish")
		return nil
	}
}

func TestStartSandboxSetupSuccess(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleServer)
	agentID := uuid.New()

	// Hold the create at its last step so the record can be read while active.
	release := make(chan struct{})
	sandboxReady = func(context.Context, *SandboxClient, string) error { <-release; return nil }

	done := make(chan error, 1)
	startSandboxSetup(b, agentID, "oh-setup-ok", "agent:test", func(err error) {
		// The record must still say "active" when the caller hears the result.
		s, ok := SandboxSetupStatus(agentID)
		assert.True(t, ok && s.Active, "setup record must outlive the done callback")
		done <- err
	})

	require.Eventually(t, func() bool {
		s, ok := SandboxSetupStatus(agentID)
		return ok && s.Active && s.Stage == SetupStageRuntime
	}, 5*time.Second, 5*time.Millisecond, "setup should reach the runtime stage")

	close(release)
	require.NoError(t, waitSetupDone(t, done))
	require.Eventually(t, func() bool {
		_, ok := SandboxSetupStatus(agentID)
		return !ok
	}, 5*time.Second, 5*time.Millisecond, "a finished setup leaves no record")
	assert.Contains(t, eng.containers, "oh-setup-ok")
}

func TestStartSandboxSetupFailureCleansUp(t *testing.T) {
	b, eng := newTestSandboxClient(t, peerRoleServer)
	agentID := uuid.New()
	sandboxReady = func(context.Context, *SandboxClient, string) error { return errors.New("never came up") }

	done := make(chan error, 1)
	startSandboxSetup(b, agentID, "oh-setup-bad", "agent:test", func(err error) { done <- err })

	err := waitSetupDone(t, done)
	require.Error(t, err)
	require.Eventually(t, func() bool {
		s, ok := SandboxSetupStatus(agentID)
		return ok && !s.Active && s.Error != ""
	}, 5*time.Second, 5*time.Millisecond, "a failed setup keeps its error")
	s, _ := SandboxSetupStatus(agentID)
	assert.Contains(t, s.Error, "never came up")
	assert.NotContains(t, eng.containers, "oh-setup-bad", "the half-made container must be deleted")
	assert.NotContains(t, eng.networks, sandboxNetworkName("oh-setup-bad"), "its network must be deleted")
}

func TestSetupStageReportsImagePull(t *testing.T) {
	b, _ := newTestSandboxClient(t, "")
	var stages []string
	ctx := withSetupStages(context.Background(), func(stage string) { stages = append(stages, stage) })

	// An image the engine does not have is pulled first.
	require.NoError(t, b.CreateSandbox(ctx, "oh-stages", "agent:absent", 512))
	assert.Equal(t, []string{SetupStageImage, SetupStageContainer, SetupStageRuntime}, stages)
}

func TestSandboxSetupErrorExpires(t *testing.T) {
	agentID := uuid.New()
	setSandboxSetupStage(agentID, SetupStagePreparing)
	endSandboxSetup(agentID, errors.New("boom"))

	sandboxSetupMu.Lock()
	s := sandboxSetups[agentID]
	s.endedAt = time.Now().Add(-2 * sandboxSetupErrorTTL)
	sandboxSetups[agentID] = s
	sandboxSetupMu.Unlock()

	_, ok := SandboxSetupStatus(agentID)
	assert.False(t, ok, "an old failure is forgotten")
}
