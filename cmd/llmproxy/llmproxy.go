// Command llmproxy runs the LLM proxy from pkg/llmproxy as a standalone
// server: no database, no Redis, configuration from flags. Callers present a
// static bearer token, secrets named on the command line are scrubbed from
// prompts and restored in replies, and token usage is written as JSON lines.
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"

	"tiga-bot/pkg/llmproxy"
	"tiga-bot/pkg/llmproxy/staticbackend"

	"github.com/gofiber/fiber/v3"
)

// multiFlag collects a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func usage() {
	w := flag.CommandLine.Output()
	fmt.Fprint(w, `Usage: llmproxy [flags]

Runs the Tiga LLM proxy standalone, with no database. Routes:
  POST /llm-proxy/openai/v1/chat/completions, /v1/responses   -> api.openai.com
  POST /llm-proxy/anthropic/v1/messages                        -> Amazon Bedrock
  POST /llm-proxy/xai/v1/chat/completions, /v1/responses      -> Amazon Bedrock (Grok)

Bedrock uses the AWS SDK default credential chain (env vars, ~/.aws profiles,
SSO, instance roles). Set RUN_ENV to anything other than PRODUCTION to force
static AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY instead.

Example:
  OPENAI_API_KEY=sk-... MY_SECRET=... llmproxy --token t0k3n --scrub-env MY_SECRET
  curl http://127.0.0.1:8080/llm-proxy/openai/v1/chat/completions \
    -H 'Authorization: Bearer t0k3n' -H 'Content-Type: application/json' \
    -d '{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}'

Flags:
`)
	flag.PrintDefaults()
}

func main() {
	var tokens, tokenEnvs, scrubEnvs multiFlag
	listen := flag.String("listen", "127.0.0.1:8080", "address to listen on")
	flag.Var(&tokens, "token", "accepted bearer token (repeatable)")
	flag.Var(&tokenEnvs, "token-env", "name of an env var holding an accepted bearer token (repeatable)")
	noAuth := flag.Bool("no-auth", false, "accept every request, with or without a bearer")
	flag.Var(&scrubEnvs, "scrub-env", "name of an env var whose value is scrubbed from prompts as TIGABOT_SECRET_<NAME> (repeatable)")
	usageLog := flag.String("usage-log", "", "append usage JSON lines to this file instead of stderr")
	openaiKey := flag.String("openai-key", "", "OpenAI API key (default: env LLM_PROXY_OPENAI_KEY, then OPENAI_API_KEY)")
	openaiBase := flag.String("openai-base", "", "OpenAI upstream base URL (default: https://api.openai.com)")
	bedrockRegion := flag.String("bedrock-region", "us-east-1", "AWS region for Bedrock")
	flag.Usage = usage
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "llmproxy: unexpected argument %q\n", flag.Arg(0))
		os.Exit(2)
	}

	// The core reads its provider configuration from the environment.
	setenvIf("LLM_PROXY_OPENAI_KEY", *openaiKey)
	setenvIf("LLM_PROXY_OPENAI_BASE", *openaiBase)
	setenvIf("LLM_PROXY_BEDROCK_REGION", *bedrockRegion)
	if os.Getenv("RUN_ENV") == "" {
		// Anything else makes the core use static AWS creds from env only.
		_ = os.Setenv("RUN_ENV", "PRODUCTION")
	}

	for _, name := range tokenEnvs {
		v := os.Getenv(name)
		if v == "" {
			log.Fatalf("llmproxy: --token-env %s: variable is unset or empty", name)
		}
		tokens = append(tokens, v)
	}

	var usageOut io.Writer = os.Stderr
	if *usageLog != "" {
		f, err := os.OpenFile(*usageLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			log.Fatalf("llmproxy: --usage-log: %v", err)
		}
		defer f.Close()
		usageOut = f
	}

	backend, err := staticbackend.New(staticbackend.Config{
		Tokens:   tokens,
		NoAuth:   *noAuth,
		ScrubEnv: scrubEnvs,
		UsageOut: usageOut,
	})
	if err != nil {
		log.Fatalf("llmproxy: %v", err)
	}
	if *noAuth && !isLoopback(*listen) {
		log.Printf("llmproxy: WARNING --no-auth on non-loopback address %s: anyone who can reach it can spend your credentials", *listen)
	}

	app := fiber.New(fiber.Config{
		BodyLimit: 10 * 1024 * 1024, // matches cmd/server
	})
	llmproxy.Register(app, backend)

	authMode := fmt.Sprintf("%d token(s)", len(tokens))
	if *noAuth {
		authMode = "none"
	}
	log.Printf("llmproxy: listening on %s (auth: %s; scrubbing %d env secret(s))", *listen, authMode, len(scrubEnvs))
	log.Fatal(app.Listen(*listen, fiber.ListenConfig{DisableStartupMessage: true}))
}

func setenvIf(key, value string) {
	if value != "" {
		_ = os.Setenv(key, value)
	}
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
