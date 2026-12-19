package commentcheck

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func resolveRepoRoot(ctx context.Context, explicit string) (string, error) {
	dir := strings.TrimSpace(explicit)
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("cannot determine working directory: %w", err)
		}
		dir = wd
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("cannot resolve repo path %q: %w", dir, err)
	}
	top, err := runGitOut(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return "", fmt.Errorf("not a git repository: %s (%v)", abs, err)
	}
	return top, nil
}

func resolveBase(ctx context.Context, repo, explicitBase string) (string, string, error) {
	head, err := runGitOut(ctx, repo, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil || head == "" {
		return "", "", fmt.Errorf("cannot resolve HEAD commit in %s", repo)
	}

	if b := strings.TrimSpace(explicitBase); b != "" {
		mb, err := resolveCandidateBase(ctx, repo, head, b)
		if err != nil {
			return "", "", fmt.Errorf("cannot resolve --base %q: %w", b, err)
		}
		return b, mb, nil
	}

	if envBase := strings.TrimSpace(os.Getenv("ALT_HARNESS_BASE")); envBase != "" {
		mb, err := resolveCandidateBase(ctx, repo, head, envBase)
		if err != nil {
			return "", "", fmt.Errorf("cannot resolve ALT_HARNESS_BASE %q: %w", envBase, err)
		}
		return envBase, mb, nil
	}

	for _, candidate := range []string{"origin/main", "main"} {
		if mb, err := resolveCandidateBase(ctx, repo, head, candidate); err == nil {
			return candidate, mb, nil
		}
	}

	return "", "", fmt.Errorf("no base revision resolved (checked --base, ALT_HARNESS_BASE, origin/main, main)")
}

func resolveCandidateBase(ctx context.Context, repo, head, ref string) (string, error) {
	target, err := runGitOut(ctx, repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || target == "" {
		return "", fmt.Errorf("ref %q does not resolve to a commit", ref)
	}
	mb, err := runGitOut(ctx, repo, "merge-base", head, target)
	if err != nil || mb == "" {
		return "", fmt.Errorf("no merge-base between HEAD and %q", ref)
	}
	return mb, nil
}

func collectAddedLines(ctx context.Context, repo, mergeBase string) (map[string]map[int]string, error) {
	added := map[string]map[int]string{}

	diffOut, err := runGitBytes(ctx, repo,
		"-c", "core.quotepath=false",
		"-c", "diff.noprefix=false",
		"diff", "-U0", "--no-ext-diff", "--no-color", mergeBase,
	)
	if err != nil {
		return nil, fmt.Errorf("git diff -U0 %s failed: %w", mergeBase, err)
	}
	parseUnifiedDiffAdded(diffOut, added)

	untrackedOut, err := runGitBytes(ctx, repo, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("git ls-files --others failed: %w", err)
	}
	for _, entry := range bytes.Split(untrackedOut, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		rel := filepath.ToSlash(string(entry))
		if _, exists := added[rel]; exists {
			continue
		}
		lines, ok := readTextLines(filepath.Join(repo, filepath.FromSlash(rel)))
		if !ok {
			continue
		}
		m := make(map[int]string, len(lines))
		for i, line := range lines {
			m[i+1] = line
		}
		added[rel] = m
	}

	return added, nil
}

func parseUnifiedDiffAdded(diffBytes []byte, out map[string]map[int]string) {
	sc := bufio.NewScanner(bytes.NewReader(diffBytes))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	curPath := ""
	curLine := 0
	inHunk := false

	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "diff --git ") {
			curPath = ""
			inHunk = false
			continue
		}
		if strings.HasPrefix(line, "+++ ") {
			curPath = parseDiffPlusPath(line[4:])
			inHunk = false
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			if start, ok := parseHunkNewStart(line); ok {
				curLine = start
				inHunk = curPath != ""
			} else {
				inHunk = false
			}
			continue
		}
		if !inHunk || curPath == "" {
			continue
		}
		if strings.HasPrefix(line, "+") {
			if out[curPath] == nil {
				out[curPath] = map[int]string{}
			}
			out[curPath][curLine] = strings.TrimSuffix(line[1:], "\r")
			curLine++
			continue
		}
		if strings.HasPrefix(line, " ") {
			curLine++
		}
	}
}

func parseDiffPlusPath(raw string) string {
	s := strings.TrimSuffix(raw, "\r")
	if idx := strings.IndexByte(s, '\t'); idx >= 0 {
		s = s[:idx]
	}
	if s == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		if unq, err := strconv.Unquote(s); err == nil {
			s = unq
		}
	}
	s = strings.TrimPrefix(s, "b/")
	return filepath.ToSlash(s)
}

func parseHunkNewStart(header string) (int, bool) {
	plusIdx := strings.Index(header, " +")
	if plusIdx < 0 {
		return 0, false
	}
	rest := header[plusIdx+2:]
	end := strings.IndexAny(rest, ", ")
	if end >= 0 {
		rest = rest[:end]
	}
	n, err := strconv.Atoi(rest)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func readTextLines(path string) ([]string, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	probe := raw
	if len(probe) > 4096 {
		probe = probe[:4096]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		return nil, false
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, true
}

func runGitOut(ctx context.Context, dir string, args ...string) (string, error) {
	b, err := runGitBytes(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func runGitBytes(ctx context.Context, dir string, args ...string) ([]byte, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git not found on PATH")
	}
	fullArgs := append([]string{"-C", dir, "--no-optional-locks"}, args...)
	cmd := exec.CommandContext(ctx, gitBin, fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s", err, msg)
	}
	return stdout.Bytes(), nil
}
