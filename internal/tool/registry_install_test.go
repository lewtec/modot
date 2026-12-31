package tool_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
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

const (
	registryInstallToolTimeout = 25 * time.Minute
	registryInstallConcurrency = 4
	registryInstallGrace       = 5 * time.Second
)

// registryInstallSlowTools lists tools with large downloads or slow extraction.
// Start them first so the bounded workers do not leave them until the end of
// the run, where they can exceed the outer test timeout.
var registryInstallSlowTools = []string{
	"flutter",
	"blender",
	"helium-browser",
}

// orderRegistryInstallTools puts known slow tools first (in the order listed in
// registryInstallSlowTools) and preserves the incoming order for the rest.
func orderRegistryInstallTools(names []string) []string {
	present := make(map[string]bool, len(names))
	for _, name := range names {
		present[name] = true
	}

	ordered := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range registryInstallSlowTools {
		if !present[name] || seen[name] {
			continue
		}
		ordered = append(ordered, name)
		seen[name] = true
	}
	for _, name := range names {
		if seen[name] {
			continue
		}
		ordered = append(ordered, name)
		seen[name] = true
	}
	return ordered
}

var stepSummaryMu sync.Mutex

// knownProviderFailures lists upstream packaging failures that are not bugs in
// the installer or the catalog entry. Keep this allowlist narrow: any other
// Install or RunChecks failure must fail the test.
var knownProviderFailures = map[string]string{
	"opencode": "upstream GitHub release archive does not contain the expected binary on this platform",
}

// knownSlowCISkips lists tools whose install cannot finish within the hosted
// runner budget. Keep this allowlist narrow: skip only tools that are too
// large or slow for CI, and never hide real install failures.
var knownSlowCISkips = map[string]string{
	"llvm": "upstream LLVM prebuilt archive too large/slow for hosted CI runner budget",
}

func appendStepSummary(s string) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	stepSummaryMu.Lock()
	defer stepSummaryMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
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

// knownProviderFailure reports whether err is the documented upstream
// packaging failure for a curated tool. It must never match generic
// ErrNotFound: missing binaries are only skipped when the tool is explicitly
// listed above.
func knownProviderFailure(name string, err error) (string, bool) {
	if err == nil {
		return "", false
	}
	reason, ok := knownProviderFailures[name]
	if !ok || !errors.Is(err, lewtool.ErrBinaryNotFound) {
		return "", false
	}
	return reason, true
}

// knownSlowCISkip reports whether a tool is excluded from hosted CI install
// checks because its install exceeds the runner budget.
func knownSlowCISkip(name string) (string, bool) {
	reason, ok := knownSlowCISkips[name]
	return reason, ok
}

type installStatus string

const (
	installPassed  installStatus = "passed"
	installSkipped installStatus = "skipped"
	installFailed  installStatus = "failed"
)

type installOutcome struct {
	status installStatus
	stage  string
	detail string
	err    error
}

type installRecord struct {
	name     string
	status   installStatus
	stage    string
	detail   string
	duration time.Duration
}

type installRecorder struct {
	mu      sync.Mutex
	records map[string]installRecord
}

func newInstallRecorder() *installRecorder {
	return &installRecorder{records: map[string]installRecord{}}
}

func (r *installRecorder) add(record installRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[record.name] = record
}

func (r *installRecorder) snapshot() []installRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	records := make([]installRecord, 0, len(r.records))
	for _, record := range r.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		return records[i].name < records[j].name
	})
	return records
}

func markdownCell(value string) string {
	value = strings.ReplaceAll(value, "|", `\|`)
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	return value
}

func formatInstallSummary(target string, records []installRecord) string {
	var passed, skipped, failed int
	for _, record := range records {
		switch record.status {
		case installPassed:
			passed++
		case installSkipped:
			skipped++
		case installFailed:
			failed++
		}
	}

	var summary strings.Builder
	fmt.Fprintf(&summary, "## Registry install summary (`%s`)\n\n", target)
	fmt.Fprintf(&summary, "%d passed, %d skipped, %d failed.\n\n", passed, skipped, failed)
	if len(records) == 0 {
		return summary.String()
	}
	summary.WriteString("| Tool | Status | Stage | Duration | Detail |\n")
	summary.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, record := range records {
		fmt.Fprintf(
			&summary,
			"| `%s` | %s | %s | %s | %s |\n",
			markdownCell(record.name),
			markdownCell(string(record.status)),
			markdownCell(record.stage),
			markdownCell(record.duration.Round(time.Millisecond).String()),
			markdownCell(record.detail),
		)
	}
	return summary.String()
}

func classifyStageError(stage string, err error) installOutcome {
	if isToleratedProviderError(err) {
		return installOutcome{
			status: installSkipped,
			stage:  stage,
			detail: fmt.Sprintf("%s: %v", stage, err),
			err:    err,
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%s timed out after %s: %w", stage, registryInstallToolTimeout, err)
	}
	return installOutcome{
		status: installFailed,
		stage:  stage,
		detail: fmt.Sprintf("%s: %v", stage, err),
		err:    err,
	}
}

func runToolInstall(ctx context.Context, name string, installed lewtool.Tool, dest string) installOutcome {
	checker, ok := installed.(lewtool.Checker)
	if !ok || len(checker.InstallChecks()) == 0 {
		return installOutcome{status: installSkipped, stage: "checks", detail: "no install checks"}
	}

	versions, err := installed.ListVersions(ctx)
	if err != nil {
		return classifyStageError("ListVersions", err)
	}
	if len(versions) == 0 {
		return installOutcome{status: installSkipped, stage: "ListVersions", detail: "ListVersions returned no versions"}
	}

	if err := installed.Install(ctx, versions[0], dest); err != nil {
		return classifyStageError(fmt.Sprintf("Install(%q)", versions[0]), err)
	}
	if fixer, ok := installed.(lewtool.Fixer); ok {
		if err := fixer.Fix(ctx, dest); err != nil {
			return installOutcome{status: installFailed, stage: "Fix", detail: fmt.Sprintf("Fix: %v", err), err: err}
		}
	}
	if err := lewtool.RunChecks(ctx, dest, installed); err != nil {
		if reason, ok := knownProviderFailure(name, err); ok {
			return installOutcome{
				status: installSkipped,
				stage:  "RunChecks",
				detail: fmt.Sprintf("RunChecks: known provider failure (%s): %v", reason, err),
				err:    err,
			}
		}
		return installOutcome{status: installFailed, stage: "RunChecks", detail: fmt.Sprintf("RunChecks: %v", err), err: err}
	}
	return installOutcome{status: installPassed}
}

func waitTaskgroup(session *taskgroup.Session, grace time.Duration) (error, bool) {
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case err := <-done:
		return err, true
	case <-timer.C:
		return nil, false
	}
}

func runInstallWithTimeout(parent context.Context, timeout, grace time.Duration, fn func(context.Context) installOutcome) installOutcome {
	toolCtx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	session, sessionCtx := taskgroup.New(toolCtx, taskgroup.DefaultLimits())

	result := make(chan installOutcome, 1)
	go func() { result <- fn(sessionCtx) }()

	var outcome installOutcome
	select {
	case outcome = <-result:
	case <-toolCtx.Done():
		timer := time.NewTimer(grace)
		select {
		case outcome = <-result:
		case <-timer.C:
			outcome = installOutcome{
				status: installFailed,
				stage:  "timeout",
				detail: fmt.Sprintf("install did not finish within %s: %v", timeout, context.Cause(toolCtx)),
				err:    context.Cause(toolCtx),
			}
		}
		timer.Stop()
	}

	// Stop workers after fn has returned (or after it timed out) and give a
	// stubborn tool a short grace period instead of hanging the job.
	cancel()
	waitErr, stopped := waitTaskgroup(session, grace)
	if !stopped && outcome.status == installFailed && outcome.stage == "timeout" {
		outcome.detail += fmt.Sprintf("; taskgroup did not stop within %s", grace)
	}
	if waitErr != nil && outcome.status == installPassed {
		outcome = installOutcome{
			status: installFailed,
			stage:  "taskgroup",
			detail: fmt.Sprintf("taskgroup: %v", waitErr),
			err:    waitErr,
		}
	}
	return outcome
}

func recordOutcome(t *testing.T, recorder *installRecorder, name string, outcome installOutcome, started time.Time) {
	t.Helper()
	recorder.add(installRecord{
		name:     name,
		status:   outcome.status,
		stage:    outcome.stage,
		detail:   outcome.detail,
		duration: time.Since(started),
	})
	switch outcome.status {
	case installPassed:
		t.Logf("passed in %s", time.Since(started).Round(time.Millisecond))
	case installSkipped:
		reportInstallSkip(name, outcome.detail)
		t.Skipf("%s", outcome.detail)
	case installFailed:
		reportInstallFailure(name, outcome.detail)
		err := outcome.err
		if err == nil {
			err = errors.New(outcome.detail)
		}
		require.NoError(t, err)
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

	recorder := newInstallRecorder()
	t.Cleanup(func() {
		appendStepSummary(formatInstallSummary(target, recorder.snapshot()))
	})

	// Cap concurrent installs: each tool has its own taskgroup session and
	// large archives are decompressed in memory, so running the whole catalog
	// at once starves bandwidth and can exhaust runner memory.
	semaphore := make(chan struct{}, registryInstallConcurrency)

	names := orderRegistryInstallTools(registry.ListTools())
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if reason, ok := knownSlowCISkip(name); ok {
				recordOutcome(t, recorder, name, installOutcome{
					status: installSkipped,
					stage:  "ci-budget",
					detail: reason,
				}, time.Now())
				return
			}

			select {
			case semaphore <- struct{}{}:
				defer func() { <-semaphore }()
			case <-t.Context().Done():
				t.Fatalf("waiting for install slot: %v", t.Context().Err())
			}

			installed, err := registry.NewTool(name)
			if err != nil {
				outcome := installOutcome{
					status: installFailed,
					stage:  "NewTool",
					detail: fmt.Sprintf("NewTool: %v", err),
					err:    err,
				}
				recordOutcome(t, recorder, name, outcome, time.Now())
				return
			}
			checker, ok := installed.(lewtool.Checker)
			if !ok || len(checker.InstallChecks()) == 0 {
				outcome := installOutcome{status: installSkipped, stage: "checks", detail: "no install checks"}
				recordOutcome(t, recorder, name, outcome, time.Now())
				return
			}

			started := time.Now()
			dest := t.TempDir()
			outcome := runInstallWithTimeout(t.Context(), registryInstallToolTimeout, registryInstallGrace, func(ctx context.Context) installOutcome {
				return runToolInstall(ctx, name, installed, dest)
			})
			recordOutcome(t, recorder, name, outcome, started)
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

func TestKnownSlowCISkip(t *testing.T) {
	t.Parallel()
	require.Len(t, knownSlowCISkips, 1, "keep the CI skip list narrow")
	reason, ok := knownSlowCISkip("llvm")
	require.True(t, ok)
	assert.Equal(t, "upstream LLVM prebuilt archive too large/slow for hosted CI runner budget", reason)
	for _, tool := range []string{"flutter", "blender", "helium-browser", "opencode", "ruff"} {
		_, ok := knownSlowCISkip(tool)
		assert.False(t, ok, "%q must not be skipped for CI budget", tool)
	}
}

func TestKnownProviderFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		tool string
		err  error
		want bool
	}{
		{
			name: "opencode missing binary",
			tool: "opencode",
			err:  fmt.Errorf("%w: binary:opencode: %w", lewtool.ErrCheckFailed, lewtool.ErrBinaryNotFound),
			want: true,
		},
		{name: "opencode other failure", tool: "opencode", err: errors.New("extract failed")},
		{name: "other tool missing binary", tool: "ruff", err: lewtool.ErrBinaryNotFound},
		{name: "nil", tool: "opencode", err: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, got := knownProviderFailure(tc.tool, tc.err)
			assert.Equal(t, tc.want, got)
		})
	}
}

type fakeInstallCheck struct {
	err error
}

func (check fakeInstallCheck) Name() string { return "fake" }

func (check fakeInstallCheck) Check(context.Context, string) error { return check.err }

type fakeInstallTool struct {
	versions   []string
	listErr    error
	installErr error
	checkErr   error
}

func (tool fakeInstallTool) ListVersions(context.Context) ([]string, error) {
	if tool.listErr != nil {
		return nil, tool.listErr
	}
	return tool.versions, nil
}

func (tool fakeInstallTool) Install(context.Context, string, string) error { return tool.installErr }

func (tool fakeInstallTool) InstallChecks() []lewtool.Check {
	return []lewtool.Check{fakeInstallCheck{err: tool.checkErr}}
}

func TestRunToolInstallOutcomes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		toolName   string
		tool       fakeInstallTool
		wantStatus installStatus
		wantDetail string
	}{
		{
			name:       "success",
			toolName:   "sample",
			tool:       fakeInstallTool{versions: []string{"1.0.0"}},
			wantStatus: installPassed,
		},
		{
			name:       "no versions",
			toolName:   "sample",
			tool:       fakeInstallTool{versions: []string{}},
			wantStatus: installSkipped,
			wantDetail: "no versions",
		},
		{
			name:       "provider not found",
			toolName:   "sample",
			tool:       fakeInstallTool{listErr: fmt.Errorf("GET https://example.invalid: 404 Not Found")},
			wantStatus: installSkipped,
			wantDetail: "404 Not Found",
		},
		{
			name:       "known opencode provider failure",
			toolName:   "opencode",
			tool:       fakeInstallTool{versions: []string{"2.5.1"}, checkErr: lewtool.ErrBinaryNotFound},
			wantStatus: installSkipped,
			wantDetail: "known provider failure",
		},
		{
			name:       "real missing binary failure",
			toolName:   "ruff",
			tool:       fakeInstallTool{versions: []string{"1.0.0"}, checkErr: lewtool.ErrBinaryNotFound},
			wantStatus: installFailed,
			wantDetail: "RunChecks",
		},
		{
			name:       "install timeout fails",
			toolName:   "sample",
			tool:       fakeInstallTool{listErr: context.DeadlineExceeded},
			wantStatus: installFailed,
			wantDetail: "timed out",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			outcome := runToolInstall(t.Context(), tc.toolName, tc.tool, t.TempDir())
			assert.Equal(t, tc.wantStatus, outcome.status)
			if tc.wantDetail != "" {
				assert.Contains(t, outcome.detail, tc.wantDetail)
			}
		})
	}
}

func TestRunInstallWithTimeoutDoesNotHang(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	started := time.Now()
	outcome := runInstallWithTimeout(t.Context(), 30*time.Millisecond, 20*time.Millisecond, func(context.Context) installOutcome {
		<-release
		return installOutcome{status: installPassed}
	})
	require.Equal(t, installFailed, outcome.status)
	require.Equal(t, "timeout", outcome.stage)
	require.Contains(t, outcome.detail, "did not finish")
	assert.Less(t, time.Since(started), time.Second)
}

func TestFormatInstallSummary(t *testing.T) {
	t.Parallel()
	records := []installRecord{
		{name: "bend", status: installSkipped, stage: "ListVersions", detail: "GET https://example.invalid: 404 Not Found", duration: time.Second},
		{name: "llvm", status: installSkipped, stage: "ci-budget", detail: "upstream LLVM prebuilt archive too large/slow for hosted CI runner budget", duration: time.Millisecond},
		{name: "opencode", status: installSkipped, stage: "RunChecks", detail: "known provider failure: binary not found", duration: 2 * time.Second},
		{name: "ruff", status: installPassed, duration: 3 * time.Second},
	}
	summary := formatInstallSummary("linux/amd64", records)
	assert.Contains(t, summary, "1 passed, 3 skipped, 0 failed")
	assert.Contains(t, summary, "| `llvm` | skipped | ci-budget |")
	assert.Contains(t, summary, "upstream LLVM prebuilt archive too large/slow for hosted CI runner budget")
	assert.Contains(t, summary, "| `opencode` | skipped | RunChecks |")
	assert.Contains(t, summary, "known provider failure")
	assert.Contains(t, summary, "| `ruff` | passed |")
}

func TestOrderRegistryInstallTools(t *testing.T) {
	t.Parallel()
	input := []string{"actionlint", "blender", "flutter", "helium-browser", "llvm", "ruff", "uv"}
	want := []string{"flutter", "blender", "helium-browser", "actionlint", "llvm", "ruff", "uv"}
	assert.Equal(t, want, orderRegistryInstallTools(input))
	assert.Equal(t, []string{"actionlint", "blender", "flutter", "helium-browser", "llvm", "ruff", "uv"}, input, "input must not be mutated")
	assert.Equal(t, []string{"actionlint", "uv"}, orderRegistryInstallTools([]string{"actionlint", "uv"}))
}
