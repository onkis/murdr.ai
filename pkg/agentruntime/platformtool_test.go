package agentruntime

import (
	"context"
	"strings"
	"testing"

	"murdr/pkg/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlatformToolSourceEmbed(t *testing.T) {
	for _, name := range []string{
		"murdr_agents_list", "murdr_agent_create", "murdr_groups_list", "murdr_group_create",
		"murdr_group_add_member", "murdr_group_update_member", "murdr_group_remove_member",
	} {
		assert.Contains(t, platformToolSource, `name: "`+name+`"`)
		assert.Contains(t, agentsMDPlatform, name, "the instructions name every tool")
	}
	assert.Contains(t, platformToolSource, "/api/v1/agent/platform")
	assert.NotContains(t, platformToolSource, "DELETE\", `/agents", "agents cannot be deleted through the tools")
}

// The platform tools exist exactly while the agent has platform access:
// sandboxes persist, so the file must be removed when an admin turns it off.
func TestWritePiFiles_PlatformToolFollowsTheFlag(t *testing.T) {
	bx, fs := newFakeSandbox(t)
	in := sandboxInputs{Model: "openai/gpt-5.5", Provider: "openai", APIKey: "k"}

	require.NoError(t, writePiFiles(context.Background(), bx, "sb-test", in))
	_, ok := fs.file(piPlatformToolPath)
	assert.False(t, ok, "an agent without platform access must not get the tools")

	in.Tools = toolFlags{Platform: true}
	require.NoError(t, writePiFiles(context.Background(), bx, "sb-test", in))
	body, ok := fs.file(piPlatformToolPath)
	require.True(t, ok)
	assert.Equal(t, platformToolSource, body)

	in.Tools = toolFlags{}
	require.NoError(t, writePiFiles(context.Background(), bx, "sb-test", in))
	_, ok = fs.file(piPlatformToolPath)
	assert.False(t, ok, "the tools must go when platform access is turned off")
}

func TestBuildAgentsDotMD_PlatformSectionOnlyWithAccess(t *testing.T) {
	without := buildAgentsDotMD(model.AgentConfig{}, nil, nil, false)
	assert.False(t, strings.Contains(without, "murdr_agent_create"))
	assert.NotContains(t, without, "## Managing murdr.ai")

	with := buildAgentsDotMD(model.AgentConfig{Settings: model.AgentSettings{PlatformAccess: true}}, nil, nil, false)
	assert.Contains(t, with, "## Managing murdr.ai")
	assert.Contains(t, with, "murdr_agent_create")
}
