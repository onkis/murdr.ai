package agentruntime

import (
	"strings"
	"testing"
)

func TestDelegateToolSourceEmbed(t *testing.T) {
	if strings.TrimSpace(delegateToolSource) == "" {
		t.Fatal("murdr_delegate_task.ts embed is empty")
	}
	for _, want := range []string{`"@earendil-works/pi-coding-agent"`, `/api/v1/agent/delegations`, `process.env.MURDR_THREAD_ID`, `process.env.MURDR_API_KEY`, `"X-Murdr-Auth"`, `name: "murdr_delegate_task"`} {
		if !strings.Contains(delegateToolSource, want) {
			t.Errorf("murdr_delegate_task.ts missing %q", want)
		}
	}
	if strings.Count(delegateToolSource, "pi.registerTool(") != 1 {
		t.Error("murdr_delegate_task.ts must register exactly one tool")
	}
}

func TestRunProcessEnvThreadID(t *testing.T) {
	env := runProcessEnv("p", "k", "https://x", "thread-123", nil, piEnv("m", "thread-123"))
	if env["MURDR_THREAD_ID"] != "thread-123" {
		t.Errorf("MURDR_THREAD_ID: got %q", env["MURDR_THREAD_ID"])
	}
}
