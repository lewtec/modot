package modot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/lewtec/lewkit/x/taskgroup"
	"github.com/lewtec/lewkit/x/workflow"
	lewdriver "github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/lewtec/modot/internal/checks/formatter"
	"github.com/lewtec/modot/internal/checks/lint"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"
)

// Provider runs modot's built-in codebase checks.
type Provider struct{}

var (
	ErrLintFindings  = errors.New("lint found issues")
	ErrUnknownAction = errors.New("unknown modot action")
)

func (Provider) Name() string { return "modot" }

func (Provider) Build(_ context.Context, req lewdriver.Request) (lewdriver.Plan, error) {
	root := req.Root
	action := strings.TrimSpace(req.Step.Arg)
	var run func(context.Context) error
	switch action {
	case "format":
		run = func(ctx context.Context) error {
			return formatter.RunAll(ctx, root)
		}
	case "lint":
		run = func(ctx context.Context) error {
			report, err := lint.RunAll(ctx, root)
			if err != nil {
				return err
			}
			if count := logFindings(report); count > 0 {
				return fmt.Errorf("%w: %d issue(s)", ErrLintFindings, count)
			}
			return nil
		}
	default:
		return lewdriver.Plan{}, fmt.Errorf("%w %q (want format or lint)", ErrUnknownAction, req.Step.Arg)
	}
	name := req.Step.String()
	task := workflow.Func(func(ctx context.Context, _ *taskgroup.Status) error {
		return run(ctx)
	})
	return lewdriver.SingleStep(root, name, name, task), nil
}

func logFindings(report *sarif.Report) int {
	if report == nil {
		return 0
	}
	count := 0
	for _, run := range report.Runs {
		toolName := ""
		if run.Tool != nil && run.Tool.Driver != nil && run.Tool.Driver.Name != nil {
			toolName = *run.Tool.Driver.Name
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

func init() {
	lewdriver.Register(Provider{})
}
