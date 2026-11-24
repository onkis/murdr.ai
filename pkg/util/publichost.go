package util

import (
	"os"
	"strings"
)

// PublicHost returns this deployment's public origin from $HOST
// (for example https://bot.example.com) with surrounding whitespace and
// trailing slashes removed. It returns "" when HOST is unset so callers can
// fall back to relative URLs in local development.
func PublicHost() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("HOST")), "/")
}
