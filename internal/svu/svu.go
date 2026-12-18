// Package svu is an in-process semantic version utility compatible with
// github.com/caarlos0/svu. It reads git tags and commit history directly
// instead of shelling out to the svu binary.
package svu

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/Masterminds/semver/v3"
	execdriver "github.com/lewtec/modot/internal/driver/exec"
)

// Action selects the version transformation.
type Action uint

const (
	ActionNext Action = iota
	ActionMajor
	ActionMinor
	ActionPatch
	ActionCurrent
	ActionPreRelease
)

const (
	TagModeAll     = "all"
	TagModeCurrent = "current"
)

// Options mirrors svu's version resolution options.
type Options struct {
	Action       Action
	Pattern      string
	Prefix       string
	PrefixOutput string
	PreRelease   string
	Metadata     string
	TagMode      string
	Directories  []string
	Always       bool
	KeepV0       bool

	actionSet       bool
	patternSet      bool
	prefixSet       bool
	prefixOutputSet bool
	preReleaseSet   bool
	metadataSet     bool
	tagModeSet      bool
	directoriesSet  bool
	alwaysSet       bool
	keepV0Set       bool
}

// Option is a functional option for the convenience helpers.
type Option func(*Options)

// WithPattern ignores tags that do not match the given glob.
func WithPattern(pattern string) Option {
	return func(o *Options) {
		o.Pattern = pattern
		o.patternSet = true
	}
}

// WithPrefix sets the tag prefix used to find and print the version.
func WithPrefix(prefix string) Option {
	return func(o *Options) {
		o.Prefix = prefix
		o.prefixSet = true
	}
}

// WithPrefixOutput sets the prefix printed in the result.
func WithPrefixOutput(prefix string) Option {
	return func(o *Options) {
		o.PrefixOutput = prefix
		o.prefixOutputSet = true
	}
}

// WithPreRelease sets the version prerelease suffix.
func WithPreRelease(prerelease string) Option {
	return func(o *Options) {
		o.PreRelease = prerelease
		o.preReleaseSet = true
	}
}

// WithMetadata sets the version build metadata.
func WithMetadata(metadata string) Option {
	return func(o *Options) {
		o.Metadata = metadata
		o.metadataSet = true
	}
}

// WithDirectories only considers commits changing the given directories.
func WithDirectories(directories ...string) Option {
	return func(o *Options) {
		o.Directories = append(o.Directories, directories...)
		o.directoriesSet = true
	}
}

// ForCurrentBranch only looks at tags reachable from the current branch.
func ForCurrentBranch() Option {
	return func(o *Options) {
		o.TagMode = TagModeCurrent
		o.tagModeSet = true
	}
}

// ForAllBranches looks at tags from all branches.
func ForAllBranches() Option {
	return func(o *Options) {
		o.TagMode = TagModeAll
		o.tagModeSet = true
	}
}

// WithAlways enables or disables bumping patch when no commit would otherwise
// change the version. Default: true.
func WithAlways(enabled bool) Option {
	return func(o *Options) {
		o.Always = enabled
		o.alwaysSet = true
	}
}

// Always bumps patch when no commit would otherwise change the version.
func Always() Option {
	return WithAlways(true)
}

// WithKeepV0 prevents a major bump while the current version is v0.
// Default: true.
func WithKeepV0(enabled bool) Option {
	return func(o *Options) {
		o.KeepV0 = enabled
		o.keepV0Set = true
	}
}

// KeepV0 prevents a major bump while the current version is v0.
func KeepV0() Option {
	return WithKeepV0(true)
}

// Commit is a commit with its SHA, title, and body.
type Commit struct {
	SHA   string
	Title string
	Body  string
}

var (
	breakingBody = regexp.MustCompile("(?m).*BREAKING[ -]CHANGE:.*")
	breaking     = regexp.MustCompile(`(?im).*(\w+)(\(.*\))?!:.*`)
	feature      = regexp.MustCompile(`(?im).*feat(\(.*\))?:.*`)
	patch        = regexp.MustCompile(`(?im).*fix(\(.*\))?:.*`)
)

var actionAliases = map[string]Action{
	"next":       ActionNext,
	"n":          ActionNext,
	"major":      ActionMajor,
	"minor":      ActionMinor,
	"m":          ActionMinor,
	"patch":      ActionPatch,
	"p":          ActionPatch,
	"current":    ActionCurrent,
	"c":          ActionCurrent,
	"prerelease": ActionPreRelease,
	"pr":         ActionPreRelease,
}

// ParseAction parses a svu action name or alias.
func ParseAction(value string) (Action, error) {
	action, ok := actionAliases[strings.ToLower(strings.TrimSpace(value))]
	if !ok {
		return ActionNext, fmt.Errorf("unknown version bump %q (want next, major, minor, patch, current, or prerelease)", value)
	}
	return action, nil
}

// Version resolves the version for opts in the git repository at root.
func Version(ctx context.Context, root string, opts Options) (string, error) {
	opts = normalizeOptions(opts)

	tag, err := DescribeTag(ctx, root, opts.TagMode, opts.Pattern)
	if err != nil {
		return "", fmt.Errorf("failed to get current tag for repo: %w", err)
	}
	current, err := getCurrentVersion(tag, opts.Prefix)
	if err != nil {
		return "", fmt.Errorf("could not get current version from tag: '%s': %w", tag, err)
	}
	result, err := nextVersion(ctx, root, current, tag, opts)
	if err != nil {
		return "", fmt.Errorf("could not get next tag: '%s': %w", tag, err)
	}

	return opts.PrefixOutput + result.String(), nil
}

func defaultOptions(opts ...Option) Options {
	o := Options{Action: ActionNext, actionSet: true}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

func normalizeOptions(o Options) Options {
	if !o.actionSet {
		o.Action = ActionNext
	}
	if !o.prefixSet {
		o.Prefix = ""
	}
	if !o.tagModeSet {
		o.TagMode = TagModeAll
	}
	if !o.prefixOutputSet {
		o.PrefixOutput = o.Prefix
	}
	if !o.alwaysSet {
		o.Always = true
	}
	if !o.keepV0Set {
		o.KeepV0 = true
	}
	return o
}

// Bump resolves the version for an explicit action with functional options.
func Bump(ctx context.Context, root string, action Action, opts ...Option) (string, error) {
	o := defaultOptions(opts...)
	o.Action = action
	return Version(ctx, root, o)
}

// Next returns the next version based on git history.
func Next(ctx context.Context, root string, opts ...Option) (string, error) {
	return Bump(ctx, root, ActionNext, opts...)
}

// Major bumps the major version.
func Major(ctx context.Context, root string, opts ...Option) (string, error) {
	return Bump(ctx, root, ActionMajor, opts...)
}

// Minor bumps the minor version.
func Minor(ctx context.Context, root string, opts ...Option) (string, error) {
	return Bump(ctx, root, ActionMinor, opts...)
}

// Patch bumps the patch version.
func Patch(ctx context.Context, root string, opts ...Option) (string, error) {
	return Bump(ctx, root, ActionPatch, opts...)
}

// Current returns the current version.
func Current(ctx context.Context, root string, opts ...Option) (string, error) {
	return Bump(ctx, root, ActionCurrent, opts...)
}

// PreRelease bumps the prerelease sequence.
func PreRelease(ctx context.Context, root string, opts ...Option) (string, error) {
	return Bump(ctx, root, ActionPreRelease, opts...)
}

func nextVersion(ctx context.Context, root string, current *semver.Version, tag string, opts Options) (semver.Version, error) {
	if opts.Action == ActionCurrent {
		return *current, nil
	}

	var result semver.Version
	var err error
	switch opts.Action {
	case ActionNext, ActionPreRelease:
		result, err = findNextWithGitLog(ctx, root, current, tag, opts)
	case ActionMajor:
		result = current.IncMajor()
	case ActionMinor:
		result = current.IncMinor()
	case ActionPatch:
		result = current.IncPatch()
	}
	if err != nil {
		return result, err
	}

	if opts.Always {
		clean, _ := current.SetMetadata("")
		clean, _ = clean.SetPrerelease("")
		current = &clean
	}

	if opts.Action == ActionPreRelease {
		result, err = nextPreRelease(current, &result, opts.PreRelease)
		if err != nil {
			return result, err
		}
	} else {
		result, err = result.SetPrerelease(opts.PreRelease)
		if err != nil {
			return result, err
		}
	}

	result, err = result.SetMetadata(opts.Metadata)
	if err != nil {
		return result, err
	}
	return result, nil
}

func nextPreRelease(current, next *semver.Version, prerelease string) (semver.Version, error) {
	var suffix string
	switch {
	case prerelease != "":
		splitPreRelease := strings.Split(prerelease, ".")
		if len(splitPreRelease) > 1 {
			if _, err := strconv.Atoi(splitPreRelease[len(splitPreRelease)-1]); err == nil {
				return current.SetPrerelease(prerelease)
			}
		}
		suffix = prerelease
		preSuffix, _, _ := strings.Cut(current.Prerelease(), ".")
		if preSuffix == prerelease {
			suffix = current.Prerelease()
		}
	case current.Prerelease() != "":
		suffix = current.Prerelease()
	default:
		return *current, fmt.Errorf(
			"--prerelease suffix is required to calculate next pre-release version as suffix could not be determined from current version: %s",
			current.String(),
		)
	}

	splitSuffix := strings.Split(suffix, ".")
	preReleaseName := splitSuffix[0]
	preReleaseVersion := 0

	currentWithoutPreRelease, _ := current.SetPrerelease("")
	if current.Prerelease() == "" && !next.GreaterThan(&currentWithoutPreRelease) {
		bumped := current.IncPatch()
		next = &bumped
	}

	if !next.GreaterThan(&currentWithoutPreRelease) {
		preReleaseVersion = -1
		if len(splitSuffix) == 2 {
			preReleaseName = splitSuffix[0]
			preReleaseVersion, _ = strconv.Atoi(splitSuffix[1])
		} else if len(splitSuffix) > 2 {
			preReleaseName = splitSuffix[len(splitSuffix)-1]
		}
		preReleaseVersion++
	}

	return next.SetPrerelease(fmt.Sprintf("%s.%d", preReleaseName, preReleaseVersion))
}

func getCurrentVersion(tag, prefix string) (*semver.Version, error) {
	if tag == "" {
		return semver.NewVersion("0.0.0")
	}
	return semver.NewVersion(strings.TrimPrefix(tag, prefix))
}

func findNextWithGitLog(ctx context.Context, root string, current *semver.Version, tag string, opts Options) (semver.Version, error) {
	commits, err := Changelog(ctx, root, tag, opts.Directories)
	if err != nil {
		return semver.Version{}, fmt.Errorf("failed to get changelog: %w", err)
	}
	return findNext(current, commits, opts), nil
}

func isBreaking(commit Commit) bool {
	return breakingBody.MatchString(commit.Body) || breaking.MatchString(commit.Title)
}

func isFeature(commit Commit) bool {
	return feature.MatchString(commit.Title)
}

func isPatch(commit Commit) bool {
	return patch.MatchString(commit.Title)
}

func findNext(current *semver.Version, changes []Commit, opts Options) semver.Version {
	var major, minor, patchCommit *Commit
	for i := range changes {
		commit := &changes[i]
		if isBreaking(*commit) {
			major = commit
			break
		}
		if minor == nil && isFeature(*commit) {
			minor = commit
		}
		if patchCommit == nil && isPatch(*commit) {
			patchCommit = commit
		}
	}

	if major != nil {
		if current.Major() == 0 && opts.KeepV0 {
			return current.IncMinor()
		}
		return current.IncMajor()
	}
	if minor != nil {
		return current.IncMinor()
	}
	if patchCommit != nil || opts.Always {
		return current.IncPatch()
	}
	return *current
}

// DescribeTag returns the highest tag matching tagMode/pattern.
func DescribeTag(ctx context.Context, root, tagMode, pattern string) (string, error) {
	args := []string{"tag", "--sort=-version:refname"}
	if tagMode == TagModeCurrent {
		args = append(args, "--merged")
	}
	out, err := runGit(ctx, root, args...)
	if err != nil {
		return "", err
	}
	tags := strings.Split(strings.TrimSpace(out), "\n")
	if len(tags) == 0 {
		return "", nil
	}
	if pattern == "" {
		if tags[0] == "" {
			return "", nil
		}
		return tags[0], nil
	}
	for _, tag := range tags {
		if tag == "" {
			continue
		}
		matched, matchErr := path.Match(pattern, tag)
		if matchErr != nil {
			return "", matchErr
		}
		if matched {
			return tag, nil
		}
	}
	return "", fmt.Errorf("no tags match '%s'", pattern)
}

// Changelog returns commits since tag (or HEAD when tag is empty).
func Changelog(ctx context.Context, root, tag string, dirs []string) ([]Commit, error) {
	ref := "HEAD"
	if tag != "" {
		ref = fmt.Sprintf("tags/%s..HEAD", tag)
	}
	args := []string{"log", "--no-decorate", "--no-color", "--format=%H:%B<svu-commit-end>", ref}
	if len(dirs) > 0 {
		args = append(args, "--")
		args = append(args, dirs...)
	}
	out, err := runGit(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	var result []Commit
	for commit := range strings.SplitSeq(out, "<svu-commit-end>") {
		commit = strings.TrimSpace(commit)
		if commit == "" {
			continue
		}
		hashEndIdx := strings.Index(commit, ":")
		if hashEndIdx < 0 {
			continue
		}
		titleEndIdx := strings.Index(commit, "\n")
		if titleEndIdx < 0 {
			titleEndIdx = len(commit)
		}
		result = append(result, Commit{
			SHA:   commit[:hashEndIdx],
			Title: commit[hashEndIdx+1 : titleEndIdx],
			Body:  commit[min(titleEndIdx+1, len(commit)):],
		})
	}
	return result, nil
}

func runGit(ctx context.Context, root string, args ...string) (string, error) {
	gitArgs := []string{"-C", root, "-c", "log.showSignature=false", "-c", "versionsort.suffix=-"}
	gitArgs = append(gitArgs, args...)
	cmd, err := execdriver.Run(ctx, "git", gitArgs...)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}
