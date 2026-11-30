package agentruntime

import "testing"

func TestSandboxesOff(t *testing.T) {
	t.Setenv(sandboxRuntimeEnvVar, "")
	if !SandboxesOff() {
		t.Fatal("an empty runtime means sandboxes are off")
	}
	t.Setenv(sandboxRuntimeEnvVar, "   ")
	if !SandboxesOff() {
		t.Fatal("a blank runtime means sandboxes are off")
	}
	t.Setenv(sandboxRuntimeEnvVar, "runsc")
	if SandboxesOff() {
		t.Fatal("a configured runtime means sandboxes are on")
	}
}
