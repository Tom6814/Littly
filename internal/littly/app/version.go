package app

import "strings"

// Build provenance. The values are injected at build time:
//
//	go build -ldflags "-X .../internal/littly/app.BuildVersion=$(git describe --tags --always --dirty) \
//	  -X .../internal/littly/app.BuildCommit=$(git rev-parse HEAD)"
//
// scripts/build-littly.sh does exactly that. A plain `go build` reports "dev",
// which is honest: an unstamped binary has no recorded origin.
var (
	BuildVersion = "dev"
	BuildCommit  = ""
)

// BuildStamp is the short, human-readable identity of this binary.
func BuildStamp() string {
	v := strings.TrimSpace(BuildVersion)
	if v == "" {
		v = "dev"
	}
	c := strings.TrimSpace(BuildCommit)
	if c == "" {
		return v
	}
	if len(c) > 8 {
		c = c[:8]
	}
	return v + "+" + c
}

// BuildInfo is safe to expose without authentication: it names a build, not a
// machine or a person.
func BuildInfo() map[string]any {
	return map[string]any{
		"version": strings.TrimSpace(BuildVersion),
		"commit":  strings.TrimSpace(BuildCommit),
		"stamp":   BuildStamp(),
	}
}
