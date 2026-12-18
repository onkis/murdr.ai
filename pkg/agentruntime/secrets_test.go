package agentruntime

import (
	"strings"
	"testing"

	"murdr/pkg/model"
)

func TestDotenvQuote(t *testing.T) {
	cases := map[string]string{
		"plain-value_123": `'plain-value_123'`,
		`has"dq$and\bs`:   `'has"dq$and\bs'`,
		"it's":            `"it's"`,
		"a\nb $X `c` \\":  `"a\nb \$X \` + "`c\\`" + ` \\"`,
	}
	for in, want := range cases {
		if got := dotenvQuote(in); got != want {
			t.Errorf("dotenvQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestMergeSecretsBlock(t *testing.T) {
	block := func(lines ...string) string {
		return secretsBlockBegin + "\n" + strings.Join(lines, "\n") + "\n" + secretsBlockEnd
	}

	t.Run("empty file and no secrets stays empty", func(t *testing.T) {
		if got := mergeSecretsBlock("", nil); got != "" {
			t.Errorf("got %q", got)
		}
	})

	t.Run("new file gets a sorted block", func(t *testing.T) {
		got := mergeSecretsBlock("", map[string]string{"B": "2", "A": "1"})
		want := block("A='1'", "B='2'") + "\n"
		if got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("block is appended after foreign lines", func(t *testing.T) {
		got := mergeSecretsBlock("MINE=1\n", map[string]string{"A": "x"})
		want := "MINE=1\n\n" + block("A='x'") + "\n"
		if got != want {
			t.Errorf("got\n%q\nwant\n%q", got, want)
		}
	})

	t.Run("block is replaced in place and foreign lines are kept", func(t *testing.T) {
		in := "BEFORE=1\n" + block("OLD='gone'") + "\nAFTER=2\n"
		got := mergeSecretsBlock(in, map[string]string{"NEW": "v"})
		want := "BEFORE=1\n" + block("NEW='v'") + "\nAFTER=2\n"
		if got != want {
			t.Errorf("got\n%q\nwant\n%q", got, want)
		}
	})

	t.Run("no secrets removes the block only", func(t *testing.T) {
		in := "BEFORE=1\n" + block("OLD='gone'") + "\nAFTER=2\n"
		got := mergeSecretsBlock(in, nil)
		if got != "BEFORE=1\nAFTER=2\n" {
			t.Errorf("got %q", got)
		}
		if got := mergeSecretsBlock(block("OLD='gone'")+"\n", nil); got != "" {
			t.Errorf("file with only the block: got %q, want empty", got)
		}
	})

	t.Run("repeated saves are stable", func(t *testing.T) {
		secrets := map[string]string{"A": "1"}
		once := mergeSecretsBlock("MINE=1\n", secrets)
		if twice := mergeSecretsBlock(once, secrets); twice != once {
			t.Errorf("not idempotent:\n%q\n%q", once, twice)
		}
	})
}

func TestSecretsSectionListsNamesNotValues(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	if got := secretsSection(&model.AgentConfig{}); got != "" {
		t.Errorf("no secrets: got %q", got)
	}
	var cfg model.AgentConfig
	value := "pat-na1-super-secret-9876"
	if err := cfg.Settings.SetSecret("GITHUB_TOKEN", "GitHub fine-grained token", &value); err != nil {
		t.Fatal(err)
	}
	md := buildAgentsDotMD(cfg, nil, nil, false)
	for _, want := range []string{"## Secrets", "`GITHUB_TOKEN` — GitHub fine-grained token", sandboxSecretsPath, "Never echo"} {
		if !strings.Contains(md, want) {
			t.Errorf("AGENTS.md missing %q", want)
		}
	}
	if strings.Contains(md, value) || strings.Contains(md, cfg.Settings.Secrets[0].ValueEnc) {
		t.Error("AGENTS.md contains a secret value")
	}
}

func TestRunProcessEnvIncludesSecretsAndBuiltinsWin(t *testing.T) {
	env := runProcessEnv("p", "tiga-key", "https://x", "thread", map[string]string{
		"GITHUB_TOKEN": "gh",
		"MURDR_API_KEY": "user-tried-to-override",
	}, piEnv("m", "thread"))
	if env["GITHUB_TOKEN"] != "gh" {
		t.Errorf("GITHUB_TOKEN: got %q", env["GITHUB_TOKEN"])
	}
	if env["MURDR_API_KEY"] != "tiga-key" {
		t.Errorf("MURDR_API_KEY: got %q, want the built-in value", env["MURDR_API_KEY"])
	}
}
