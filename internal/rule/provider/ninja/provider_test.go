package ninja_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/lewtec/modot/internal/driver/exec/native"
	"github.com/lewtec/modot/internal/rule"
	ninjaprovider "github.com/lewtec/modot/internal/rule/provider/ninja"
	"github.com/stretchr/testify/require"
)

func TestProviderRunsNinjaFileWithoutNinjaBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "build.ninja"), []byte(`
rule gen
  command = echo hello > $out
build out.txt: gen
default out.txt
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	err := ninjaprovider.Provider{}.Run(t.Context(), dir, rule.Step{Provider: "ninja", Arg: "out.txt"})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	require.NoError(t, err)
	require.Equal(t, "hello\n", string(data))
}

func shOnlyPath(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.Symlink(sh, filepath.Join(bin, "sh")))
	return bin
}
