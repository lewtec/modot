package codebase

import (
	"context"

	"github.com/lewtec/lewkit/x/cmd"
	lewdriver "github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/lewtec/modot/internal/afterwait"
	_ "github.com/lewtec/modot/internal/rule/prelude"
)

type Run struct {
	Interactive cmd.Flag `long:"interactive" help:"Run steps with real terminal stdio for TUI commands like make menuconfig"`
	rules       []cmd.StringArg
}

func (Run) Description() string {
	return "Run rule steps in order (mise:task, make[:target], ninja[:target], modot:format/lint, x[.<shell>]:command)"
}

func (r *Run) Run(ctx context.Context) error {
	raws := cmd.Values(r.rules)
	if len(raws) == 0 {
		return cmd.ErrUsage
	}
	root, err := gitRoot(ctx)
	if err != nil {
		return err
	}
	// TUI recipes such as menuconfig need the real terminal, so pass-through
	// is opt-in. Without --interactive every step runs inside the progress view.
	if r.Interactive.Value() {
		afterwait.Register(ctx, func() error {
			// Session.Wait cancels the task context, so detach the after-wait run.
			ictx := lewdriver.WithInteractive(context.WithoutCancel(ctx))
			return lewdriver.NewRunner(root).RunAll(ictx, raws)
		})
		return nil
	}
	return lewdriver.NewRunner(root).RunAll(ctx, raws)
}
