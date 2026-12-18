package rule

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/lewtec/modot/internal/driver/exec/native"

	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw      string
		provider string
		variant  string
		arg      string
	}{
		{"mise:install", "mise", "", "install"},
		{"mise:install:go", "mise", "", "install:go"},
		{"make", "make", "", ""},
		{"make:all", "make", "", "all"},
		{"modot:format", "modot", "", "format"},
		{"x.linux:ls -lha", "x", "linux", "ls -lha"},
		{"x.*-amd64:neofetch", "x", "*-amd64", "neofetch"},
		{"x:echo a:b", "x", "", "echo a:b"},
	}
	for _, tc := range cases {
		got, err := Parse(tc.raw)
		require.NoError(t, err, tc.raw)
		require.Equal(t, tc.provider, got.Provider, tc.raw)
		require.Equal(t, tc.variant, got.Variant, tc.raw)
		require.Equal(t, tc.arg, got.Arg, tc.raw)
	}

	for _, raw := range []string{"", " ", ":x", "x.:a", ".linux:a"} {
		_, err := Parse(raw)
		require.Error(t, err, raw)
	}
}

func TestMatchesPlatform(t *testing.T) {
	t.Parallel()

	require.True(t, MatchesPlatform("", "linux", "amd64"))
	require.True(t, MatchesPlatform("linux", "linux", "amd64"))
	require.True(t, MatchesPlatform("*-amd64", "linux", "amd64"))
	require.True(t, MatchesPlatform("linux-amd64", "linux", "amd64"))
	require.True(t, MatchesPlatform("amd64", "linux", "amd64"))
	require.False(t, MatchesPlatform("darwin", "linux", "amd64"))
	require.False(t, MatchesPlatform("*-arm64", "linux", "amd64"))
}

type recordingProvider struct {
	name string
	runs []string
}

func (p *recordingProvider) Run(_ context.Context, _ string, r Rule) error {
	p.runs = append(p.runs, r.Arg)
	return nil
}

func TestRunnerDispatchesAndFiltersPlatform(t *testing.T) {
	t.Parallel()

	x := &recordingProvider{name: "x"}
	runner := &Runner{
		root:      t.TempDir(),
		goos:      "linux",
		goarch:    "amd64",
		providers: map[string]Provider{"x": x},
	}
	require.NoError(t, runner.RunAll(t.Context(), []string{
		"x.linux:one",
		"x.darwin:skipped",
		"x.*-amd64:two",
		"x.*-arm64:skipped",
	}))
	require.Equal(t, []string{"one", "two"}, x.runs)

	err := runner.Run(t.Context(), "nope:a")
	require.Error(t, err)
	require.Contains(t, err.Error(), `unknown rule provider "nope"`)
}

func TestXProviderRunsShellCommandAndHonorsPlatform(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runner := NewRunner(dir)
	require.NoError(t, runner.Run(t.Context(), "x:echo one >> order.txt"))
	require.NoError(t, runner.Run(t.Context(), "x."+runtime.GOOS+":echo two >> order.txt"))
	require.NoError(t, runner.Run(t.Context(), "x.not-this-os:echo nope >> order.txt"))

	data, err := os.ReadFile(filepath.Join(dir, "order.txt"))
	require.NoError(t, err)
	require.Equal(t, "one\ntwo\n", string(data))
}
