package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"murdr/pkg/model"
)

// sandboxSecretsPath is the dotenv file that holds the user secrets of the agent.
// murdr.ai owns only the managed block in this file (see mergeSecretsBlock).
// Other lines, such as lines that the agent wrote, are kept.
const sandboxSecretsPath = sandboxWorkDir + "/.env"

const (
	secretsBlockBegin       = "# --- murdr secrets (managed; edit in Customize > Secrets) ---"
	secretsBlockEnd         = "# --- end murdr secrets ---"
	legacySecretsBlockBegin = "# --- tiga secrets (managed; edit in Customize > Secrets) ---"
	legacySecretsBlockEnd   = "# --- end tiga secrets ---"
)

// dotenvQuote returns value as a dotenv value.
// Single quotes keep the value literal in common dotenv parsers and in a shell
// `source`. A value that contains a single quote or a newline uses double
// quotes with backslash escapes instead.
func dotenvQuote(value string) string {
	if !strings.ContainsAny(value, "'\r\n") {
		return "'" + value + "'"
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`, "$", `\$`, "`", "\\`")
	return `"` + r.Replace(value) + `"`
}

// mergeSecretsBlock returns existing with its managed secrets block replaced.
// The block holds one KEY=value line for each secret, sorted by name.
// With no secrets, the block is removed. A missing block is appended.
// Every line outside the block stays unchanged.
func mergeSecretsBlock(existing string, secrets map[string]string) string {
	var kept []string
	inBlock := false
	insertAt := -1
	for _, line := range strings.Split(existing, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case !inBlock && (trimmed == secretsBlockBegin || trimmed == legacySecretsBlockBegin):
			inBlock = true
			if insertAt < 0 {
				insertAt = len(kept)
			}
		case inBlock && (trimmed == secretsBlockEnd || trimmed == legacySecretsBlockEnd):
			inBlock = false
		case !inBlock:
			kept = append(kept, line)
		}
	}
	// An unterminated block drops everything after its start marker.
	// Only murdr.ai writes those lines, so the next block replaces them.

	// Remove trailing blank lines so that repeated saves do not add new ones.
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	// A block at the end of the file is appended again, after one blank line.
	if insertAt >= len(kept) {
		insertAt = -1
	}

	var block []string
	if len(secrets) > 0 {
		names := make([]string, 0, len(secrets))
		for name := range secrets {
			names = append(names, name)
		}
		sort.Strings(names)
		block = append(block, secretsBlockBegin)
		for _, name := range names {
			block = append(block, name+"="+dotenvQuote(secrets[name]))
		}
		block = append(block, secretsBlockEnd)
	}

	var out []string
	if insertAt < 0 {
		out = kept
		if len(block) > 0 && len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, block...)
	} else {
		out = append(out, kept[:insertAt]...)
		out = append(out, block...)
		out = append(out, kept[insertAt:]...)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

// SyncSecretsFile writes the secrets of cfg into the managed block of
// /home/workspace/.env in the running sandbox of the agent.
// If the file then has no content, the function removes it.
// The secrets endpoints call this function on each save and delete.
// A run does not call it; the run gets the secrets as env vars instead.
func SyncSecretsFile(ctx context.Context, cfg *model.AgentConfig) error {
	if cfg.Settings.SandboxName == "" {
		return fmt.Errorf("agent %s has no sandbox", cfg.ID)
	}
	secrets, failed := cfg.Settings.DecryptedSecrets()
	if len(failed) > 0 {
		return fmt.Errorf("decrypt secrets %s", strings.Join(failed, ", "))
	}
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	existing, err := bx.FsRead(ctx, cfg.Settings.SandboxName, sandboxSecretsPath)
	if err != nil && !errors.Is(err, ErrFileNotFound) {
		return err
	}
	merged := mergeSecretsBlock(string(existing), secrets)
	if merged == "" {
		return bx.FsDelete(ctx, cfg.Settings.SandboxName, sandboxSecretsPath)
	}
	return bx.FsWrite(ctx, cfg.Settings.SandboxName, sandboxSecretsPath, []byte(merged))
}

// secretsSection tells the agent which secrets it has and how to use them.
// It contains names and descriptions only, never values.
// It is empty when the agent has no secrets.
func secretsSection(cfg *model.AgentConfig) string {
	if len(cfg.Settings.Secrets) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Secrets\n\n")
	b.WriteString("The user gave you these secrets. Each one is an environment variable in your shell, ")
	b.WriteString("and each one is also in `" + sandboxSecretsPath + "`.\n\n")
	for _, sec := range cfg.Settings.Secrets {
		b.WriteString("- `" + sec.Name + "`")
		if sec.Description != "" {
			b.WriteString(" — " + sec.Description)
		}
		b.WriteString("\n")
	}
	b.WriteString("\nRules for secrets:\n\n")
	b.WriteString("- Refer to a secret by its variable, for example `\"$" + cfg.Settings.Secrets[0].Name + "\"` in a shell command.\n")
	b.WriteString("- Never echo, print, or log a secret value. Never put a value in a reply, a memory, a file, a commit, or an upload.\n")
	b.WriteString("- Never read `" + sandboxSecretsPath + "` into a reply or into tool output. Load it with `set -a; . " + sandboxSecretsPath + "; set +a` if a process needs it.\n")
	b.WriteString("- If a secret is missing or does not work, tell the user to update it in Customize > Secrets.\n")
	return b.String()
}
