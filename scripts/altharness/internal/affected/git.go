package affected

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func runGit(ctx context.Context, repo string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return string(out), nil
}

func gitRevExists(ctx context.Context, repo, rev string) bool {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	cmd.Dir = repo
	return cmd.Run() == nil
}

// ResolveBase resolves base in precedence order: flag, ALT_HARNESS_BASE, origin/main, main.
func ResolveBase(ctx context.Context, repo, flagBase string) (baseRef string, mergeBase string, err error) {
	explicit := strings.TrimSpace(flagBase)
	if explicit == "" {
		explicit = strings.TrimSpace(os.Getenv("ALT_HARNESS_BASE"))
	}
	if explicit != "" {
		mb, merr := runGit(ctx, repo, "merge-base", "HEAD", explicit)
		if merr != nil {
			return "", "", fmt.Errorf("BLOCKED: cannot resolve base %q: %w", explicit, merr)
		}
		return explicit, strings.TrimSpace(mb), nil
	}

	candidates := []string{"origin/main", "main"}
	var lastErr error
	for _, cand := range candidates {
		if !gitRevExists(ctx, repo, cand) {
			continue
		}
		mb, merr := runGit(ctx, repo, "merge-base", "HEAD", cand)
		if merr == nil {
			return cand, strings.TrimSpace(mb), nil
		}
		lastErr = merr
	}
	if lastErr != nil {
		return "", "", fmt.Errorf("BLOCKED: failed to compute merge-base for origin/main or main: %w", lastErr)
	}
	return "", "", fmt.Errorf("BLOCKED: none of --base, ALT_HARNESS_BASE, origin/main, or main resolved in %s", repo)
}

// ChangedFiles returns the deduplicated union of git diff <merge-base> and untracked files.
func ChangedFiles(ctx context.Context, repo, mergeBase string) ([]string, error) {
	diffOut, err := runGit(ctx, repo, "diff", "--name-only", mergeBase)
	if err != nil {
		return nil, fmt.Errorf("BLOCKED: %w", err)
	}
	untrackedOut, err := runGit(ctx, repo, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("BLOCKED: %w", err)
	}

	seen := map[string]struct{}{}
	collect := func(raw string) {
		sc := bufio.NewScanner(strings.NewReader(raw))
		for sc.Scan() {
			p := normalizeRelPath(sc.Text())
			if p != "" {
				seen[p] = struct{}{}
			}
		}
	}
	collect(diffOut)
	collect(untrackedOut)

	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// TrackedFiles returns all git-tracked files from git ls-files.
func TrackedFiles(ctx context.Context, repo string) ([]string, error) {
	out, err := runGit(ctx, repo, "ls-files")
	if err != nil {
		return nil, fmt.Errorf("BLOCKED: %w", err)
	}
	var files []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		p := normalizeRelPath(sc.Text())
		if p != "" {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	return files, nil
}

// HeadAndDirty returns the current HEAD SHA and whether the working tree is dirty.
func HeadAndDirty(ctx context.Context, repo string) (string, bool, error) {
	headOut, err := runGit(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return "", false, fmt.Errorf("BLOCKED: %w", err)
	}
	statusOut, err := runGit(ctx, repo, "status", "--porcelain")
	if err != nil {
		return "", false, fmt.Errorf("BLOCKED: %w", err)
	}
	return strings.TrimSpace(headOut), strings.TrimSpace(statusOut) != "", nil
}

func resolveRepoRoot(ctx context.Context, flagRoot string) (string, error) {
	if r := strings.TrimSpace(flagRoot); r != "" {
		abs, err := filepath.Abs(r)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	isReg := func(path string) bool {
		st, err := os.Stat(path)
		return err == nil && !st.IsDir()
	}
	hasMarker := func(dir string) bool {
		return isReg(filepath.Join(dir, "scripts", "lint", "run.sh")) ||
			isReg(filepath.Join(dir, "scripts", "altharness", "alt-harness"))
	}
	wd, err := os.Getwd()
	if err == nil {
		dir := wd
		for {
			if hasMarker(dir) {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if out, gerr := runGit(ctx, wd, "rev-parse", "--show-toplevel"); gerr == nil {
		if top := strings.TrimSpace(out); top != "" {
			return top, nil
		}
	}
	if err != nil {
		return "", err
	}
	return wd, nil
}
