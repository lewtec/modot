package make_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	_ "github.com/lewtec/modot/internal/driver/exec/native"
	"github.com/lewtec/modot/internal/rule"
	makeprovider "github.com/lewtec/modot/internal/rule/provider/make"
	"github.com/stretchr/testify/require"
)

func TestProviderRunsMakefileWithoutMakeBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Makefile"), []byte(`
TEXT = from-file
all: product
product:
	echo $(TEXT) > product
`), 0o644))
	t.Setenv("PATH", shOnlyPath(t))

	err := makeprovider.Provider{}.Run(t.Context(), dir, rule.Step{Provider: "make", Arg: "product TEXT=from-arg"})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dir, "product"))
	require.NoError(t, err)
	require.Equal(t, "from-arg\n", string(data))
}

func shOnlyPath(t *testing.T) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	require.NoError(t, err)
	bin := t.TempDir()
	require.NoError(t, os.Symlink(sh, filepath.Join(bin, "sh")))
	return bin
}
