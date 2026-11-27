package agentruntime

import (
	"strings"
	"testing"
)

func TestDelegateToolSourceEmbed(t *testing.T) {
	if strings.TrimSpace(delegateToolSource) == "" {
		t.Fatal("tiga_delegate_task.ts embed is empty")
	}
	for _, want := range []string{`"@opencode-ai/plugin"`, `/api/v1/agent/delegations`, `process.env.TIGA_THREAD_ID`, `process.env.TIGA_API_KEY`, `"X-Tiga-Auth"`, "export default tool("} {
		if !strings.Contains(delegateToolSource, want) {
			t.Errorf("tiga_delegate_task.ts missing %q", want)
		}
	}
	if strings.Contains(delegateToolSource, "export const") || strings.Contains(delegateToolSource, "export function") {
		t.Error("tiga_delegate_task.ts has named exports")
	}
}

func TestBuildOpencodeConfigDelegateTool(t *testing.T) {
	off := buildOpencodeConfig("anthropic", nil, nil, opencodeToolFlags{Board: true})["permission"].(map[string]any)
	if off["tiga_delegate_task"] != "deny" {
		t.Errorf("non-lead: got %v, want deny", off["tiga_delegate_task"])
	}
	doc := buildOpencodeConfig("anthropic", nil, nil, opencodeToolFlags{Board: true, Delegate: true})
	if doc["permission"].(map[string]any)["tiga_delegate_task"] != "allow" {
		t.Error("lead: want allow")
	}
}

func TestOpencodeProcessEnvThreadID(t *testing.T) {
	env := opencodeProcessEnv("m", "p", "k", "https://x", "thread-123", nil)
	if env["TIGA_THREAD_ID"] != "thread-123" {
		t.Errorf("TIGA_THREAD_ID: got %q", env["TIGA_THREAD_ID"])
	}
}
