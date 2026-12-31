// Package rule implements ordered task steps and their providers.
//
// A string step is `<provider>[:<argument>]` (for example `mise:codegen`,
// `make:all`, `ninja:out.txt`, `modot:format`, `x:ls -lha`). The x provider accepts an optional
// shell override as `x.<shell>:<command>` (for example
// `x./usr/bin/bash:ls -lha`). A list step is treated as an x provider argv and
// executed directly without a shell.
package rule

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrEmptyRule           = errors.New("empty rule reference")
	ErrNoProvider          = errors.New("rule has no provider")
	ErrInvalidShell        = errors.New("rule has an invalid shell override")
	ErrShellNotSupported   = errors.New("provider does not support shell overrides")
	ErrInvalidStep         = errors.New("invalid step")
	ErrEmptyArgv           = errors.New("argv step is empty")
	ErrEmptyArgvExecutable = errors.New("argv step has an empty executable")
)

// Step is a task step ready for dispatch to a provider.
type Step struct {
	Provider string
	Arg      string
	Shell    string
	Argv     []string
}

// String renders the step for logs and errors.
func (s Step) String() string {
	if len(s.Argv) > 0 {
		return "x:" + strings.Join(s.Argv, " ")
	}
	spec := s.Provider
	if s.Shell != "" {
		spec += "." + s.Shell
	}
	if s.Arg == "" {
		return spec
	}
	return spec + ":" + s.Arg
}

// Parse parses a string step reference.
func Parse(raw string) (Step, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Step{}, ErrEmptyRule
	}
	spec, arg := trimmed, ""
	if idx := strings.IndexByte(trimmed, ':'); idx >= 0 {
		spec = trimmed[:idx]
		arg = trimmed[idx+1:]
	}
	if spec == "" {
		return Step{}, fmt.Errorf("%w: %q", ErrNoProvider, raw)
	}
	provider, shell := spec, ""
	if idx := strings.IndexByte(spec, '.'); idx >= 0 {
		provider = spec[:idx]
		shell = spec[idx+1:]
		if provider == "" || shell == "" {
			return Step{}, fmt.Errorf("%w: %q", ErrInvalidShell, raw)
		}
	}
	if provider == "" {
		return Step{}, fmt.Errorf("%w: %q", ErrNoProvider, raw)
	}
	if shell != "" && provider != "x" {
		return Step{}, fmt.Errorf("%w: %q: provider %q", ErrShellNotSupported, raw, provider)
	}
	return Step{Provider: provider, Arg: arg, Shell: shell}, nil
}

// FromValue converts a decoded CUE ci.steps item into a Step. Strings are rule
// references; lists are x argv executed without a shell.
func FromValue(value any) (Step, error) {
	switch v := value.(type) {
	case string:
		return Parse(v)
	case []any:
		argv := make([]string, 0, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return Step{}, fmt.Errorf("%w: argv step item %d is %T, want string", ErrInvalidStep, i, item)
			}
			argv = append(argv, s)
		}
		return stepFromArgv(argv)
	case []string:
		return stepFromArgv(v)
	default:
		return Step{}, fmt.Errorf("%w: step must be a string reference or a string list, got %T", ErrInvalidStep, value)
	}
}

func stepFromArgv(argv []string) (Step, error) {
	if len(argv) == 0 {
		return Step{}, ErrEmptyArgv
	}
	if strings.TrimSpace(argv[0]) == "" {
		return Step{}, ErrEmptyArgvExecutable
	}
	return Step{
		Provider: "x",
		Argv:     append([]string(nil), argv...),
	}, nil
}
