package agentruntime

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

// ValidateSandboxCallbacks checks that a sandbox can reach this server.
// Sandboxes on a network the server has joined call it directly, and there is
// nothing to check. Any other sandbox calls back over the public URLs, which
// ValidatePublicURLsFor checks.
func ValidateSandboxCallbacks(proxyMode bool) error {
	if _, direct := sandboxServerBase(); direct {
		return nil
	}
	return ValidatePublicURLsFor(proxyMode)
}

// ValidatePublicURLs checks the public URLs a sandbox uses when it cannot
// call the server directly: HOST (TIGA_BASE) and, for proxy-mode agents,
// LLM_PROXY_PUBLIC_URL. An empty value, a localhost name or a
// loopback/private address cannot work from inside a sandbox.
// It checks both, as for a proxy-mode run.
func ValidatePublicURLs() error {
	return ValidatePublicURLsFor(true)
}

// ValidatePublicURLsFor checks HOST always and LLM_PROXY_PUBLIC_URL only for
// a proxy-mode run; a BYOK agent calls its provider directly.
func ValidatePublicURLsFor(proxyMode bool) error {
	if err := validatePublicURL("HOST", os.Getenv("HOST")); err != nil {
		return err
	}
	if !proxyMode {
		return nil
	}
	return validatePublicURL("LLM_PROXY_PUBLIC_URL", os.Getenv("LLM_PROXY_PUBLIC_URL"))
}

func validatePublicURL(name, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("%s is not set; set it to this server's public URL (for example https://bot.example.com) so agent sandboxes can reach it", name)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return fmt.Errorf("%s=%q is not an http(s) URL; set it to this server's public URL (for example https://bot.example.com)", name, raw)
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("%s=%q points at localhost, which agent sandboxes cannot reach; use a public URL or a tunnel", name, raw)
	}
	if ip := net.ParseIP(host); ip != nil &&
		(ip.IsLoopback() || ip.IsUnspecified() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return fmt.Errorf("%s=%q is a loopback or private address, which agent sandboxes cannot reach; use a public URL or a tunnel", name, raw)
	}
	return nil
}
