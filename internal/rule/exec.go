package rule

import (
	"context"
	"os"

	execdriver "github.com/lewtec/modot/internal/driver/exec"
)

type interactiveKey struct{}

// WithInteractive marks ctx so rule commands bypass the taskgroup line writer
// and inherit the process terminal directly. Use with afterwait for TUI
// commands such as make menuconfig.
func WithInteractive(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

// Interactive reports whether ctx marks commands for direct terminal stdio.
func Interactive(ctx context.Context) bool {
	interactive, ok := ctx.Value(interactiveKey{}).(bool)
	return ok && interactive
}

// RunCommand executes name with args in root, wiring stdio to the process.
func RunCommand(ctx context.Context, root, name string, args ...string) error {
	cmd, err := execdriver.Run(ctx, name, args...)
	if err != nil {
		return err
	}
	cmd.Dir = root
	cmd.Stdin = os.Stdin
	if Interactive(ctx) {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	// Non-interactive rules keep the taskgroup line writer so progress UI and
	// log capture see child output; execdriver.Run attaches cmd.Stderr to it.
	if cmd.Stdout == nil {
		if cmd.Stderr != nil {
			cmd.Stdout = cmd.Stderr
		} else {
			cmd.Stdout = os.Stdout
		}
	}
	return cmd.Run()
}
