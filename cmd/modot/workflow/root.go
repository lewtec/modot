// Package workflow exposes lewkit workflow graph execution for make and ninja.
package workflow

import (
	"context"

	"github.com/lewtec/lewkit/x/cmd"
	lewflow "github.com/lewtec/lewkit/x/workflow"
	makefile "github.com/lewtec/lewkit/x/workflow/make"
	"github.com/lewtec/modot/internal/afterwait"
	"github.com/lewtec/modot/internal/rule"
	"github.com/lewtec/modot/internal/workflowrun"
)

// Command groups the workflow graph subcommands.
type Command struct {
	Make  *MakeCommand
	Ninja *NinjaCommand
}

func (Command) Description() string {
	return "Run a build graph from a makefile or ninja file"
}

// MakeCommand builds targets from a makefile.
type MakeCommand struct {
	file    cmd.StringArg   `short:"f" long:"file" default:"Makefile" help:"makefile to read"`
	dir     cmd.WorkDirArg  `short:"C" long:"directory" help:"directory recipes run in"`
	noPrint cmd.Flag        `long:"no-print-directory" help:"accepted and ignored"`
	silent  cmd.Flag        `short:"s" long:"silent" help:"accepted and ignored"`
	quiet   cmd.Flag        `long:"quiet" help:"accepted and ignored"`
	rest    []cmd.StringArg `help:"targets, or NAME=value"`
}

func (MakeCommand) Description() string {
	return "build targets from a makefile"
}

func (c *MakeCommand) Run(ctx context.Context) error {
	assigns, targets := makefile.ParseArgs(cmd.Values(c.rest))
	dir := c.dir.Value()
	file := lewflow.Join(dir, c.file.Value())
	run := func(ctx context.Context) error {
		return workflowrun.Make(ctx, file, dir, assigns, targets)
	}
	return runOrAfterWait(ctx, run)
}

// NinjaCommand builds targets from a ninja file.
type NinjaCommand struct {
	file cmd.StringArg   `short:"f" long:"file" default:"build.ninja" help:"ninja file to read"`
	dir  cmd.WorkDirArg  `short:"C" long:"directory" help:"directory recipes run in"`
	rest []cmd.StringArg `help:"targets"`
}

func (NinjaCommand) Description() string {
	return "build targets from a ninja file"
}

func (c *NinjaCommand) Run(ctx context.Context) error {
	targets := cmd.Values(c.rest)
	dir := c.dir.Value()
	file := lewflow.Join(dir, c.file.Value())
	run := func(ctx context.Context) error {
		return workflowrun.Ninja(ctx, file, dir, targets)
	}
	return runOrAfterWait(ctx, run)
}

// runOrAfterWait defers interactive graphs until the progress UI is gone.
func runOrAfterWait(ctx context.Context, run func(context.Context) error) error {
	if workflowrun.Interactive(ctx) {
		registered := afterwait.Register(ctx, func() error {
			return run(rule.WithInteractive(context.WithoutCancel(ctx)))
		})
		if registered {
			return nil
		}
	}
	return run(ctx)
}
