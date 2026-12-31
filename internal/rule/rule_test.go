package rule

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw      string
		provider string
		arg      string
		shell    string
	}{
		{"mise:install", "mise", "install", ""},
		{"mise:install:go", "mise", "install:go", ""},
		{"make", "make", "", ""},
		{"make:all", "make", "all", ""},
		{"modot:format", "modot", "format", ""},
		{"x:ls -lha", "x", "ls -lha", ""},
		{"x.sh:ls -lha", "x", "ls -lha", "sh"},
		{"x.pwsh:Get-ChildItem", "x", "Get-ChildItem", "pwsh"},
		{"x./usr/bin/bash:ls -lha", "x", "ls -lha", "/usr/bin/bash"},
		{"x:echo a:b", "x", "echo a:b", ""},
	}
	for _, tc := range cases {
		got, err := Parse(tc.raw)
		require.NoError(t, err, tc.raw)
		require.Equal(t, tc.provider, got.Provider, tc.raw)
		require.Equal(t, tc.arg, got.Arg, tc.raw)
		require.Equal(t, tc.shell, got.Shell, tc.raw)
	}

	for _, raw := range []string{"", " ", ":x", "x.:a", ".linux:a", "mise.bash:install"} {
		_, err := Parse(raw)
		require.Error(t, err, raw)
	}
}

func TestFromValue(t *testing.T) {
	t.Parallel()

	step, err := FromValue("mise:codegen")
	require.NoError(t, err)
	require.Equal(t, "mise", step.Provider)
	require.Equal(t, "codegen", step.Arg)

	step, err = FromValue([]any{"echo", "hello world"})
	require.NoError(t, err)
	require.Equal(t, "x", step.Provider)
	require.Equal(t, []string{"echo", "hello world"}, step.Argv)

	step, err = FromValue([]string{"ls", "-lha"})
	require.NoError(t, err)
	require.Equal(t, []string{"ls", "-lha"}, step.Argv)

	for _, bad := range []any{42, []any{}, []any{"echo", 1}, []string{}} {
		_, err = FromValue(bad)
		require.Error(t, err)
	}
}

type fakeProvider struct {
	steps []Step
}

func (p *fakeProvider) Name() string { return "fake" }

func (p *fakeProvider) Run(_ context.Context, _ string, step Step) error {
	p.steps = append(p.steps, step)
	return nil
}

func TestRunnerDispatchesToProvider(t *testing.T) {
	t.Parallel()

	provider := &fakeProvider{}
	runner := &Runner{
		root:      t.TempDir(),
		providers: map[string]Provider{"fake": provider},
	}
	require.NoError(t, runner.Run(t.Context(), "fake:arg"))
	require.Equal(t, []Step{{Provider: "fake", Arg: "arg"}}, provider.steps)

	err := runner.Run(t.Context(), "nope:a")
	require.Error(t, err)
	require.Contains(t, err.Error(), `unknown rule provider "nope"`)
}
