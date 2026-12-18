package rule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/lewtec/modot/internal/checks/formatter"
	"github.com/lewtec/modot/internal/checks/lint"
	execdriver "github.com/lewtec/modot/internal/driver/exec"
	"github.com/lewtec/modot/internal/tool"

	"github.com/owenrumney/go-sarif/v2/sarif"
)

// Provider runs one rule kind.
type Provider interface {
	Run(ctx context.Context, root string, r Rule) error
}

// Runner dispatches parsed rules to registered providers.
type Runner struct {
	root      string
	goos      string
	goarch    string
	providers map[string]Provider
}

// NewRunner creates a runner anchored at root using the host platform.
func NewRunner(root string) *Runner {
	return &Runner{
		root:   root,
		goos:   runtime.GOOS,
		goarch: runtime.GOARCH,
		providers: map[string]Provider{
			"mise":  &miseProvider{},
			"make":  makeProvider{},
			"modot": modotProvider{},
			"x":     xProvider{},
		},
	}
}

// Run executes one rule reference.
func (r *Runner) Run(ctx context.Context, raw string) error {
	parsed, err := Parse(raw)
	if err != nil {
		return err
	}
	if !MatchesPlatform(parsed.Variant, r.goos, r.goarch) {
		slog.Info("rule skipped (platform mismatch)",
			"rule", parsed.Raw,
			"platform", r.goos+"-"+r.goarch,
		)
		return nil
	}
	provider, ok := r.providers[parsed.Provider]
	if !ok {
		names := make([]string, 0, len(r.providers))
		for name := range r.providers {
			names = append(names, name)
		}
		sort.Strings(names)
		return fmt.Errorf("unknown rule provider %q (known: %s)", parsed.Provider, strings.Join(names, ", "))
	}
	slog.Info("run rule", "rule", parsed.Raw, "provider", parsed.Provider)
	if err := provider.Run(ctx, r.root, parsed); err != nil {
		return fmt.Errorf("rule %q: %w", parsed.Raw, err)
	}
	return nil
}

// RunAll executes rule references in order.
func (r *Runner) RunAll(ctx context.Context, rules []string) error {
	for _, raw := range rules {
		if err := r.Run(ctx, raw); err != nil {
			return err
		}
	}
	return nil
}

func runCommand(ctx context.Context, root, name string, args ...string) error {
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

type xProvider struct{}

func (xProvider) Run(ctx context.Context, root string, r Rule) error {
	command := strings.TrimSpace(r.Arg)
	if command == "" {
		return fmt.Errorf("x rule requires a command after ':'")
	}
	return runCommand(ctx, root, "sh", "-c", command)
}

type makeProvider struct{}

func (makeProvider) Run(ctx context.Context, root string, r Rule) error {
	args := []string{}
	if target := strings.TrimSpace(r.Arg); target != "" {
		args = append(args, target)
	}
	return runCommand(ctx, root, "make", args...)
}

type modotProvider struct{}

func (modotProvider) Run(ctx context.Context, root string, r Rule) error {
	switch strings.TrimSpace(r.Arg) {
	case "format":
		return formatter.RunAll(ctx, root)
	case "lint":
		report, err := lint.RunAll(ctx, root)
		if err != nil {
			return err
		}
		if count := logFindings(report); count > 0 {
			return fmt.Errorf("lint found %d issue(s)", count)
		}
		return nil
	default:
		return fmt.Errorf("unknown modot action %q (want format or lint)", r.Arg)
	}
}

func logFindings(report *sarif.Report) int {
	if report == nil {
		return 0
	}
	count := 0
	for _, run := range report.Runs {
		toolName := ""
		if run.Tool.Driver.Name != "" {
			toolName = run.Tool.Driver.Name
		}
		for _, result := range run.Results {
			count++
			msg := ""
			if result.Message.Text != nil {
				msg = strings.Join(strings.Fields(*result.Message.Text), " ")
			}
			location := ""
			if len(result.Locations) > 0 && result.Locations[0].PhysicalLocation != nil {
				loc := result.Locations[0].PhysicalLocation
				if loc.ArtifactLocation != nil && loc.ArtifactLocation.URI != nil {
					location = *loc.ArtifactLocation.URI
				}
				if loc.Region != nil && loc.Region.StartLine != nil {
					location = fmt.Sprintf("%s:%d", location, *loc.Region.StartLine)
				}
			}
			slog.Error("lint finding", "tool", toolName, "location", location, "message", msg)
		}
	}
	return count
}

type miseProvider struct {
	tasks map[string]map[string]bool
}

func (p *miseProvider) Run(ctx context.Context, root string, r Rule) error {
	task := strings.TrimSpace(r.Arg)
	if task == "" {
		return fmt.Errorf("mise rule requires a task after ':'")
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
		return fmt.Errorf("mise task %q not found (available: %s)", task, strings.Join(names, ", "))
	}
	mise, err := p.binary(ctx, root)
	if err != nil {
		return err
	}
	return runCommand(ctx, root, mise, "run", task)
}

func (p *miseProvider) binary(ctx context.Context, root string) (string, error) {
	return tool.ResolveLazyToolAt(ctx, root, "mise", "mise")
}

func (p *miseProvider) loadTasks(ctx context.Context, root string) (map[string]bool, error) {
	if p.tasks == nil {
		p.tasks = map[string]map[string]bool{}
	}
	if cached, ok := p.tasks[root]; ok {
		return cached, nil
	}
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
	p.tasks[root] = tasks
	return tasks, nil
}
