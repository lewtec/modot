package ci

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	lewgit "github.com/lewtec/lewkit/x/git"
	"github.com/lewtec/modot/internal/configcue"
	"github.com/lewtec/modot/internal/rule"
)

type config struct {
	Steps []string `json:"steps"`
}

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
			return fmt.Errorf("no ci.steps configured in modot.cue")
		}
		return fmt.Errorf("decode ci config: %w", err)
	}
	runner := rule.NewRunner(root)
	return runner.RunAll(ctx, raw.Steps)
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
