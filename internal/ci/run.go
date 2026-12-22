package ci

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	lewgit "github.com/lewtec/lewkit/x/git"
	lewdriver "github.com/lewtec/lewkit/x/workflow/driver"
	"github.com/lewtec/modot/internal/configcue"
	_ "github.com/lewtec/modot/internal/rule/prelude"
)

type config struct {
	Steps []any `json:"steps"`
}

// ErrNoCISteps is returned when modot.cue has no ci block.
var ErrNoCISteps = errors.New("no ci.steps configured in modot.cue")

// Run executes the ordered rule list from the CUE `ci.steps` block.
func Run(ctx context.Context, dir string) error {
	root, err := resolveRoot(ctx, dir)
	if err != nil {
		return err
	}
	cfg, err := configcue.LoadForWorkspace(ctx, root)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	var raw config
	if err := cfg.Decode("ci", &raw); err != nil {
		if errors.Is(err, configcue.ErrKeyNotFound) {
			return ErrNoCISteps
		}
		return fmt.Errorf("decode ci config: %w", err)
	}
	runner := lewdriver.NewRunner(root)
	for i, rawStep := range raw.Steps {
		step, err := lewdriver.FromValue(rawStep)
		if err != nil {
			return fmt.Errorf("ci.steps[%d]: %w", i, err)
		}
		if err := runner.RunStep(ctx, step); err != nil {
			return err
		}
	}
	return nil
}

func resolveRoot(ctx context.Context, dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("getwd: %w", err)
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve dir: %w", err)
	}
	if info, ok := (&lewgit.Git{}).Info(ctx, abs); ok && info.Toplevel != "" {
		return info.Toplevel, nil
	}
	return abs, nil
}
