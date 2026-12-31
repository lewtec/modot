package rule_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	_ "github.com/lewtec/modot/internal/driver/exec/native"
	"github.com/lewtec/modot/internal/rule"
	_ "github.com/lewtec/modot/internal/rule/prelude"

	"github.com/stretchr/testify/require"
)

func TestXProviderRunsShellArgvAndOverride(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runner := rule.NewRunner(dir)
	require.NoError(t, runner.Run(t.Context(), "x:echo one >> order.txt"))
	require.NoError(t, runner.RunArgv(t.Context(), []string{"sh", "-c", "echo two >> order.txt"}))

	shPath, err := exec.LookPath("sh")
	require.NoError(t, err)
	require.NoError(t, runner.Run(t.Context(), "x.sh:echo three >> order.txt"))
	require.NoError(t, runner.Run(t.Context(), "x."+shPath+":echo four >> order.txt"))

	data, err := os.ReadFile(filepath.Join(dir, "order.txt"))
	require.NoError(t, err)
	require.Equal(t, "one\ntwo\nthree\nfour\n", string(data))
}
