package codebase

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lewtec/lewkit/x/cmd"
	"github.com/lewtec/modot/internal/configcue"
	_ "github.com/lewtec/modot/internal/driver/prelude"
	"github.com/lewtec/modot/internal/svu"

	"github.com/stretchr/testify/require"
)

func TestVersionDefaultActionIsCurrent(t *testing.T) {
	t.Parallel()
	v, err := cmd.Parse[Version]()
	require.NoError(t, err)
	require.Equal(t, "current", v.Action.Value())
}

func TestVersionOptionsFromCUEConfig(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.cue"), []byte(`package modot

version: {
	prefix: ""
	pattern: "release-*"
	mode: "current"
	output: "rel-"
	prerelease: "beta"
	metadata: "build"
	always: true
	v0: true
	directories: ["pkg", "cmd"]
}
`), 0o644))

	cfg, err := configcue.LoadForWorkspace(t.Context(), dir)
	require.NoError(t, err)
	opts, err := versionOptions(cfg)
	require.NoError(t, err)
	var got svu.Options
	for _, opt := range opts {
		opt(&got)
	}
	require.Equal(t, "", got.Prefix)
	require.Equal(t, "release-*", got.Pattern)
	require.Equal(t, svu.TagModeCurrent, got.TagMode)
	require.Equal(t, "rel-", got.PrefixOutput)
	require.Equal(t, "beta", got.PreRelease)
	require.Equal(t, "build", got.Metadata)
	require.True(t, got.Always)
	require.True(t, got.KeepV0)
	require.Equal(t, []string{"pkg", "cmd"}, got.Directories)
}

func TestVersionOptionsDefaultWhenMissing(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.cue"), []byte("package modot\n"), 0o644))
	cfg, err := configcue.LoadForWorkspace(t.Context(), dir)
	require.NoError(t, err)
	opts, err := versionOptions(cfg)
	require.NoError(t, err)
	require.Empty(t, opts)
}

func TestVersionOptionsCanDisableDefaults(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.cue"), []byte(`package modot

version: {
	prefix: "v"
	always: false
	v0: false
}
`), 0o644))
	cfg, err := configcue.LoadForWorkspace(t.Context(), dir)
	require.NoError(t, err)
	opts, err := versionOptions(cfg)
	require.NoError(t, err)
	var got svu.Options
	for _, opt := range opts {
		opt(&got)
	}
	require.Equal(t, "v", got.Prefix)
	require.False(t, got.Always)
	require.False(t, got.KeepV0)
}

func TestVersionDefaultsMatchStandardRepoSVUConfig(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
	}
	run("init", "--quiet")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	run("commit", "--allow-empty", "-m", "chore: init")
	run("tag", "0.20.4")
	run("commit", "--allow-empty", "-m", "chore: maintenance")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.cue"), []byte("package modot\n"), 0o644))

	cfg, err := configcue.LoadForWorkspace(t.Context(), dir)
	require.NoError(t, err)
	opts, err := versionOptions(cfg)
	require.NoError(t, err)

	next, err := svu.Bump(t.Context(), dir, svu.ActionNext, opts...)
	require.NoError(t, err)
	require.Equal(t, "0.20.5", next, "default has no prefix and always bumps patch")

	run("commit", "--allow-empty", "-m", "feat!: breaking")
	next, err = svu.Bump(t.Context(), dir, svu.ActionNext, opts...)
	require.NoError(t, err)
	require.Equal(t, "0.21.0", next, "breaking before 1.0.0 bumps minor, not major")
}

func TestVersionFromCUEConfig(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
	}
	run("init", "--quiet")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	run("commit", "--allow-empty", "-m", "chore: init")
	run("tag", "1.2.3")
	run("commit", "--allow-empty", "-m", "chore: nothing")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "modot.cue"), []byte(`package modot

version: {
	prefix: ""
	always: true
	v0: true
}
`), 0o644))

	cfg, err := configcue.LoadForWorkspace(t.Context(), dir)
	require.NoError(t, err)
	opts, err := versionOptions(cfg)
	require.NoError(t, err)
	version, err := svu.Bump(t.Context(), dir, svu.ActionNext, opts...)
	require.NoError(t, err)
	require.Equal(t, "1.2.4", version)
}
