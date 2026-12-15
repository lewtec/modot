package tool_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lewtec/lewkit/x/errs"
	"github.com/lewtec/lewkit/x/taskgroup"
	lewtool "github.com/lewtec/lewkit/x/tool"
	"github.com/lewtec/lewkit/x/tool/github"
	"github.com/lewtec/lewkit/x/tool/registry"
	obsidian "github.com/lewtec/lewkit/x/tool/registry/obsidian"
	_ "github.com/lewtec/lewkit/x/tool/registry/prelude"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const registryInstallToolTimeout = 10 * time.Minute

var stepSummaryMu sync.Mutex

func appendStepSummary(s string) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	stepSummaryMu.Lock()
	defer stepSummaryMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, writeErr := f.WriteString(s)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		return
	}
}

func reportInstallFailure(name, msg string) {
	appendStepSummary(fmt.Sprintf("### `%s`\n\n```\n%s\n```\n\n", name, strings.TrimSpace(msg)))
}

func reportInstallSkip(name, msg string) {
	appendStepSummary(fmt.Sprintf("### `%s` (skipped)\n\n```\n%s\n```\n\n", name, strings.TrimSpace(msg)))
}

// isToleratedProviderError reports whether err means the upstream provider has
// no artifact for this platform or version, rather than a broken install.
func isToleratedProviderError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, github.ErrNoArtifact) ||
		errors.Is(err, obsidian.ErrNoPlatformArtifact) ||
		errors.Is(err, lewtool.ErrNoVersionsFound) ||
		errors.Is(err, errs.ErrNotFound) ||
		errors.Is(err, github.ErrAPIRateLimit) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, ": 404 ") || strings.Contains(msg, ": 410 ")
}

func skipOrFailInstall(t *testing.T, name, stage string, err error) {
	t.Helper()
	if isToleratedProviderError(err) {
		reportInstallSkip(name, fmt.Sprintf("%s: %v", stage, err))
		t.Skipf("%s: %v", stage, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%s timed out after %s: %w", stage, registryInstallToolTimeout, err)
	}
	reportInstallFailure(name, fmt.Sprintf("%s: %v", stage, err))
	require.NoError(t, err)
}

func testInstallContext(t *testing.T) (ctx context.Context, wait func()) {
	t.Helper()
	base, cancel := context.WithTimeout(t.Context(), registryInstallToolTimeout)
	group, ctx := taskgroup.New(base, taskgroup.DefaultLimits())
	return ctx, func() {
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- group.Wait() }()
		select {
		case err := <-done:
			if err != nil && !t.Failed() && ctx.Err() == nil {
				assert.NoError(t, err, "taskgroup")
			}
		case <-t.Context().Done():
		case <-ctx.Done():
			// A tool that ignores cancellation must not hang the job. Give the
			// session a brief grace period, then return.
			timer := time.NewTimer(time.Second)
			defer timer.Stop()
			select {
			case err := <-done:
				if err != nil && !t.Failed() && ctx.Err() == nil {
					assert.NoError(t, err, "taskgroup")
				}
			case <-timer.C:
				t.Logf("taskgroup did not stop within grace period after %s", registryInstallToolTimeout)
			}
		}
	}
}

func TestRegistryInstallChecksDeclared(t *testing.T) {
	t.Parallel()
	for _, name := range registry.ListTools() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			installed, err := registry.NewTool(name)
			require.NoError(t, err)
			checker, ok := installed.(lewtool.Checker)
			if !ok {
				return
			}
			require.NotEmpty(t, checker.InstallChecks(), "%q implements Checker but InstallChecks() is empty", name)
		})
	}
}

func TestRegistryInstall(t *testing.T) {
	if os.Getenv("MODOT_TEST_TOOL_INSTALL") != "1" && os.Getenv("WORKSPACED_TEST_TOOL_INSTALL") != "1" {
		t.Skip("set MODOT_TEST_TOOL_INSTALL=1 (mise run test:registry-install) to run registry install checks")
	}

	target := os.Getenv("TARGET")
	if target == "" {
		target = runtime.GOOS + "/" + runtime.GOARCH
	}
	appendStepSummary(fmt.Sprintf("## Registry install (`%s`)\n\n", target))

	for _, name := range registry.ListTools() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			installed, err := registry.NewTool(name)
			if err != nil {
				reportInstallFailure(name, fmt.Sprintf("NewTool: %v", err))
				require.NoError(t, err)
			}
			checker, ok := installed.(lewtool.Checker)
			if !ok || len(checker.InstallChecks()) == 0 {
				t.Skip("no install checks")
			}

			ctx, wait := testInstallContext(t)
			defer wait()

			versions, err := installed.ListVersions(ctx)
			if err != nil {
				skipOrFailInstall(t, name, "ListVersions", err)
			}
			if len(versions) == 0 {
				reportInstallSkip(name, "ListVersions returned no versions")
				t.Skip("ListVersions returned no versions")
			}

			dest := t.TempDir()
			if err := installed.Install(ctx, versions[0], dest); err != nil {
				if errors.Is(err, github.ErrNoArtifact) || errors.Is(err, obsidian.ErrNoPlatformArtifact) {
					reportInstallSkip(name, fmt.Sprintf("Install(%q): %v", versions[0], err))
					t.Skipf("no artifact for %s/%s: %v", runtime.GOOS, runtime.GOARCH, err)
				}
				skipOrFailInstall(t, name, fmt.Sprintf("Install(%q)", versions[0]), err)
			}
			if fixer, ok := installed.(lewtool.Fixer); ok {
				if err := fixer.Fix(ctx, dest); err != nil {
					reportInstallFailure(name, fmt.Sprintf("Fix: %v", err))
					require.NoError(t, err)
				}
			}
			if err := lewtool.RunChecks(ctx, dest, installed); err != nil {
				reportInstallFailure(name, fmt.Sprintf("RunChecks: %v", err))
				require.NoError(t, err)
			}
		})
	}
}

func TestIsToleratedProviderError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil},
		{name: "no versions", err: lewtool.ErrNoVersionsFound, want: true},
		{name: "not found", err: fmt.Errorf("install: %w", errs.ErrNotFound), want: true},
		{name: "missing artifact 404", err: fmt.Errorf("GET https://example.invalid/file.tar.gz: 404 Not Found"), want: true},
		{name: "missing artifact 410", err: fmt.Errorf("GET https://example.invalid/file.tar.gz: 410 Gone"), want: true},
		{name: "timeout", err: context.DeadlineExceeded},
		{name: "other failure", err: errors.New("boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isToleratedProviderError(tc.err))
		})
	}
}
