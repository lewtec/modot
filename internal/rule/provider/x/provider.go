package x

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/lewtec/modot/internal/driver/shell"
	"github.com/lewtec/modot/internal/rule"
)

// Provider runs explicit shell/argv commands.
type Provider struct{}

func (Provider) Name() string { return "x" }

func (Provider) Run(ctx context.Context, root string, step rule.Step) error {
	if len(step.Argv) > 0 {
		return rule.RunCommand(ctx, root, step.Argv[0], step.Argv[1:]...)
	}
	command := strings.TrimSpace(step.Arg)
	if command == "" {
		return fmt.Errorf("x rule requires a command after ':'")
	}
	shellPath := step.Shell
	if shellPath == "" {
		shellPath = defaultShell(ctx)
	}
	return rule.RunCommand(ctx, root, shellPath, shellArgs(shellPath, command)...)
}

func defaultShell(ctx context.Context) string {
	if path, err := shell.Path(ctx); err == nil && path != "" {
		return path
	}
	return "sh"
}

func shellArgs(shellPath, command string) []string {
	name := strings.ToLower(filepath.Base(shellPath))
	switch name {
	case "pwsh", "pwsh.exe", "powershell", "powershell.exe":
		return []string{"-Command", command}
	case "cmd", "cmd.exe":
		return []string{"/c", command}
	default:
		return []string{"-c", command}
	}
}

func init() {
	rule.Register(Provider{})
}
