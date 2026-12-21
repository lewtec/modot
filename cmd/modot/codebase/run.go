package codebase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lewtec/lewkit/x/cmd"
	lewgit "github.com/lewtec/lewkit/x/git"
	"github.com/lewtec/lewkit/x/taskgroup/progress"
	"github.com/lewtec/modot/internal/afterwait"
	"github.com/lewtec/modot/internal/rule"
	_ "github.com/lewtec/modot/internal/rule/prelude"
)

type Run struct {
	Interactive cmd.Flag `long:"interactive" help:"Run steps with real terminal stdio for TUI commands like make menuconfig"`
	rules       []cmd.StringArg
}

func (Run) Description() string {
	return "Run rule steps in order (mise:task, make[:target], modot:format/lint, x[.<shell>]:command)"
}

func (r *Run) Run(ctx context.Context) error {
	raws := cmd.Values(r.rules)
	if len(raws) == 0 {
		return errors.New("usage: modot codebase run <rule> [<rule>...]")
	}
	root, err := ruleRoot(ctx)
	if err != nil {
		return err
	}
	// A single root step owns the terminal: passthrough directly when running
	// in an interactive terminal (e.g. `codebase run make:menuconfig`).
	// Multi-step runs keep the taskgroup line writer unless --interactive.
	passthrough := r.Interactive.Value() || (len(raws) == 1 && progress.Interactive())
	if passthrough {
		afterwait.Register(ctx, func() error {
			ictx := rule.WithInteractive(context.WithoutCancel(ctx))
			return rule.NewRunner(root).RunAll(ictx, raws)
		})
		return nil
	}
	return rule.NewRunner(root).RunAll(ctx, raws)
}

func ruleRoot(ctx context.Context) (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	abs, err := filepath.Abs(wd)
	if err != nil {
		return "", fmt.Errorf("resolve dir: %w", err)
	}
	if info, ok := (&lewgit.Git{}).Info(ctx, abs); ok && info.Toplevel != "" {
		return info.Toplevel, nil
	}
	return abs, nil
}
