// Package workflowrun runs lewkit build graphs on a modot task session.
package workflowrun

import (
	"context"
	"os"
	"strings"

	"github.com/lewtec/lewkit/x/taskgroup"
	lewflow "github.com/lewtec/lewkit/x/workflow"
	makefile "github.com/lewtec/lewkit/x/workflow/make"
	"github.com/lewtec/lewkit/x/workflow/ninja"
	execdriver "github.com/lewtec/modot/internal/driver/exec"
	"github.com/lewtec/modot/internal/rule"
)

// InteractiveEnv marks child processes whose make/ninja recipes own the terminal.
const InteractiveEnv = "MODOT_INTERACTIVE"

// Interactive reports whether the graph must use real terminal stdio.
func Interactive(ctx context.Context) bool {
	return rule.Interactive(ctx) || os.Getenv(InteractiveEnv) == "1"
}

// Make loads a makefile and runs targets through the workflow graph.
func Make(ctx context.Context, file, dir string, assigns, targets []string) error {
	parsed, err := makefile.Load(ctx, file, dir, assigns, targets)
	if err != nil {
		return err
	}
	graph, err := parsed.Graph(ctx, targets)
	if err != nil {
		return err
	}
	return Graph(ctx, graph, targets)
}

// Ninja loads a ninja file and runs targets through the workflow graph.
func Ninja(ctx context.Context, file, dir string, targets []string) error {
	parsed, err := ninja.Load(ctx, file, dir)
	if err != nil {
		return err
	}
	graph, err := parsed.Graph(targets)
	if err != nil {
		return err
	}
	return Graph(ctx, graph, targets)
}

// Graph runs graph targets in order on ctx's session. Interactive runs use a
// fresh session with direct terminal stdio so TUI recipes like menuconfig work
// even after the progress session has stopped.
func Graph(ctx context.Context, graph lewflow.Graph, targets []string) error {
	if Interactive(ctx) {
		return runInteractive(ctx, graph, targets)
	}
	if taskgroup.FromContext(ctx) == nil {
		_, err := lewflow.Run(ctx, graph, targets)
		return err
	}
	future, err := lewflow.Run(ctx, graph, targets)
	if err != nil {
		return err
	}
	return future.Wait(ctx)
}

func runInteractive(ctx context.Context, graph lewflow.Graph, targets []string) error {
	rewriteCommands(&graph)
	session, runCtx := taskgroup.New(context.WithoutCancel(ctx), taskgroup.DefaultLimits())
	future, err := lewflow.Run(runCtx, graph, targets)
	if err == nil {
		err = future.Wait(runCtx)
	}
	if waitErr := session.Wait(); err == nil {
		err = waitErr
	}
	return err
}

func rewriteCommands(graph *lewflow.Graph) {
	for i := range graph.Steps {
		tasks := graph.Steps[i].Tasks
		for j, task := range tasks {
			switch cmd := task.(type) {
			case lewflow.Command:
				tasks[j] = interactiveCommand{command: cmd}
			case *lewflow.Command:
				tasks[j] = interactiveCommand{command: *cmd}
			case lewflow.DeferredCommand:
				tasks[j] = interactiveDeferred{deferred: cmd}
			case *lewflow.DeferredCommand:
				tasks[j] = interactiveDeferred{deferred: *cmd}
			}
		}
	}
}

type interactiveDeferred struct {
	deferred lewflow.DeferredCommand
}

func (d interactiveDeferred) Run(ctx context.Context, st *taskgroup.Status) error {
	if d.deferred.Expand == nil {
		return nil
	}
	cmds, err := d.deferred.Expand(ctx)
	if err != nil {
		return err
	}
	for _, cmd := range cmds {
		if err := runInteractiveCommand(ctx, cmd); err != nil {
			return err
		}
	}
	return nil
}

type interactiveCommand struct {
	command lewflow.Command
}

func (c interactiveCommand) Run(ctx context.Context, _ *taskgroup.Status) error {
	return runInteractiveCommand(ctx, c.command)
}

func runInteractiveCommand(ctx context.Context, command lewflow.Command) error {
	if strings.TrimSpace(command.Text) == "" {
		return nil
	}
	cmd, err := execdriver.Run(ctx, "sh", "-c", command.Text)
	if err != nil {
		return err
	}
	cmd.Dir = command.Dir
	if cmd.Dir == "" {
		cmd.Dir = lewflow.Dir(ctx)
	}
	cmd.Env = withInteractive(command.Env)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	if err != nil && !command.Ignore {
		return err
	}
	return nil
}

func withInteractive(env []string) []string {
	if len(env) == 0 {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if ok && key == InteractiveEnv {
			if found {
				continue
			}
			out = append(out, InteractiveEnv+"=1")
			found = true
			continue
		}
		out = append(out, kv)
	}
	if !found {
		out = append(out, InteractiveEnv+"=1")
	}
	return out
}
