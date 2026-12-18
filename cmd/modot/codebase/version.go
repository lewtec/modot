package codebase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lewtec/lewkit/x/cmd"
	lewgit "github.com/lewtec/lewkit/x/git"
	"github.com/lewtec/modot/internal/configcue"
	"github.com/lewtec/modot/internal/svu"
)

type Version struct {
	Action cmd.StringArg `default:"next" help:"Version bump action (next, major, minor, patch, current, prerelease)"`
}

func (Version) Description() string {
	return "Calculate the project version from git (svu-compatible, configured in modot.cue)"
}

type versionConfig struct {
	Prefix      *string  `json:"prefix"`
	Pattern     *string  `json:"pattern"`
	Mode        *string  `json:"mode"`
	Output      *string  `json:"output"`
	PreRelease  *string  `json:"prerelease"`
	Metadata    *string  `json:"metadata"`
	Always      *bool    `json:"always"`
	V0          *bool    `json:"v0"`
	Directories []string `json:"directories"`
}

func (v *Version) Run(ctx context.Context) error {
	root, err := gitRoot(ctx)
	if err != nil {
		return err
	}
	cfg, err := configcue.LoadForWorkspace(ctx, root)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	action, err := svu.ParseAction(v.Action.Value())
	if err != nil {
		return err
	}
	opts, err := versionOptions(cfg)
	if err != nil {
		return err
	}
	version, err := svu.Bump(ctx, root, action, opts...)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, version)
	return err
}

func gitRoot(ctx context.Context) (string, error) {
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

func versionOptions(cfg *configcue.Config) ([]svu.Option, error) {
	var raw versionConfig
	if err := cfg.Decode("version", &raw); err != nil {
		if errors.Is(err, configcue.ErrKeyNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("decode version config: %w", err)
	}

	var opts []svu.Option
	if raw.Prefix != nil {
		opts = append(opts, svu.WithPrefix(*raw.Prefix))
	}
	if raw.Pattern != nil {
		opts = append(opts, svu.WithPattern(*raw.Pattern))
	}
	if raw.Mode != nil {
		switch *raw.Mode {
		case svu.TagModeAll:
			opts = append(opts, svu.ForAllBranches())
		case svu.TagModeCurrent:
			opts = append(opts, svu.ForCurrentBranch())
		default:
			return nil, fmt.Errorf("invalid version.mode %q (want %q or %q)", *raw.Mode, svu.TagModeAll, svu.TagModeCurrent)
		}
	}
	if raw.Output != nil {
		opts = append(opts, svu.WithPrefixOutput(*raw.Output))
	}
	if raw.PreRelease != nil {
		opts = append(opts, svu.WithPreRelease(*raw.PreRelease))
	}
	if raw.Metadata != nil {
		opts = append(opts, svu.WithMetadata(*raw.Metadata))
	}
	if raw.Always != nil {
		opts = append(opts, svu.WithAlways(*raw.Always))
	}
	if raw.V0 != nil {
		opts = append(opts, svu.WithKeepV0(*raw.V0))
	}
	if len(raw.Directories) > 0 {
		opts = append(opts, svu.WithDirectories(raw.Directories...))
	}
	return opts, nil
}
