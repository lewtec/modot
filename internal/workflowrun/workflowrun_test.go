package workflowrun_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/lewtec/modot/internal/driver/exec/native"
	"github.com/lewtec/modot/internal/rule"
	"github.com/lewtec/modot/internal/workflowrun"
	"github.com/stretchr/testify/require"
)

func TestMakeRunsGraph(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
all: out
out:
	echo ok > out
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	require.NoError(t, workflowrun.Make(t.Context(), filepath.Join(dir, "Makefile"), dir, nil, []string{"all"}))
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	require.Equal(t, "ok\n", string(data))
}

func TestInteractiveMakeSetsChildEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
all:
	echo $$MODOT_INTERACTIVE > env.txt
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	ctx := rule.WithInteractive(t.Context())
	require.NoError(t, workflowrun.Make(ctx, filepath.Join(dir, "Makefile"), dir, nil, []string{"all"}))
	data, err := os.ReadFile(filepath.Join(dir, "env.txt"))
	require.NoError(t, err)
	require.Equal(t, "1\n", string(data))
}

func TestInteractiveDeferredRecipeReadsOrderOnlyOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
all: | flags
	echo $(file < flags) > out
flags:
	echo hi > flags
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	ctx := rule.WithInteractive(t.Context())
	require.NoError(t, workflowrun.Make(ctx, filepath.Join(dir, "Makefile"), dir, nil, []string{"all"}))
	data, err := os.ReadFile(filepath.Join(dir, "out"))
	require.NoError(t, err)
	require.Equal(t, "hi\n", string(data))
}

func shOnlyPath(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.Symlink(sh, filepath.Join(bin, "sh")))
	return bin
}
