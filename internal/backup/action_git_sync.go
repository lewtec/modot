package backup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lewtec/lewkit/x/taskgroup"
	execdriver "github.com/lewtec/modot/internal/driver/exec"
	"github.com/lewtec/modot/internal/driver/notification"
)

var (
	// ErrGitRepoSyncNeedsSrcAndDst is returned when a git_repo_sync action is missing src or dst.
	ErrGitRepoSyncNeedsSrcAndDst = errors.New("git_repo_sync requires src and dst")
)

func init() {
	registerAction[GitRepoSyncAction]("git_repo_sync")
}

// GitRepoSyncAction backs up a local git working tree by committing changes and pushing to Dst.
// Src is the local path; Dst is the remote URL (also used as the modot remote).
type GitRepoSyncAction struct {
	backupActionBase
	Src string `json:"src"`
	Dst string `json:"dst"`
}

func (a GitRepoSyncAction) Run(ctx context.Context, _ *notification.Notification) error {
	if strings.TrimSpace(a.Src) == "" || strings.TrimSpace(a.Dst) == "" {
		return ErrGitRepoSyncNeedsSrcAndDst
	}

	// Initial sync: always clone. Replace empty init shells; never init+fetch in place.
	if !a.hasGitDir() {
		if err := a.prepareEmptyPathForClone(); err != nil {
			return err
		}
		if err := a.clone(ctx); err != nil {
			return err
		}
	} else if hasHEAD, err := a.hasHEAD(ctx); err != nil {
		return err
	} else if !hasHEAD {
		if !a.dirOnlyDotGit() {
			return fmt.Errorf("repo path has .git but no commits and is not empty enough to re-clone: %s", a.Src)
		}
		if err := os.RemoveAll(a.Src); err != nil {
			return fmt.Errorf("remove empty init at %s before clone: %w", a.Src, err)
		}
		if err := a.clone(ctx); err != nil {
			return err
		}
	}

	// Broken remote HEAD (e.g. master advertised, only main exists) leaves clone without checkout.
	if hasHEAD, err := a.hasHEAD(ctx); err != nil {
		return err
	} else if !hasHEAD {
		if err := a.checkoutRemoteDefaultBranch(ctx); err != nil {
			return fmt.Errorf("repo at %s has no HEAD and fallback checkout failed: %w", a.Src, err)
		}
	}

	if err := a.commitIfDirty(ctx); err != nil {
		return err
	}
	if err := a.ensureRemoteURL(ctx, BackupGitRemoteName, a.Dst); err != nil {
		return fmt.Errorf("ensure remote %s for %s: %w", BackupGitRemoteName, a.Src, err)
	}

	branch, err := a.currentBranch(ctx)
	if err != nil {
		return err
	}
	if a.remoteHasBranch(ctx, BackupGitRemoteName, branch) {
		if err := a.pullRebase(ctx, BackupGitRemoteName, branch); err != nil {
			return err
		}
	}
	if err := a.push(ctx, BackupGitRemoteName, branch); err != nil {
		// Legacy remotes were created as non-bare repos that only kept .git, so
		// core.bare=false and a push to the checked-out branch is refused. While
		// HEAD pointed at a missing branch the push passed by accident; once HEAD
		// is fixed the refusal surfaces. Allow it only for that worktree-less
		// layout, then retry once; never touch a remote that has a real worktree.
		if !isCheckedOutBranchRefusal(err) {
			return err
		}
		if healErr := a.allowPushToLegacyRemote(ctx, BackupGitRemoteName); healErr != nil {
			return fmt.Errorf("%w (legacy non-bare remote: %w)", err, healErr)
		}
		if retryErr := a.push(ctx, BackupGitRemoteName, branch); retryErr != nil {
			return retryErr
		}
	}
	// The branch just pushed is the one clients must follow. A bare remote can keep
	// a HEAD symref to a branch deleted by a rename (master -> main), which leaves
	// fresh clones without a checkout and pulls without a target. Repair it here so
	// every synced machine fixes the remote, not just the one that ran the rename.
	if err := a.ensureRemoteHead(ctx, BackupGitRemoteName, branch); err != nil {
		slog.Warn("git repo sync pushed but could not guarantee the remote HEAD branch",
			"src", a.Src, "dst", a.Dst, "branch", branch, "error", err)
	}
	a.refreshRemoteHeadRef(ctx, BackupGitRemoteName)
	return nil
}

func (a GitRepoSyncAction) cmd(ctx context.Context, args ...string) *exec.Cmd {
	argv := append([]string{"-C", a.Src}, args...)
	return execdriver.MustRun(ctx, "git", argv...)
}

func (a GitRepoSyncAction) run(ctx context.Context, args ...string) error {
	cmd := a.cmd(ctx, args...)
	cmd.Stdout = cmd.Stderr
	return cmd.Run()
}

func (a GitRepoSyncAction) output(ctx context.Context, args ...string) ([]byte, error) {
	cmd := a.cmd(ctx, args...)
	return cmd.Output()
}

func (a GitRepoSyncAction) hasGitDir() bool {
	_, err := os.Stat(filepath.Join(a.Src, ".git"))
	return err == nil
}

func (a GitRepoSyncAction) hasHEAD(ctx context.Context) (bool, error) {
	cmd := a.cmd(ctx, "rev-parse", "--verify", "HEAD")
	live := cmd.Stderr
	if live == nil {
		live = taskgroup.LineWriterFrom(ctx)
	}
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = io.MultiWriter(live, &stderr)
	err := cmd.Run()
	if c, ok := live.(io.Closer); ok {
		if closer := c; closer != nil {
			if err := closer.Close(); err != nil {
				slog.Error("unexpected error", "op", "close", "error", err)
			}
		}
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && strings.Contains(stderr.String(), "Needed a single revision") {
			return false, nil
		}
		return false, fmt.Errorf("verify HEAD for %s: %w: %s", a.Src, err, strings.TrimSpace(stderr.String()))
	}
	return true, nil
}

// dirOnlyDotGit is true when Src has no local work beyond git metadata (safe to wipe for re-clone).
func (a GitRepoSyncAction) dirOnlyDotGit() bool {
	entries, err := os.ReadDir(a.Src)
	if err != nil {
		return false
	}
	if len(entries) == 0 {
		return true
	}
	return len(entries) == 1 && entries[0].Name() == ".git"
}

func (a GitRepoSyncAction) prepareEmptyPathForClone() error {
	if err := os.MkdirAll(filepath.Dir(a.Src), 0755); err != nil {
		return fmt.Errorf("create parent dir for %s: %w", a.Src, err)
	}
	info, err := os.Stat(a.Src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect repo path %s: %w", a.Src, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("repo path exists and is not a directory: %s", a.Src)
	}
	entries, err := os.ReadDir(a.Src)
	if err != nil {
		return fmt.Errorf("inspect repo path %s: %w", a.Src, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("repo path exists but is not a git repo and is not empty: %s", a.Src)
	}
	// Empty dir: remove so `git clone remote path` can create it.
	if err := os.Remove(a.Src); err != nil {
		return fmt.Errorf("remove empty dir %s before clone: %w", a.Src, err)
	}
	return nil
}

func (a GitRepoSyncAction) clone(ctx context.Context) error {
	cmd := execdriver.MustRun(ctx, "git", "clone", a.Dst, a.Src)
	cmd.Stdout = cmd.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git clone failed for %s from %s: %w", a.Src, a.Dst, err)
	}
	return nil
}

func (a GitRepoSyncAction) currentBranch(ctx context.Context) (string, error) {
	out, err := a.output(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("detect current branch for %s: %w", a.Src, err)
	}
	branch := strings.TrimSpace(string(out))
	if branch == "" {
		return "", fmt.Errorf("empty current branch for %s", a.Src)
	}
	return branch, nil
}

func (a GitRepoSyncAction) commitIfDirty(ctx context.Context) error {
	if err := a.run(ctx, "add", "-A"); err != nil {
		return fmt.Errorf("git add failed for %s: %w", a.Src, err)
	}
	// Unborn HEAD: only commit when the index has staged paths.
	hasHEAD, err := a.hasHEAD(ctx)
	if err != nil {
		return err
	}
	if !hasHEAD {
		if a.run(ctx, "diff", "--cached", "--quiet") == nil {
			return nil
		}
	} else if a.run(ctx, "diff-index", "HEAD", "--exit-code") == nil {
		return nil
	}
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	commitMsg := fmt.Sprintf("backup checkpoint %s", hostname)
	if err := a.run(ctx, "commit", "-sm", commitMsg); err != nil {
		return fmt.Errorf("git commit failed for %s: %w", a.Src, err)
	}
	return nil
}

func (a GitRepoSyncAction) ensureRemoteURL(ctx context.Context, remoteName, remoteURL string) error {
	currentURLBytes, err := a.output(ctx, "remote", "get-url", remoteName)
	if err != nil {
		return a.run(ctx, "remote", "add", remoteName, remoteURL)
	}
	if strings.TrimSpace(string(currentURLBytes)) == remoteURL {
		return nil
	}
	return a.run(ctx, "remote", "set-url", remoteName, remoteURL)
}

func (a GitRepoSyncAction) remoteHasBranch(ctx context.Context, remoteName, branch string) bool {
	return a.run(ctx, "ls-remote", "--exit-code", "--heads", remoteName, branch) == nil
}

func (a GitRepoSyncAction) pullRebase(ctx context.Context, remoteName, branch string) error {
	if err := a.run(ctx, "pull", "--rebase", remoteName, branch); err != nil {
		if abortErr := a.run(ctx, "rebase", "--abort"); abortErr != nil {
			if err := abortErr; err != nil {
				slog.Error("unexpected error", "op", "git rebase --abort", "path", a.Src, "error", err)
			}
		}
		return fmt.Errorf("git pull --rebase failed for %s: %w", a.Src, err)
	}
	return nil
}

func (a GitRepoSyncAction) push(ctx context.Context, remoteName, branch string) error {
	stderr, err := a.runCapture(ctx, "push", "-u", remoteName, branch)
	if err != nil {
		return fmt.Errorf("git push failed for %s: %w: %s", a.Src, err, strings.TrimSpace(stderr))
	}
	return nil
}

// runCapture is run with stderr kept both on the live session row and in a
// buffer, so callers can classify a server-side refusal.
func (a GitRepoSyncAction) runCapture(ctx context.Context, args ...string) (string, error) {
	cmd := a.cmd(ctx, args...)
	live := cmd.Stderr
	if live == nil {
		live = taskgroup.LineWriterFrom(ctx)
	}
	var stderr bytes.Buffer
	cmd.Stdout = io.MultiWriter(live, &stderr)
	cmd.Stderr = cmd.Stdout
	err := cmd.Run()
	if c, ok := live.(io.Closer); ok {
		if closer := c; closer != nil {
			if closeErr := closer.Close(); closeErr != nil {
				slog.Error("unexpected error", "op", "close", "error", closeErr)
			}
		}
	}
	return stderr.String(), err
}

// isCheckedOutBranchRefusal matches the receive.denyCurrentBranch=refuse error
// sent by a non-bare remote when the pushed branch is the one it has checked out.
func isCheckedOutBranchRefusal(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "refusing to update checked out branch") ||
		strings.Contains(msg, "denycurrentbranch")
}

// allowPushToLegacyRemote sets receive.denyCurrentBranch=ignore on a non-bare
// remote whose root only holds .git (no worktree, so nothing to desynchronize).
// A non-bare remote with real files is refused: its worktree belongs to someone.
func (a GitRepoSyncAction) allowPushToLegacyRemote(ctx context.Context, remoteName string) error {
	loc, ok := parseGitRemoteLocation(a.Dst)
	if !ok {
		return fmt.Errorf("cannot adjust receive policy on remote %s: unsupported transport", a.Dst)
	}
	if !a.remoteHasLegacyLayout(ctx, loc) {
		return fmt.Errorf("remote %s is non-bare with a worktree; refusing to change receive.denyCurrentBranch", a.Dst)
	}
	if err := a.remoteGitConfig(ctx, loc, "receive.denyCurrentBranch", "ignore"); err != nil {
		return err
	}
	slog.Warn("legacy non-bare backup remote: set receive.denyCurrentBranch=ignore; migrate it to bare when possible",
		"dst", a.Dst)
	return nil
}

// remoteHasLegacyLayout reports whether the remote root holds nothing but .git,
// the footprint of a repo initialized non-bare and used without a worktree.
func (a GitRepoSyncAction) remoteHasLegacyLayout(ctx context.Context, loc gitRemoteLocation) bool {
	if loc.host == "" {
		entries, err := os.ReadDir(loc.path)
		if err != nil {
			return false
		}
		return len(entries) == 1 && entries[0].Name() == ".git" && entries[0].IsDir()
	}
	out, err := a.sshOutput(ctx, loc, "ls -a "+shellQuote(loc.path))
	if err != nil {
		return false
	}
	var entries []string
	for _, line := range strings.Split(string(out), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || name == "." || name == ".." {
			continue
		}
		entries = append(entries, name)
	}
	return len(entries) == 1 && entries[0] == ".git"
}

// remoteGitConfig sets key=value in the remote repo config. Legacy non-bare
// remotes keep the git dir at <path>/.git, so -C <path> finds it; bare ones
// also answer with -C <path>.
func (a GitRepoSyncAction) remoteGitConfig(ctx context.Context, loc gitRemoteLocation, key, value string) error {
	if loc.host == "" {
		cmd := execdriver.MustRun(ctx, "git", "-C", loc.path, "config", key, value)
		cmd.Stdout = cmd.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git -C %s config %s %s: %w", loc.path, key, value, err)
		}
		return nil
	}
	if _, err := a.sshOutput(ctx, loc, "git -C "+shellQuote(loc.path)+" config "+shellQuote(key)+" "+shellQuote(value)); err != nil {
		return err
	}
	return nil
}

// sshOutput runs one command on an scp-like or ssh:// remote and returns stdout.
func (a GitRepoSyncAction) sshOutput(ctx context.Context, loc gitRemoteLocation, remoteCmd string) ([]byte, error) {
	args := make([]string, 0, 4)
	if loc.port != "" {
		args = append(args, "-p", loc.port)
	}
	args = append(args, loc.host, remoteCmd)
	cmd := execdriver.MustRun(ctx, "ssh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ssh %s %s: %w: %s", loc.host, remoteCmd, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// remoteHeadSymref asks the remote which ref its HEAD points to. symbolic is
// false when the remote advertises a detached HEAD or no HEAD at all.
func (a GitRepoSyncAction) remoteHeadSymref(ctx context.Context, remoteName string) (target string, symbolic bool, err error) {
	out, err := a.output(ctx, "ls-remote", "--symref", remoteName, "HEAD")
	if err != nil {
		return "", false, fmt.Errorf("inspect remote HEAD of %s: %w", a.Dst, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		ref, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || name != "HEAD" {
			continue
		}
		if symref, ok := strings.CutPrefix(ref, "ref: "); ok {
			return strings.TrimSpace(symref), true, nil
		}
	}
	return "", false, nil
}

// remoteRefExists reports whether the remote currently advertises ref.
func (a GitRepoSyncAction) remoteRefExists(ctx context.Context, remoteName, ref string) bool {
	cmd := a.cmd(ctx, "ls-remote", "--exit-code", remoteName, ref)
	cmd.Stdout = io.Discard
	return cmd.Run() == nil
}

// ensureRemoteHead makes the remote HEAD point at branch, but only when it is
// already broken: detached, absent, or aimed at a ref that no longer exists.
// A HEAD aimed at another live branch is left alone, because the synced branch
// may be a feature branch on a multi-branch remote.
func (a GitRepoSyncAction) ensureRemoteHead(ctx context.Context, remoteName, branch string) error {
	want := "refs/heads/" + branch
	target, symbolic, err := a.remoteHeadSymref(ctx, remoteName)
	if err != nil {
		return err
	}
	if symbolic {
		if target == want {
			return nil
		}
		if a.remoteRefExists(ctx, remoteName, target) {
			slog.Debug("remote HEAD points at another live branch; leaving it",
				"dst", a.Dst, "head", target, "branch", branch)
			return nil
		}
	}
	if err := a.setRemoteHead(ctx, want); err != nil {
		if symbolic {
			return fmt.Errorf("remote HEAD of %s points at %q, which does not exist; set it to %s: %w", a.Dst, target, want, err)
		}
		return fmt.Errorf("remote %s has no valid HEAD; set it to %s: %w", a.Dst, want, err)
	}
	got, symbolic, err := a.remoteHeadSymref(ctx, remoteName)
	if err != nil {
		return err
	}
	if !symbolic || got != want {
		return fmt.Errorf("remote HEAD of %s still points at %q after repair, want %s", a.Dst, got, want)
	}
	slog.Info("repaired remote HEAD", "dst", a.Dst, "now", want)
	return nil
}

// setRemoteHead points a bare remote's HEAD at want. Local paths are rewritten
// directly; scp-like and ssh:// remotes get one ssh command. Other transports
// (https, git, file) have no way to set HEAD and are refused by the caller.
func (a GitRepoSyncAction) setRemoteHead(ctx context.Context, want string) error {
	loc, ok := parseGitRemoteLocation(a.Dst)
	if !ok {
		return fmt.Errorf("cannot set HEAD on remote %s: unsupported transport", a.Dst)
	}
	// A legacy non-bare remote keeps its git dir at <path>/.git, so -C finds it;
	// a bare remote needs --git-dir=<path>.
	legacy := a.remoteHasLegacyLayout(ctx, loc)
	if loc.host == "" {
		args := []string{"--git-dir", loc.path, "symbolic-ref", "HEAD", want}
		if legacy {
			args = []string{"-C", loc.path, "symbolic-ref", "HEAD", want}
		}
		cmd := execdriver.MustRun(ctx, "git", args...)
		cmd.Stdout = cmd.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return nil
	}
	remoteCmd := "git --git-dir=" + shellQuote(loc.path) + " symbolic-ref HEAD " + shellQuote(want)
	if legacy {
		remoteCmd = "git -C " + shellQuote(loc.path) + " symbolic-ref HEAD " + shellQuote(want)
	}
	if _, err := a.sshOutput(ctx, loc, remoteCmd); err != nil {
		return err
	}
	return nil
}

// refreshRemoteHeadRef updates the local refs/remotes/<remote>/HEAD so log
// decorations and default-branch guesses follow the repaired remote HEAD.
func (a GitRepoSyncAction) refreshRemoteHeadRef(ctx context.Context, remoteName string) {
	cmd := a.cmd(ctx, "remote", "set-head", remoteName, "--auto")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = io.Discard
	if err := cmd.Run(); err != nil {
		slog.Debug("could not refresh local remote HEAD ref",
			"src", a.Src, "remote", remoteName, "error", err, "stderr", strings.TrimSpace(stderr.String()))
	}
}

// gitRemoteLocation is the parseable part of a git remote URL needed to run a
// one-off command on the remote side. host is empty for local paths.
type gitRemoteLocation struct {
	host string
	port string
	path string
}

// parseGitRemoteLocation understands absolute local paths, scp-like
// [user@]host:path remotes, and ssh:// (or git+ssh://) URLs. Everything else,
// such as https:// or file://, is rejected.
func parseGitRemoteLocation(raw string) (gitRemoteLocation, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return gitRemoteLocation{}, false
	}
	if strings.Contains(s, "://") {
		return parseSSHRemoteURL(s)
	}
	return parseScpLikeRemote(s)
}

func parseSSHRemoteURL(s string) (gitRemoteLocation, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "ssh" && u.Scheme != "git+ssh") || u.Host == "" {
		return gitRemoteLocation{}, false
	}
	path := strings.TrimPrefix(u.Path, "/")
	if path == "" {
		return gitRemoteLocation{}, false
	}
	host := u.Hostname()
	if u.User != nil {
		host = u.User.String() + "@" + host
	}
	return gitRemoteLocation{host: host, port: u.Port(), path: path}, true
}

// parseScpLikeRemote handles [user@]host:path remotes and absolute local paths.
func parseScpLikeRemote(s string) (gitRemoteLocation, bool) {
	host, path, ok := strings.Cut(s, ":")
	if !ok {
		if filepath.IsAbs(s) {
			return gitRemoteLocation{path: s}, true
		}
		return gitRemoteLocation{}, false
	}
	if host == "" || path == "" || strings.Contains(host, "/") {
		return gitRemoteLocation{}, false
	}
	return gitRemoteLocation{host: host, path: path}, true
}

// shellQuote wraps s in single quotes for the remote POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// checkoutRemoteDefaultBranch checks out origin's default or first remote branch after a clone
// that could not materialize HEAD (broken remote HEAD symref is common on bare rsync remotes).
func (a GitRepoSyncAction) checkoutRemoteDefaultBranch(ctx context.Context) error {
	if out, err := a.output(ctx, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		ref := strings.TrimSpace(string(out))
		if branch, ok := strings.CutPrefix(ref, "refs/remotes/origin/"); ok && branch != "" {
			if err := a.run(ctx, "checkout", "-B", branch, "origin/"+branch); err == nil {
				return nil
			}
		}
	}

	out, err := a.output(ctx, "for-each-ref", "--format=%(refname:short)", "refs/remotes/origin")
	if err != nil {
		return fmt.Errorf("list remote branches: %w", err)
	}
	var preferred, others []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		name := strings.TrimSpace(line)
		if name == "" || name == "origin" || name == "origin/HEAD" {
			continue
		}
		branch, ok := strings.CutPrefix(name, "origin/")
		if !ok || branch == "" || seen[branch] {
			continue
		}
		seen[branch] = true
		if branch == "main" || branch == "master" {
			preferred = append(preferred, branch)
		} else {
			others = append(others, branch)
		}
	}
	// Only reachable when the remote HEAD is broken. Prefer main over master:
	// a stale master left behind by a rename must not win over the live main.
	rank := func(branch string) int {
		switch branch {
		case "main":
			return 0
		case "master":
			return 1
		default:
			return 2
		}
	}
	slices.SortFunc(preferred, func(x, y string) int { return rank(x) - rank(y) })
	candidates := append(preferred, others...)
	for _, branch := range candidates {
		if err := a.run(ctx, "checkout", "-B", branch, "origin/"+branch); err == nil {
			return nil
		}
	}
	return errors.New("no usable origin/* branch to check out")
}
