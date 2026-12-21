package modot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/lewtec/modot/internal/checks/formatter"
	"github.com/lewtec/modot/internal/checks/lint"
	"github.com/lewtec/modot/internal/rule"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"
)

// Provider runs modot's built-in codebase checks.
type Provider struct{}

var (
	ErrLintFindings  = errors.New("lint found issues")
	ErrUnknownAction = errors.New("unknown modot action")
)

func (Provider) Name() string { return "modot" }

func (Provider) Run(ctx context.Context, root string, step rule.Step) error {
	switch strings.TrimSpace(step.Arg) {
	case "format":
		return formatter.RunAll(ctx, root)
	case "lint":
		report, err := lint.RunAll(ctx, root)
		if err != nil {
			return err
		}
		if count := logFindings(report); count > 0 {
			return fmt.Errorf("%w: %d issue(s)", ErrLintFindings, count)
		}
		return nil
	default:
		return fmt.Errorf("%w %q (want format or lint)", ErrUnknownAction, step.Arg)
	}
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
	rule.Register(Provider{})
}
