// Package rule implements named rule references and their providers.
//
// A rule is `<provider>[.<platform>]:<argument>` (or `<provider>[:<arg>]`).
// Platform selectors match GOOS, GOARCH, or GOOS-GOARCH with path.Match globs.
package rule

import (
	"fmt"
	"path"
	"strings"
)

// Rule is a parsed rule reference.
type Rule struct {
	Raw      string
	Provider string
	Variant  string
	Arg      string
}

// Parse parses a rule reference like `mise:codegen`, `make:all`, `make`,
// `modot:format`, `x.linux:ls -lha`, or `x.*-amd64:neofetch`.
func Parse(raw string) (Rule, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Rule{}, fmt.Errorf("empty rule reference")
	}
	spec, arg := trimmed, ""
	if idx := strings.IndexByte(trimmed, ':'); idx >= 0 {
		spec = trimmed[:idx]
		arg = trimmed[idx+1:]
	}
	if spec == "" {
		return Rule{}, fmt.Errorf("rule %q has no provider", raw)
	}
	provider, variant := spec, ""
	if idx := strings.IndexByte(spec, '.'); idx >= 0 {
		provider = spec[:idx]
		variant = spec[idx+1:]
		if provider == "" || variant == "" {
			return Rule{}, fmt.Errorf("rule %q has an invalid provider variant", raw)
		}
	}
	if provider == "" {
		return Rule{}, fmt.Errorf("rule %q has no provider", raw)
	}
	return Rule{
		Raw:      trimmed,
		Provider: provider,
		Variant:  variant,
		Arg:      arg,
	}, nil
}

// MatchesPlatform reports whether variant matches goos, goarch, or
// goos-goarch using path.Match globs. An empty variant matches everything.
func MatchesPlatform(variant, goos, goarch string) bool {
	if variant == "" {
		return true
	}
	candidates := []string{goos, goarch, goos + "-" + goarch}
	for _, candidate := range candidates {
		if matched, err := path.Match(variant, candidate); err == nil && matched {
			return true
		}
	}
	return false
}
