package agentruntime

import _ "embed"

// delegateToolSource is written only for active working-group leads (see
// prepareSandboxEnv); the extension registers the tool murdr_delegate_task.
//
//go:embed assets/murdr_delegate_task.ts
var delegateToolSource string
