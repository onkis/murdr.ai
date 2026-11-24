package middleware

import "testing"

func TestAgentKeyRouteAllowed(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/v1/agent/board", true},
		{"HEAD", "/api/v1/agent/board", true},
		{"POST", "/api/v1/agent/delegations", true},
		{"DELETE", "/api/v1/agent/scheduled-tasks/:task_id", true},
		{"POST", "/api/v1/web-search", true},
		{"GET", "/api/v1/web-search", false},
		{"GET", "/api/v1/agent", false},
		{"GET", "/api/v1/agentx/board", false},
		{"GET", "/api/v1/other", false},
		{"GET", "/api/v1/people", false},
		{"GET", "/api/agent/board", false},
	}
	for _, c := range cases {
		if got := AgentKeyRouteAllowed(c.method, c.path); got != c.want {
			t.Errorf("AgentKeyRouteAllowed(%q, %q) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}
