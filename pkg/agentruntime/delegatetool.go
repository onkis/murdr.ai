package agentruntime

import _ "embed"

// delegateToolSource is written only for active working-group leads (see
// prepareSandboxEnv); one default export, so opencode names the tool after
// the file: tiga_delegate_task.
//
//go:embed assets/tiga_delegate_task.ts
var delegateToolSource string
