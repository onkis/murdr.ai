package handlers

import (
	"crypto/rand"
	"encoding/base64"
	"log"
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// The provider callback is a cross-site top-level GET, so the browser does not
// send the session cookie (SameSite=Strict) with it - and, critically, it does not
// send it with a server redirect chain that starts from it either: the chain
// keeps its cross-site initiator. The Set-Cookie the callback issues is stored,
// but the redirect target would still arrive without it, so /agent would read
// an empty session, take its else branch, and silently discard the flow.
//
// Committing a document served from our own origin ends the cross-site chain.
// A navigation started by that document is same-site, so the session cookie
// the callback just issued goes out with it. Another 302/303 would not do:
// only a committed app-origin page changes the initiator.
//
// The shared oauth_success view receives only a fixed message and an allow-
// listed destination. Its optional script reads the fallback link's href
// rather than embedding the destination in JavaScript.

const oidcHandoffFallbackDestination = "/login"

// Every path a completed callback can legitimately finish on. Anything else is
// a bug in a caller, not a destination worth navigating a browser to.
var oidcHandoffDestinations = map[string]bool{
	"/agent":      true,
	"/login":      true,
	"/login-code": true,
}

// oidcHandoff ends the provider callback on a same-origin page that navigates
// to destination itself, so the session cookie written by this response is sent
// with the next request. It replaces the redirect a callback would otherwise
// return, and is the only way a callback should finish.
func oidcHandoff(c fiber.Ctx, destination string) error {
	nonce, err := oidcHandoffNonce()
	if err != nil {
		return err
	}
	destination = allowedOIDCHandoffDestination(destination)

	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Referrer-Policy", "no-referrer")
	c.Set("X-Robots-Tag", "noindex, nofollow")
	// oauth_success uses the shared app stylesheet and favicon. Its only inline
	// script carries this per-response nonce, and the callback cannot be framed.
	c.Set(fiber.HeaderContentSecurityPolicy, strings.Join([]string{
		"default-src 'none'",
		"style-src 'self'",
		"img-src 'self'",
		"script-src 'nonce-" + nonce + "'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors 'none'",
	}, "; "))
	return c.Status(fiber.StatusOK).Render("oauth_success", fiber.Map{
		"title":        "Signing you in",
		"message":      "Signing you in…",
		"returnUrl":    destination,
		"autoRedirect": true,
		"nonce":        nonce,
	})
}

// allowedOIDCHandoffDestination keeps the page from ever pointing a browser at
// another origin, and keeps an unreviewed path out of the post-callback set.
// The fallback is safe for both outcomes: /login sends an authenticated user
// on to the app and an anonymous one to the login form.
func allowedOIDCHandoffDestination(destination string) string {
	parsed, err := url.Parse(destination)
	if err != nil || parsed.Scheme != "" || parsed.Opaque != "" || parsed.Host != "" ||
		parsed.User != nil || !oidcHandoffDestinations[parsed.Path] {
		log.Printf("OIDC handoff destination %q is not an allowed callback destination", destination)
		return oidcHandoffFallbackDestination
	}
	return destination
}

// oidcHandoffNonce uses the URL-safe alphabet, which CSP accepts and which
// survives attribute escaping unchanged - standard base64 would put a literal
// "+" in the nonce and html/template would write it as &#43;, leaving the
// header and the markup looking like they disagree.
func oidcHandoffNonce() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
