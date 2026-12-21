package x

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShellArgs(t *testing.T) {
	t.Parallel()

	require.Equal(t, []string{"-c", "ls -lha"}, shellArgs("sh", "ls -lha"))
	require.Equal(t, []string{"-c", "ls -lha"}, shellArgs("/usr/bin/bash", "ls -lha"))
	require.Equal(t, []string{"-c", "ls -lha"}, shellArgs("fish", "ls -lha"))
	require.Equal(t, []string{"-Command", "Get-ChildItem"}, shellArgs("pwsh", "Get-ChildItem"))
	require.Equal(t, []string{"-Command", "Get-ChildItem"}, shellArgs("/usr/bin/powershell.exe", "Get-ChildItem"))
	require.Equal(t, []string{"/c", "dir"}, shellArgs("cmd.exe", "dir"))
}
