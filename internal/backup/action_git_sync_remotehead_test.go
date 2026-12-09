package backup

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	execdriver "github.com/lewtec/modot/internal/driver/exec"
)

func execGit(t *testing.T, dir string, args ...string) error {
	t.Helper()
	argv := args
	if dir != "" {
		argv = append([]string{"-C", dir}, args...)
	}
	cmd := execdriver.MustRun(t.Context(), "git", argv...)
	var stderr bytes.Buffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(argv, " "), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func gitOutput(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	argv := args
	if dir != "" {
		argv = append([]string{"-C", dir}, args...)
	}
	cmd := execdriver.MustRun(t.Context(), "git", argv...)
	out, err := cmd.Output()
	require.NoError(t, err)
	return out
}

func TestParseGitRemoteLocation(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want gitRemoteLocation
		ok   bool
	}{
		{name: "scp-like", raw: "de3163@de3163.rsync.net:git-personal/personal-bots", want: gitRemoteLocation{host: "de3163@de3163.rsync.net", path: "git-personal/personal-bots"}, ok: true},
		{name: "scp-like without user", raw: "host:repos/x.git", want: gitRemoteLocation{host: "host", path: "repos/x.git"}, ok: true},
		{name: "ssh url", raw: "ssh://me@host:2222/srv/git/x.git", want: gitRemoteLocation{host: "me@host", port: "2222", path: "srv/git/x.git"}, ok: true},
		{name: "git+ssh url", raw: "git+ssh://host/srv/x.git", want: gitRemoteLocation{host: "host", path: "srv/x.git"}, ok: true},
		{name: "local abs", raw: "/srv/git/x.git", want: gitRemoteLocation{path: "/srv/git/x.git"}, ok: true},
		{name: "https rejected", raw: "https://github.com/lewtec/modot.git", ok: false},
		{name: "file rejected", raw: "file:///srv/git/x", ok: false},
		{name: "relative rejected", raw: "repos/x.git", ok: false},
		{name: "empty rejected", raw: "  ", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseGitRemoteLocation(tc.raw)
			require.Equal(t, tc.ok, ok)
			if tc.ok {
				require.Equal(t, tc.want, got)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	require.Equal(t, `'plain'`, shellQuote("plain"))
	require.Equal(t, `'it'\''s'`, shellQuote("it's"))
}

// newBareWithOrphanHead builds a bare repo whose HEAD points at master while
// the only branch is main, the state left behind by a master -> main rename.
func newBareWithOrphanHead(t *testing.T) (bare, work string) {
	t.Helper()
	root := t.TempDir()
	bare = filepath.Join(root, "bare.git")
	work = filepath.Join(root, "work")

	require.NoError(t, os.MkdirAll(bare, 0o755))
	require.NoError(t, execGit(t, bare, "init", "--quiet", "--bare", "--initial-branch=master"))

	require.NoError(t, os.MkdirAll(work, 0o755))
	require.NoError(t, execGit(t, work, "init", "--quiet", "--initial-branch=main"), "git init")
	require.NoError(t, execGit(t, work, "config", "user.email", "test@example.com"))
	require.NoError(t, execGit(t, work, "config", "user.name", "Test User"))
	require.NoError(t, os.WriteFile(filepath.Join(work, "a.txt"), []byte("hello\n"), 0o644))
	require.NoError(t, execGit(t, work, "add", "a.txt"))
	require.NoError(t, execGit(t, work, "commit", "--quiet", "-m", "init"))
	require.NoError(t, execGit(t, work, "remote", "add", BackupGitRemoteName, bare))
	require.NoError(t, execGit(t, work, "push", "--quiet", "-u", BackupGitRemoteName, "main"))
	return bare, work
}

func TestEnsureRemoteHeadRepairsOrphan(t *testing.T) {
	ctx := t.Context()
	bare, work := newBareWithOrphanHead(t)
	action := GitRepoSyncAction{Src: work, Dst: bare}

	target, symbolic, err := action.remoteHeadSymref(ctx, BackupGitRemoteName)
	require.NoError(t, err)
	// A HEAD symref to a missing branch is advertised as no HEAD at all.
	require.False(t, symbolic)
	require.Empty(t, target)
	require.False(t, action.remoteRefExists(ctx, BackupGitRemoteName, "refs/heads/master"))

	require.NoError(t, action.ensureRemoteHead(ctx, BackupGitRemoteName, "main"))

	target, symbolic, err = action.remoteHeadSymref(ctx, BackupGitRemoteName)
	require.NoError(t, err)
	require.True(t, symbolic)
	require.Equal(t, "refs/heads/main", target)

	// A clean clone now checks out the only branch instead of an empty tree.
	clone := filepath.Join(t.TempDir(), "clean")
	require.NoError(t, execGit(t, "", "clone", "--quiet", bare, clone))
	content, err := os.ReadFile(filepath.Join(clone, "a.txt"))
	require.NoError(t, err)
	require.Equal(t, "hello\n", string(content))
}

func TestEnsureRemoteHeadLeavesLiveBranch(t *testing.T) {
	ctx := t.Context()
	bare, work := newBareWithOrphanHead(t)
	action := GitRepoSyncAction{Src: work, Dst: bare}

	// Make master a live branch again; HEAD is then valid and must not move.
	require.NoError(t, execGit(t, work, "push", "--quiet", BackupGitRemoteName, "main:refs/heads/master"))
	require.NoError(t, action.ensureRemoteHead(ctx, BackupGitRemoteName, "main"))

	target, symbolic, err := action.remoteHeadSymref(ctx, BackupGitRemoteName)
	require.NoError(t, err)
	require.True(t, symbolic)
	require.Equal(t, "refs/heads/master", target, "live HEAD must not be hijacked")
}

func TestEnsureRemoteHeadRepairsDetachedHead(t *testing.T) {
	ctx := t.Context()
	bare, work := newBareWithOrphanHead(t)
	oid := gitOutput(t, work, "rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(bare, "HEAD"), bytes.TrimSpace(oid), 0o644))

	action := GitRepoSyncAction{Src: work, Dst: bare}
	_, symbolic, err := action.remoteHeadSymref(ctx, BackupGitRemoteName)
	require.NoError(t, err)
	require.False(t, symbolic, "detached HEAD must not report a symref")

	require.NoError(t, action.ensureRemoteHead(ctx, BackupGitRemoteName, "main"))
	target, symbolic, err := action.remoteHeadSymref(ctx, BackupGitRemoteName)
	require.NoError(t, err)
	require.True(t, symbolic)
	require.Equal(t, "refs/heads/main", target)
}

// newLegacyNonBareRemote builds the layout found on rsync.net: a repo created
// non-bare whose root only holds .git (no worktree), with HEAD on main.
func newLegacyNonBareRemote(t *testing.T, deny string, keepWorktree bool) (remote, work string) {
	t.Helper()
	root := t.TempDir()
	remote = filepath.Join(root, "legacy")
	work = filepath.Join(root, "work")

	require.NoError(t, execGit(t, "", "init", "--quiet", "--initial-branch=main", remote))
	require.NoError(t, execGit(t, remote, "config", "user.email", "test@example.com"))
	require.NoError(t, execGit(t, remote, "config", "user.name", "Test User"))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "a.txt"), []byte("hello\n"), 0o644))
	require.NoError(t, execGit(t, remote, "add", "a.txt"))
	require.NoError(t, execGit(t, remote, "commit", "--quiet", "-m", "init"))
	require.NoError(t, execGit(t, remote, "config", "receive.denyCurrentBranch", deny))
	if !keepWorktree {
		require.NoError(t, os.Remove(filepath.Join(remote, "a.txt")))
	}
	require.NoError(t, execGit(t, "", "clone", "--quiet", remote, work))
	return remote, work
}

func TestGitRepoSyncRunHealsLegacyNonBareRemote(t *testing.T) {
	ctx := t.Context()
	remote, _ := newLegacyNonBareRemote(t, "refuse", false)
	src := filepath.Join(t.TempDir(), "personal-beancount")
	require.NoError(t, execGit(t, "", "clone", "--quiet", remote, src))
	require.NoError(t, os.WriteFile(filepath.Join(src, "novo.txt"), []byte("new\n"), 0o644))

	t.Setenv("GIT_AUTHOR_NAME", "Test User")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test User")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	action := GitRepoSyncAction{Src: src, Dst: remote}
	require.NoError(t, action.Run(ctx, nil), "push must heal receive.denyCurrentBranch and retry")

	clone := filepath.Join(t.TempDir(), "clone")
	require.NoError(t, execGit(t, "", "clone", "--quiet", remote, clone))
	content, err := os.ReadFile(filepath.Join(clone, "novo.txt"))
	require.NoError(t, err)
	require.Equal(t, "new\n", string(content))

	deny := strings.TrimSpace(string(gitOutput(t, remote, "config", "--get", "receive.denyCurrentBranch")))
	require.Equal(t, "ignore", deny)
	entries, err := os.ReadDir(remote)
	require.NoError(t, err)
	require.Len(t, entries, 1, "healing must not migrate or create a worktree")
	require.Equal(t, ".git", entries[0].Name())
}

func TestGitRepoSyncRunRefusesLiveWorktreeRemote(t *testing.T) {
	ctx := t.Context()
	remote, _ := newLegacyNonBareRemote(t, "refuse", true)
	src := filepath.Join(t.TempDir(), "repo")
	require.NoError(t, execGit(t, "", "clone", "--quiet", remote, src))
	require.NoError(t, os.WriteFile(filepath.Join(src, "novo.txt"), []byte("new\n"), 0o644))

	t.Setenv("GIT_AUTHOR_NAME", "Test User")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test User")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	action := GitRepoSyncAction{Src: src, Dst: remote}
	err := action.Run(ctx, nil)
	require.Error(t, err, "a remote with a real worktree must not have its receive policy changed")
	require.Contains(t, err.Error(), "worktree")

	deny := strings.TrimSpace(string(gitOutput(t, remote, "config", "--get", "receive.denyCurrentBranch")))
	require.Equal(t, "refuse", deny)
}

// TestGitRepoSyncRunRepairsRemoteHead is the end-to-end case: a fresh Src is
// cloned from an orphan-HEAD remote, checked out, pushed, and the remote HEAD
// ends pointing at the synced branch.
func TestGitRepoSyncRunRepairsRemoteHead(t *testing.T) {
	ctx := t.Context()
	bare, work := newBareWithOrphanHead(t)
	src := filepath.Join(t.TempDir(), "personal-beancount")

	t.Setenv("GIT_AUTHOR_NAME", "Test User")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test User")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	action := GitRepoSyncAction{Src: src, Dst: bare}
	require.NoError(t, action.Run(ctx, nil))

	content, err := os.ReadFile(filepath.Join(src, "a.txt"))
	require.NoError(t, err, "fresh clone must check out the remote branch")
	require.Equal(t, "hello\n", string(content))

	remote := GitRepoSyncAction{Src: work, Dst: bare}
	target, symbolic, err := remote.remoteHeadSymref(ctx, BackupGitRemoteName)
	require.NoError(t, err)
	require.True(t, symbolic)
	require.Equal(t, "refs/heads/main", target)

	clone := filepath.Join(t.TempDir(), "after")
	require.NoError(t, execGit(t, "", "clone", "--quiet", bare, clone))
	content, err = os.ReadFile(filepath.Join(clone, "a.txt"))
	require.NoError(t, err, "clean clone after repair must checkout")
	require.Equal(t, "hello\n", string(content))
}
