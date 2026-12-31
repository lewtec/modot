package mise

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	execdriver "github.com/lewtec/modot/internal/driver/exec"
	"github.com/lewtec/modot/internal/rule"
	"github.com/lewtec/modot/internal/tool"
)

// Provider runs mise tasks.
type Provider struct {
	mu    sync.Mutex
	tasks map[string]map[string]bool
}

var (
	ErrTaskRequired = errors.New("mise rule requires a task after ':'")
	ErrTaskNotFound = errors.New("mise task not found")
)

func (*Provider) Name() string { return "mise" }

func (p *Provider) Run(ctx context.Context, root string, step rule.Step) error {
	task := strings.TrimSpace(step.Arg)
	if task == "" {
		return ErrTaskRequired
	}
	tasks, err := p.loadTasks(ctx, root)
	if err != nil {
		return err
	}
	if !tasks[task] {
		names := make([]string, 0, len(tasks))
		for name := range tasks {
			names = append(names, name)
		}
		sort.Strings(names)
		return fmt.Errorf("%w: %q (available: %s)", ErrTaskNotFound, task, strings.Join(names, ", "))
	}
	mise, err := p.binary(ctx, root)
	if err == nil {
		return rule.RunCommand(ctx, root, mise, "run", task)
	}
	return err
}

func (*Provider) binary(ctx context.Context, root string) (string, error) {
	return tool.ResolveLazyToolAt(ctx, root, "mise", "mise")
}

func (p *Provider) loadTasks(ctx context.Context, root string) (map[string]bool, error) {
	p.mu.Lock()
	if cached, ok := p.tasks[root]; ok {
		p.mu.Unlock()
		return cached, nil
	}
	p.mu.Unlock()

	mise, err := p.binary(ctx, root)
	if err != nil {
		return nil, err
	}
	cmd, err := execdriver.Run(ctx, mise, "tasks", "ls", "--json")
	if err != nil {
		return nil, err
	}
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("mise tasks ls: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var entries []struct {
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil {
		return nil, fmt.Errorf("parse mise tasks: %w", err)
	}
	tasks := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Name != "" {
			tasks[entry.Name] = true
		}
		for _, alias := range entry.Aliases {
			if alias != "" {
				tasks[alias] = true
			}
		}
	}
	p.mu.Lock()
	if p.tasks == nil {
		p.tasks = map[string]map[string]bool{}
	}
	p.tasks[root] = tasks
	p.mu.Unlock()
	return tasks, nil
}

func init() {
	rule.Register(&Provider{})
}
