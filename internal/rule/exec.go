package rule

import (
	"context"
	"os"

	execdriver "github.com/lewtec/modot/internal/driver/exec"
)

// RunCommand executes name with args in root, wiring stdio to the process.
func RunCommand(ctx context.Context, root, name string, args ...string) error {
	cmd, err := execdriver.Run(ctx, name, args...)
	if err != nil {
		return err
	}
	cmd.Dir = root
	cmd.Stdin = os.Stdin
	if cmd.Stdout == nil {
		if cmd.Stderr != nil {
			cmd.Stdout = cmd.Stderr
		} else {
			cmd.Stdout = os.Stdout
		}
	}
	return cmd.Run()
}
