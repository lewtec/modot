package lint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/lewtec/lewkit/x/taskgroup"
	"github.com/lewtec/modot/internal/checks"
	"github.com/lewtec/modot/internal/checks/codec"

	"github.com/owenrumney/go-sarif/v3/pkg/report/v210/sarif"
)

type toolFailure struct {
	name string
	err  error
}

func (f *toolFailure) Error() string {
	return f.name + ": " + f.err.Error()
}

func (f *toolFailure) Unwrap() error { return f.err }

type runResult struct {
	run     *sarif.Run
	failure *toolFailure
}

type lintItem struct {
	tool   checks.Tool
	detect checks.DetectResult
}

// RunAll loads CUE lint tools for dir, runs applicable ones in parallel, bundles SARIF.
// Tool execution failures and findings are returned in the report; execution
// failures are returned as an error so callers like `modot ci` can fail.
func RunAll(ctx context.Context, dir string) (*sarif.Report, error) {
	tools, err := checks.LoadToolsForDir(ctx, dir, "lint")
	if err != nil {
		return nil, err
	}
	var applicable []lintItem
	for _, t := range tools {
		if !t.Enable {
			continue
		}
		if t.Output == "" {
			slog.Warn("lint tool missing output codec; skipping", "tool", t.Name)
			continue
		}
		det, err := checks.EvaluateDetect(dir, t.Detect)
		if err != nil {
			if err != nil {
				slog.Error("unexpected error", "tool", t.Name, "context", "lint detect", "error", err)
			}
			continue
		}
		if !det.Applicable {
			slog.Debug("lint tool not applicable", "tool", t.Name)
			continue
		}
		applicable = append(applicable, lintItem{tool: t, detect: det})
	}
	if len(applicable) == 0 {
		return checks.BundleRuns()
	}

	// Control: ResolveCmd may EnsureInstalled (httpclient Internet).
	results, err := taskgroup.Map[lintItem, runResult]{
		Name:     "lint",
		Items:    applicable,
		PoolKind: taskgroup.Control,
		TaskName: func(_ int, it lintItem) string { return "lint:" + it.tool.Name },
		Fn: func(ctx context.Context, s *taskgroup.Status, it lintItem) (runResult, error) {
			s.Update("running " + it.tool.Name)
			run, err := runOne(ctx, dir, it)
			if err != nil {
				slog.Error("unexpected error", "linter", it.tool.Name, "context", "linter failed", "error", err)
				return runResult{failure: &toolFailure{name: it.tool.Name, err: err}}, nil
			}
			resultCount := 0
			if run != nil {
				resultCount = len(run.Results)
			}
			slog.Info("linter ok", "linter", it.tool.Name, "sarif_results", resultCount)
			return runResult{run: run}, nil
		},
	}.Run(ctx)
	if err != nil {
		return nil, err
	}
	runs := make([]*sarif.Run, 0, len(results))
	var failures []error
	for _, result := range results {
		if result.run != nil {
			runs = append(runs, result.run)
		}
		if result.failure != nil {
			failures = append(failures, result.failure)
		}
	}
	report, err := checks.BundleRuns(runs...)
	if err != nil {
		return nil, err
	}
	if len(failures) > 0 {
		return report, fmt.Errorf("linting failed for %d tools: %w", len(failures), errors.Join(failures...))
	}
	return report, nil
}

func runOne(ctx context.Context, dir string, it lintItem) (*sarif.Run, error) {
	t, det := it.tool, it.detect
	cmd, err := checks.BuildCmd(ctx, dir, t, det)
	if err != nil {
		return nil, err
	}
	stdout, stderr, runErr := checks.RunCapture(cmd)
	if runErr != nil && len(bytes.TrimSpace(stdout)) == 0 {
		return nil, fmt.Errorf("%s execution failed: %w (stderr: %s)", t.Name, runErr, string(stderr))
	}
	run, err := codec.Decode(t.Output, t.Name, stdout)
	if err != nil {
		if runErr != nil {
			return nil, fmt.Errorf("%s: %w (run: %v; stderr: %s)", t.Name, err, runErr, string(stderr))
		}
		return nil, fmt.Errorf("%s: %w", t.Name, err)
	}
	if run != nil {
		if run.Tool == nil {
			run.Tool = sarif.NewTool()
		}
		if run.Tool.Driver == nil {
			run.Tool.Driver = sarif.NewToolComponent()
		}
		if run.Tool.Driver.Name == nil || *run.Tool.Driver.Name == "" {
			run.Tool.Driver.Name = checks.StringPtr(t.Name)
		}
	}
	return run, nil
}
