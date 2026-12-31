package svu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	_ "github.com/lewtec/modot/internal/driver/prelude"

	"github.com/stretchr/testify/require"
)

func TestIsBreaking(t *testing.T) {
	for _, commit := range []Commit{
		{Title: "feat!: foo"},
		{Title: "chore(lala)!: foo"},
		{Title: "docs: lalala", Body: "BREAKING CHANGE: lalal"},
		{Title: "docs: lalala", Body: "BREAKING-CHANGE: lalal"},
	} {
		require.True(t, isBreaking(commit), commit.Title)
	}
	for _, commit := range []Commit{
		{Title: "feat: foo"},
		{Title: "chore(lol): foo"},
		{Title: "docs: lalala"},
		{Title: "docs: BREAKING change: lalal"},
	} {
		require.False(t, isBreaking(commit), commit.Title)
	}
}

func TestIsFeatureAndPatch(t *testing.T) {
	for _, title := range []string{"feat: foo", "feat(lalal): foobar"} {
		require.True(t, isFeature(Commit{Title: title}), title)
	}
	for _, title := range []string{"fix: foo", "chore: foo", "refactor: foo"} {
		require.False(t, isFeature(Commit{Title: title}), title)
	}
	for _, title := range []string{"fix: foo", "fix(lalal): lalala"} {
		require.True(t, isPatch(Commit{Title: title}), title)
	}
	for _, title := range []string{"chore: foobar", "docs: something", "invalid commit"} {
		require.False(t, isPatch(Commit{Title: title}), title)
	}
}

func TestFindNext(t *testing.T) {
	v0a := semver.MustParse("v0.4.5")
	v0b := semver.MustParse("v0.5.5")
	v1 := semver.MustParse("v1.2.3")
	v2 := semver.MustParse("v2.4.12")
	v3 := semver.MustParse("v3.4.5-beta34+ads")

	cases := map[string]semver.Version{
		"0.4.5": findNext(v0a, []Commit{{Title: "chore: should do nothing"}}, Options{}),
		"0.4.6": findNext(v0a, []Commit{{Title: "fix: inc patch"}}, Options{}),
		"0.5.0": findNext(v0a, []Commit{{Title: "feat: inc minor"}}, Options{}),
		"1.0.0": findNext(v0b, []Commit{{Title: "feat!: inc minor"}}, Options{}),
		"0.6.0": findNext(v0b, []Commit{{Title: "feat!: inc minor"}}, Options{KeepV0: true}),
		"1.2.3": findNext(v1, []Commit{{Title: "chore: should do nothing"}}, Options{}),
		"1.2.4": findNext(v1, []Commit{{Title: "chore: always"}}, Options{Always: true}),
		"1.3.0": findNext(v1, []Commit{{Title: "feat: inc minor"}}, Options{}),
		"2.0.0": findNext(v1, []Commit{{Title: "chore!: hashbang incs major"}}, Options{}),
		"3.0.0": findNext(v2, []Commit{{Title: "feat: something", Body: "BREAKING CHANGE: increases major"}}, Options{}),
		"3.5.0": findNext(v3, []Commit{{Title: "feat: inc minor"}}, Options{}),
	}
	for expected, got := range cases {
		require.Equal(t, expected, got.String())
	}
}

func TestParseAction(t *testing.T) {
	for input, want := range map[string]Action{
		"next": ActionNext, "n": ActionNext, "major": ActionMajor,
		"minor": ActionMinor, "m": ActionMinor, "patch": ActionPatch,
		"p": ActionPatch, "current": ActionCurrent, "c": ActionCurrent,
		"prerelease": ActionPreRelease, "pr": ActionPreRelease,
	} {
		got, err := ParseAction(input)
		require.NoError(t, err, input)
		require.Equal(t, want, got, input)
	}
	_, err := ParseAction("bogus")
	require.Error(t, err)
}

type repoHarness struct {
	t    *testing.T
	dir  string
	home string
}

func newRepoHarness(t *testing.T) *repoHarness {
	t.Helper()
	h := &repoHarness{t: t, dir: t.TempDir(), home: t.TempDir()}
	h.git("init", "--quiet")
	h.git("config", "user.email", "test@example.com")
	h.git("config", "user.name", "Test")
	return h
}

func (h *repoHarness) git(args ...string) string {
	h.t.Helper()
	cmd := exec.CommandContext(h.t.Context(), "git", args...)
	cmd.Dir = h.dir
	cmd.Env = append(os.Environ(),
		"HOME="+h.home,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(h.t, err, "git %v: %s", args, string(out))
	return string(out)
}

func (h *repoHarness) commit(message string) {
	h.t.Helper()
	h.git("commit", "--allow-empty", "-m", message)
}

func (h *repoHarness) tag(name string) {
	h.t.Helper()
	h.git("tag", name)
}

func svuBinary(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("svu")
	if err != nil {
		t.Skip("svu binary not found in PATH")
	}
	return path
}

func actionName(action Action) string {
	switch action {
	case ActionNext:
		return "next"
	case ActionMajor:
		return "major"
	case ActionMinor:
		return "minor"
	case ActionPatch:
		return "patch"
	case ActionCurrent:
		return "current"
	case ActionPreRelease:
		return "prerelease"
	default:
		panic("unknown action")
	}
}

func svuArgs(action Action, opts Options) []string {
	args := []string{actionName(action), "--tag.prefix", opts.Prefix}
	if opts.Pattern != "" {
		args = append(args, "--tag.pattern", opts.Pattern)
	}
	if opts.TagMode == TagModeCurrent {
		args = append(args, "--tag.mode", TagModeCurrent)
	}
	if opts.PrefixOutput != opts.Prefix {
		args = append(args, "--tag.output", opts.PrefixOutput)
	}
	if opts.PreRelease != "" {
		args = append(args, "--prerelease", opts.PreRelease)
	}
	if opts.Metadata != "" {
		args = append(args, "--metadata", opts.Metadata)
	}
	if action == ActionNext || action == ActionPreRelease {
		for _, dir := range opts.Directories {
			args = append(args, "--log.directory", dir)
		}
	}
	if action == ActionNext {
		if opts.Always {
			args = append(args, "--always")
		}
		if opts.KeepV0 {
			args = append(args, "--v0")
		}
	}
	return args
}

func TestCrossCheckAgainstSVU(t *testing.T) {
	svuPath := svuBinary(t)

	type scenario struct {
		name    string
		setup   func(h *repoHarness)
		action  Action
		options []Option
	}

	cases := []scenario{
		{
			name:   "no tag fix",
			setup:  func(h *repoHarness) { h.commit("chore: init"); h.commit("fix: bug") },
			action: ActionNext,
		},
		{
			name:   "no tag feat",
			setup:  func(h *repoHarness) { h.commit("chore: init"); h.commit("feat: thing") },
			action: ActionNext,
		},
		{
			name: "prefixed tag feat",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
				h.commit("feat: thing")
			},
			action: ActionNext,
		},
		{
			name: "unprefixed tag feat",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("1.2.3")
				h.commit("feat: thing")
			},
			action: ActionNext,
		},
		{
			name: "keep v0 on breaking",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("0.4.5")
				h.commit("feat!: breaking")
			},
			action: ActionNext,
		},
		{
			name: "v0 disabled breaking",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("0.4.5")
				h.commit("feat!: breaking")
			},
			action:  ActionNext,
			options: []Option{WithKeepV0(false)},
		},
		{
			name: "breaking body",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v2.4.12")
				h.git("commit", "--allow-empty", "-m", "feat: something", "-m", "BREAKING CHANGE: nope")
			},
			action: ActionNext,
		},
		{
			name: "chore bumps patch by default always",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
				h.commit("chore: docs")
			},
			action: ActionNext,
		},
		{
			name: "chore stays when always disabled",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
				h.commit("chore: docs")
			},
			action:  ActionNext,
			options: []Option{WithAlways(false)},
		},
		{
			name: "prerelease tag patch",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3-alpha.1+1")
			},
			action: ActionPatch,
		},
		{
			name: "prerelease tag minor",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3-alpha.1+1")
			},
			action: ActionMinor,
		},
		{
			name: "prerelease tag major",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3-alpha.1+1")
			},
			action: ActionMajor,
		},
		{
			name: "current",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
				h.commit("feat: x")
			},
			action: ActionCurrent,
		},
		{
			name: "metadata",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
			},
			action:  ActionPatch,
			options: []Option{WithMetadata("124")},
		},
		{
			name: "prefix v override",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
				h.commit("fix: x")
			},
			action:  ActionNext,
			options: []Option{WithPrefix("v")},
		},
		{
			name: "pattern",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.tag("v1.2.3")
				h.tag("v9.0.0")
				h.commit("fix: x")
			},
			action:  ActionNext,
			options: []Option{WithPattern("v1*")},
		},
		{
			name: "directories",
			setup: func(h *repoHarness) {
				require.NoError(t, os.MkdirAll(filepath.Join(h.dir, "a"), 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(h.dir, "b"), 0o755))
				h.git("commit", "--allow-empty", "-m", "chore: init")
				h.tag("v1.2.3")
				h.git("commit", "--allow-empty", "-m", "feat: ignored")
				require.NoError(t, os.WriteFile(filepath.Join(h.dir, "a", "file"), []byte("x"), 0o644))
				h.git("add", "a/file")
				h.commit("fix: in dir")
			},
			action:  ActionNext,
			options: []Option{WithDirectories("a")},
		},
		{
			name: "tag mode current vs all",
			setup: func(h *repoHarness) {
				h.commit("chore: init")
				h.git("checkout", "-b", "other")
				h.commit("chore: other")
				h.tag("v2.0.0")
				h.git("checkout", "-")
				h.tag("v1.0.0")
				h.commit("fix: main")
			},
			action:  ActionNext,
			options: []Option{ForCurrentBranch()},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newRepoHarness(t)
			tc.setup(h)

			effective := normalizeOptions(defaultOptions(tc.options...))
			effective.Action = tc.action
			args := svuArgs(tc.action, effective)

			svuCmd := exec.CommandContext(t.Context(), svuPath, args...)
			svuCmd.Dir = h.dir
			svuCmd.Env = append(os.Environ(),
				"HOME="+h.home,
				"XDG_CONFIG_HOME="+filepath.Join(h.home, ".config"),
			)
			wantBytes, err := svuCmd.Output()
			require.NoError(t, err, "svu %v", args)
			want := strings.TrimSuffix(string(wantBytes), "\n")

			got, err := Bump(t.Context(), h.dir, tc.action, tc.options...)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
}
