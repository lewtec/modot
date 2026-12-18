package ci

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/lewtec/modot/internal/driver/env/native"
	_ "github.com/lewtec/modot/internal/driver/exec/native"

	"github.com/stretchr/testify/require"
)

func writeCue(t *testing.T, dir, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.cue"), []byte("package modot\n"+body), 0o644))
}

func TestRunExecutesStepsInOrder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeCue(t, dir, fmt.Sprintf(`
ci: {
	steps: [
		"x:echo one >> order.txt",
		"x.%s:echo two >> order.txt",
		"x.not-this-platform:echo nope >> order.txt",
		"x:echo three >> order.txt",
	]
}
`, runtime.GOOS))
	require.NoError(t, Run(t.Context(), dir))
	data, err := os.ReadFile(filepath.Join(dir, "order.txt"))
	require.NoError(t, err)
	require.Equal(t, "one\ntwo\nthree\n", string(data))
}

func TestRunRequiresCISteps(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeCue(t, dir, "")
	err := Run(t.Context(), dir)
	require.Error(t, err)
	require.Contains(t, err.Error(), "no ci.steps configured")
}
