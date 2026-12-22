package codebase

import (
	"context"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/lewkit/x/taskgroup/progress"
	lewdriver "github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/lewtec/modot/internal/afterwait"
	_ "github.com/lewtec/modot/internal/rule/prelude"
)

type Run struct {
	Interactive cmd.Flag `long:"interactive" help:"Run steps with real terminal stdio for TUI commands like make menuconfig"`
	rules       []cmd.StringArg
}

func (Run) Description() string {
	return "Run rule steps in order (mise:task, make[:target], ninja[:target], taskfile[:task], modot:format/lint, x[.<shell>]:command)"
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
	// A single root step owns the terminal: passthrough directly when running
	// in an interactive terminal (e.g. `codebase run make:menuconfig`).
	// Multi-step runs keep the taskgroup line writer unless --interactive.
	passthrough := r.Interactive.Value() || (len(raws) == 1 && progress.Interactive())
	if passthrough {
		afterwait.Register(ctx, func() error {
			// Session.Wait cancels the task context, so detach the after-wait run.
			ictx := lewdriver.WithInteractive(context.WithoutCancel(ctx))
			return lewdriver.NewRunner(root).RunAll(ictx, raws)
		})
		return nil
	}
	return lewdriver.NewRunner(root).RunAll(ctx, raws)
}
