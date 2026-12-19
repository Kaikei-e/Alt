package guards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"alt/scripts/altharness/internal/commentcheck"
	"alt/scripts/altharness/internal/ratchet"
)

const (
	lintChangedGolangciVersion = "v2.14.0"
	lintChangedAstGrepVersion  = "0.42.1"
	lintChangedSgConfigRel     = "scripts/lint/ast-grep/sgconfig.yml"
	lintChangedUsage           = "usage: alt-harness lint-changed [--root <dir>] [--hook]"
)

var (
	lintLookPathFn       = exec.LookPath
	lintResolveAstGrepFn = defaultResolveAstGrep
)

type lintChangedResult struct {
	blocked  []string
	failures []string
}

func (r lintChangedResult) hasIssues() bool {
	return len(r.blocked) > 0 || len(r.failures) > 0
}

func (r lintChangedResult) blockedOutput() string {
	return strings.Join(r.blocked, "\n")
}

func (r lintChangedResult) combinedOutput() string {
	var parts []string
	if len(r.blocked) > 0 {
		parts = append(parts, r.blocked...)
	}
	if len(r.failures) > 0 {
		parts = append(parts, r.failures...)
	}
	if len(parts) == 0 {
		return ""
	}
	return "Changed-file lint gate failed (fix violations before stopping):\n\n" + strings.Join(parts, "\n\n")
}

// RunLintChanged executes changed-file static linting on branch and working-tree changes.
func RunLintChanged(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return RunLintChangedWithStdin(ctx, args, nil, stdout, stderr)
}

// RunLintChangedWithStdin executes `alt-harness lint-changed` with optional hook stdin.
func RunLintChangedWithStdin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}

	hookMode := false
	rootArg := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			_, _ = fmt.Fprintln(stdout, lintChangedUsage)
			return 0
		case "--hook":
			hookMode = true
		case "--root":
			if i+1 >= len(args) {
				_, _ = fmt.Fprintln(stderr, lintChangedUsage)
				return 2
			}
			i++
			rootArg = args[i]
		default:
			_, _ = fmt.Fprintf(stderr, "unknown flag %q\n%s\n", args[i], lintChangedUsage)
			return 2
		}
	}

	stopHookActive := false
	if hookMode && stdin != nil {
		if raw, err := io.ReadAll(stdin); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			var payload map[string]any
			if json.Unmarshal(raw, &payload) == nil {
				stopHookActive, _ = payload["stop_hook_active"].(bool)
				if rootArg == "" {
					if cwd, ok := payload["cwd"].(string); ok && strings.TrimSpace(cwd) != "" {
						rootArg = strings.TrimSpace(cwd)
					}
				}
			}
		}
	}

	return runLintChangedGate(ctx, rootArg, hookMode, stopHookActive, stderr)
}

func runLintChangedGate(ctx context.Context, rootArg string, hookMode, stopHookActive bool, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	res := evaluateChangedLint(ctx, rootArg)
	if stopHookActive {
		if len(res.blocked) > 0 {
			_, _ = fmt.Fprintln(stderr, res.blockedOutput())
		}
		return 0
	}
	if !res.hasIssues() {
		return 0
	}
	msg := strings.TrimSpace(res.combinedOutput())
	if msg == "" {
		msg = "changed-file lint gate failed"
	}
	_, _ = fmt.Fprintln(stderr, msg)
	if hookMode {
		return 2
	}
	return 1
}

func defaultAgyRunChangedLint(ctx context.Context, repoRoot string) (int, string) {
	res := evaluateChangedLint(ctx, repoRoot)
	if !res.hasIssues() {
		return 0, ""
	}
	return 1, res.combinedOutput()
}

func extractBlockedLines(output string) string {
	var lines []string
	for _, raw := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "BLOCKED:") {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, "\n")
}

func evaluateChangedLint(ctx context.Context, rootArg string) lintChangedResult {
	var res lintChangedResult
	gitBin, err := lintLookPathFn("git")
	if err != nil {
		res.blocked = append(res.blocked, "BLOCKED: git is not found on PATH; install git and ensure it is on PATH")
		return res
	}

	repoRoot, rootErr := resolveLintChangedRootStrict(ctx, gitBin, rootArg)
	if rootErr != "" {
		res.blocked = append(res.blocked, rootErr)
		return res
	}

	mergeBase, baseErr := resolveLintChangedBase(ctx, gitBin, repoRoot)
	if baseErr != "" {
		res.blocked = append(res.blocked, baseErr)
		return res
	}

	scan, scanErr := collectChangedFiles(ctx, gitBin, repoRoot, mergeBase)
	if scanErr != "" {
		res.blocked = append(res.blocked, scanErr)
		return res
	}
	if len(scan.allPaths) == 0 {
		return res
	}

	goPkgsByMod := map[string]map[string]struct{}{}
	pyFilesByMod := map[string][]string{}
	tsFilesByMod := map[string][]string{}
	var astGrepFiles []string

	for _, rel := range scan.existingFiles {
		norm := filepath.ToSlash(rel)
		if isIgnoredForChangedLint(norm) {
			continue
		}
		absPath := filepath.Join(repoRoot, filepath.FromSlash(norm))
		info, statErr := os.Stat(absPath)
		if statErr != nil || info.IsDir() {
			continue
		}
		if !isGeneratedGoPath(norm) && !isGeneratedTSPath(norm) {
			astGrepFiles = append(astGrepFiles, norm)
		}
		ext := strings.ToLower(filepath.Ext(absPath))
		switch ext {
		case ".go":
			if isGeneratedGoPath(norm) {
				continue
			}
			modRoot := findNearestProjectRoot(absPath, repoRoot, "go.mod")
			if modRoot == "" {
				continue
			}
			pkgRel, relErr := filepath.Rel(modRoot, filepath.Dir(absPath))
			if relErr != nil {
				continue
			}
			pkgSpec := "./" + filepath.ToSlash(pkgRel)
			if pkgRel == "." {
				pkgSpec = "."
			}
			if goPkgsByMod[modRoot] == nil {
				goPkgsByMod[modRoot] = map[string]struct{}{}
			}
			goPkgsByMod[modRoot][pkgSpec] = struct{}{}
		case ".py":
			pyRoot := findNearestProjectRoot(absPath, repoRoot, "pyproject.toml")
			if pyRoot == "" {
				continue
			}
			if relPy, relErr := filepath.Rel(pyRoot, absPath); relErr == nil {
				pyFilesByMod[pyRoot] = append(pyFilesByMod[pyRoot], filepath.ToSlash(relPy))
			}
		case ".ts", ".tsx", ".svelte":
			if isGeneratedTSPath(norm) {
				continue
			}
			tsRoot := findNearestProjectRoot(absPath, repoRoot, "package.json")
			if tsRoot == "" {
				continue
			}
			if relTS, relErr := filepath.Rel(tsRoot, absPath); relErr == nil {
				tsFilesByMod[tsRoot] = append(tsFilesByMod[tsRoot], filepath.ToSlash(relTS))
			}
		}
	}

	// 1. Go changed packages via golangci-lint with repo .golangci.yml.
	for _, modRoot := range sortedKeys(goPkgsByMod) {
		pkgs := make([]string, 0, len(goPkgsByMod[modRoot]))
		for pkg := range goPkgsByMod[modRoot] {
			pkgs = append(pkgs, pkg)
		}
		sort.Strings(pkgs)
		relMod, relErr := filepath.Rel(repoRoot, modRoot)
		if relErr != nil {
			relMod = modRoot
		}
		pkgs, skipped := filterBuildableGoPackages(ctx, modRoot, pkgs)
		if len(pkgs) == 0 {
			continue
		}
		out, isBlocked, failed := lintChangedGoPackages(ctx, repoRoot, modRoot, mergeBase, pkgs)
		if failed {
			if len(skipped) > 0 {
				out += "\n" + skippedGoPackagesNote(filepath.ToSlash(relMod), skipped)
			}
			if isBlocked {
				res.blocked = append(res.blocked, out)
			} else {
				res.failures = append(res.failures, out)
			}
		}
	}

	// 2. Python changed files via uv run --no-sync ruff check + ruff format --check.
	for _, pyRoot := range sortedSliceMapKeys(pyFilesByMod) {
		files := uniqueSortedStrings(pyFilesByMod[pyRoot])
		out, isBlocked, failed := lintChangedPythonFiles(ctx, repoRoot, pyRoot, files)
		if failed {
			if isBlocked {
				res.blocked = append(res.blocked, out)
			} else {
				res.failures = append(res.failures, out)
			}
		}
	}

	// 3. TypeScript / Svelte changed files via biome lint (in biome-configured projects).
	for _, tsRoot := range sortedSliceMapKeys(tsFilesByMod) {
		files := uniqueSortedStrings(tsFilesByMod[tsRoot])
		out, isBlocked, failed := lintChangedTSFiles(ctx, repoRoot, tsRoot, files)
		if failed {
			if isBlocked {
				res.blocked = append(res.blocked, out)
			} else {
				res.failures = append(res.failures, out)
			}
		}
	}

	// 4. ast-grep scan on changed files using the repo rule set.
	if len(astGrepFiles) > 0 {
		out, isBlocked, failed := lintChangedAstGrep(ctx, repoRoot, uniqueSortedStrings(astGrepFiles))
		if failed {
			if isBlocked {
				res.blocked = append(res.blocked, out)
			} else {
				res.failures = append(res.failures, out)
			}
		}
	}

	// 5. CHECK-02 inline suppression ratchet.
	if needsRatchetCheck(repoRoot, scan.allPaths) {
		var rOut, rErr bytes.Buffer
		if rc := ratchet.Run(ctx, []string{"--repo-root", repoRoot}, &rOut, &rErr); rc != 0 {
			msg := strings.TrimSpace(rErr.String())
			if msg == "" {
				msg = strings.TrimSpace(rOut.String())
			}
			if msg == "" {
				msg = fmt.Sprintf("suppression ratchet exited with code %d", rc)
			}
			res.failures = append(res.failures, "[ratchet] "+msg)
		}
	}

	// 6. Consecutive added comment check on the same merge-base scope.
	if out, isBlocked, failed := lintChangedCommentCheck(ctx, repoRoot, mergeBase); failed {
		if isBlocked {
			res.blocked = append(res.blocked, out)
		} else {
			res.failures = append(res.failures, out)
		}
	}

	return res
}

func lintChangedCommentCheck(ctx context.Context, repoRoot, mergeBase string) (string, bool, bool) {
	var outBuf, errBuf bytes.Buffer
	rc := commentcheck.Run(ctx, []string{"--repo-root", repoRoot, "--base", mergeBase}, &outBuf, &errBuf)
	switch rc {
	case 0:
		return "", false, false
	case 1:
		msg := strings.TrimSpace(outBuf.String())
		if msg == "" {
			msg = strings.TrimSpace(errBuf.String())
		}
		if msg == "" {
			msg = "comment-check found consecutive added comment lines"
		}
		return "[comment-check] " + msg, false, true
	default:
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = strings.TrimSpace(outBuf.String())
		}
		if msg == "" {
			msg = fmt.Sprintf("BLOCKED: [comment-check] exited with code %d", rc)
		} else if !strings.HasPrefix(msg, "BLOCKED:") {
			msg = "BLOCKED: [comment-check] " + msg
		}
		return msg, true, true
	}
}

func resolveLintChangedRootStrict(ctx context.Context, gitBin, explicit string) (string, string) {
	candidate := strings.TrimSpace(explicit)
	if candidate == "" {
		candidate = strings.TrimSpace(os.Getenv("ALT_HARNESS_REPO_ROOT"))
	}
	if candidate == "" {
		if wd, err := os.Getwd(); err == nil {
			candidate = wd
		}
	}
	if candidate == "" {
		return "", "BLOCKED: repository root could not be resolved; pass --root <dir> or run inside a git repository"
	}
	absDir, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Sprintf("BLOCKED: repository root %q is invalid (%v); pass --root <dir>", candidate, err)
	}
	cmd := exec.CommandContext(ctx, gitBin, "-C", absDir, "--no-optional-locks", "rev-parse", "--show-toplevel")
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Sprintf("BLOCKED: repository root could not be resolved in %s (%s); run inside a git repository or pass --root <dir>", absDir, detail)
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return "", fmt.Sprintf("BLOCKED: git rev-parse --show-toplevel returned empty root in %s; run inside a git repository", absDir)
	}
	return top, ""
}

func resolveLintChangedBase(ctx context.Context, gitBin, repoRoot string) (string, string) {
	var candidates []string
	if envBase := strings.TrimSpace(os.Getenv("ALT_HARNESS_BASE")); envBase != "" {
		candidates = append(candidates, envBase)
	}
	candidates = append(candidates, "origin/main", "main")

	for _, cand := range candidates {
		cmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "merge-base", "HEAD", cand)
		out, err := cmd.Output()
		if err == nil {
			if mb := strings.TrimSpace(string(out)); mb != "" {
				return mb, ""
			}
		}
	}
	return "", fmt.Sprintf("BLOCKED: cannot resolve git base ref (tried %s); fetch origin/main, create main, or set ALT_HARNESS_BASE=<ref>", strings.Join(candidates, ", "))
}

type dirtyScan struct {
	existingFiles []string
	allPaths      []string
}

func collectChangedFiles(ctx context.Context, gitBin, repoRoot, mergeBase string) (dirtyScan, string) {
	diffCmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "diff", "--name-only", "-z", mergeBase+"..HEAD")
	diffOut, err := diffCmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(diffOut))
		if detail == "" {
			detail = err.Error()
		}
		return dirtyScan{}, fmt.Sprintf("BLOCKED: git diff --name-only %s..HEAD failed (%s); verify git repository state", mergeBase, detail)
	}

	statusCmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "status", "--porcelain", "-z", "-uall")
	statusOut, err := statusCmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(statusOut))
		if detail == "" {
			detail = err.Error()
		}
		return dirtyScan{}, fmt.Sprintf("BLOCKED: git status --porcelain failed (%s); verify git repository state", detail)
	}

	allSet := map[string]struct{}{}
	deletedSet := map[string]bool{}
	existingSet := map[string]struct{}{}

	for _, entry := range bytes.Split(diffOut, []byte{0}) {
		p := strings.TrimSpace(string(entry))
		if p == "" {
			continue
		}
		allSet[p] = struct{}{}
	}

	entries := bytes.Split(statusOut, []byte{0})
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		xy := string(entry[:2])
		path := string(entry[3:])
		origPath := ""
		if strings.ContainsAny(xy, "RC") && i+1 < len(entries) {
			i++
			origPath = string(entries[i])
		}
		if strings.TrimSpace(origPath) != "" {
			allSet[origPath] = struct{}{}
		}
		if strings.TrimSpace(path) != "" {
			allSet[path] = struct{}{}
			if xy[0] == 'D' || xy[1] == 'D' {
				deletedSet[path] = true
			} else {
				existingSet[path] = struct{}{}
			}
		}
	}

	for p := range allSet {
		if deletedSet[p] {
			continue
		}
		absPath := filepath.Join(repoRoot, filepath.FromSlash(p))
		if st, statErr := os.Stat(absPath); statErr == nil && !st.IsDir() {
			existingSet[p] = struct{}{}
		}
	}

	var scan dirtyScan
	for p := range allSet {
		scan.allPaths = append(scan.allPaths, p)
	}
	for p := range existingSet {
		scan.existingFiles = append(scan.existingFiles, p)
	}
	sort.Strings(scan.allPaths)
	sort.Strings(scan.existingFiles)
	return scan, ""
}

func needsRatchetCheck(repoRoot string, allPaths []string) bool {
	supPath := filepath.Join(repoRoot, "scripts", "lint", "ratchet", "suppressions.toml")
	st, err := os.Stat(supPath)
	if err != nil || st.IsDir() {
		return false
	}
	for _, rel := range allPaths {
		norm := filepath.ToSlash(rel)
		if norm == "scripts/lint/ratchet/suppressions.toml" {
			return true
		}
		if isIgnoredForChangedLint(norm) {
			continue
		}
		switch strings.ToLower(filepath.Ext(norm)) {
		case ".py", ".go", ".rs", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".svelte":
			return true
		}
	}
	return false
}

func isIgnoredForChangedLint(norm string) bool {
	return norm == "stopped-using-k8s" ||
		strings.HasPrefix(norm, "stopped-using-k8s/") ||
		strings.HasPrefix(norm, "scripts/harness/corpus/")
}

func isGeneratedGoPath(norm string) bool {
	return strings.HasSuffix(norm, ".pb.go") ||
		strings.HasSuffix(norm, ".connect.go") ||
		strings.Contains(norm, "/gen/") ||
		strings.HasPrefix(norm, "gen/")
}

func isGeneratedTSPath(norm string) bool {
	return strings.HasSuffix(norm, "_pb.ts") ||
		strings.Contains(norm, "/lib/gen/")
}

func findNearestProjectRoot(filePath, repoRoot, markerFile string) string {
	dir := filepath.Dir(filePath)
	cleanRoot := ""
	if strings.TrimSpace(repoRoot) != "" {
		if absRoot, err := filepath.Abs(repoRoot); err == nil {
			cleanRoot = filepath.Clean(absRoot)
		}
	}
	if absDir, err := filepath.Abs(dir); err == nil {
		dir = filepath.Clean(absDir)
	}
	for {
		if st, err := os.Stat(filepath.Join(dir, markerFile)); err == nil && !st.IsDir() {
			return dir
		}
		if cleanRoot != "" && dir == cleanRoot {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func resolveGolangciLintBin(ctx context.Context, repoRoot string) string {
	if goBin, err := lintLookPathFn("go"); err == nil {
		cmd := exec.CommandContext(ctx, goBin, "env", "GOVERSION")
		cmd.Dir = repoRoot
		if out, gerr := cmd.Output(); gerr == nil {
			goVer := strings.TrimSpace(string(out))
			if goVer != "" {
				if base := lintCacheBase(); base != "" {
					cached := filepath.Join(base, "alt-lint", goVer, "golangci-lint-"+lintChangedGolangciVersion, "golangci-lint")
					if st, serr := os.Stat(cached); serr == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
						return cached
					}
				}
			}
		}
	}
	if pathBin, err := lintLookPathFn("golangci-lint"); err == nil {
		return pathBin
	}
	return ""
}

func defaultResolveAstGrep() (string, error) {
	if p, err := lintLookPathFn("ast-grep"); err == nil {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err == nil {
		p := filepath.Join(home, ".local", "bin", "ast-grep")
		if st, serr := os.Stat(p); serr == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("ast-grep not found in PATH or ~/.local/bin/ast-grep")
}

func lintCacheBase() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return xdg
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cache")
	}
	return ""
}

// filterBuildableGoPackages drops packages with no files under default build constraints (ADR-001050).
func filterBuildableGoPackages(ctx context.Context, modRoot string, pkgs []string) (kept, skipped []string) {
	goBin, err := lintLookPathFn("go")
	if err != nil {
		return pkgs, nil
	}
	args := append([]string{"list", "-e", "-f", "{{.Dir}}|{{len .GoFiles}}|{{len .TestGoFiles}}|{{len .XTestGoFiles}}"}, pkgs...)
	cmd := exec.CommandContext(ctx, goBin, args...)
	cmd.Dir = modRoot
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	out, err := cmd.Output()
	if err != nil {
		return pkgs, nil
	}
	empty := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) != 4 || parts[0] == "" {
			continue
		}
		if parts[1] == "0" && parts[2] == "0" && parts[3] == "0" {
			empty[filepath.Clean(parts[0])] = true
		}
	}
	absMod, err := filepath.EvalSymlinks(modRoot)
	if err != nil {
		absMod = modRoot
	}
	for _, pkg := range pkgs {
		dir := filepath.Join(absMod, filepath.FromSlash(pkg))
		if empty[dir] || empty[filepath.Join(modRoot, filepath.FromSlash(pkg))] {
			skipped = append(skipped, pkg)
			continue
		}
		kept = append(kept, pkg)
	}
	return kept, skipped
}

func skippedGoPackagesNote(relMod string, skipped []string) string {
	return fmt.Sprintf("[%s] note: skipped packages with no Go files under default build constraints: %s", relMod, strings.Join(skipped, " "))
}

func lintChangedGoPackages(ctx context.Context, repoRoot, modRoot, mergeBase string, pkgs []string) (string, bool, bool) {
	relMod, err := filepath.Rel(repoRoot, modRoot)
	if err != nil {
		relMod = modRoot
	}
	relSlash := filepath.ToSlash(relMod)

	if relSlash == "scripts/altharness" || strings.HasPrefix(relSlash, "scripts/altharness/") {
		goBin, gerr := lintLookPathFn("go")
		if gerr != nil {
			return fmt.Sprintf("BLOCKED: [%s] go is not found on PATH; install Go to run go vet", relSlash), true, true
		}
		vetArgs := append([]string{"vet"}, pkgs...)
		vetCmd := exec.CommandContext(ctx, goBin, vetArgs...)
		vetCmd.Dir = modRoot
		vetCmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
		if out, vetErr := vetCmd.CombinedOutput(); vetErr != nil {
			return fmt.Sprintf("[%s] go vet failed on %s:\n%s", relSlash, strings.Join(pkgs, " "), strings.TrimSpace(string(out))), false, true
		}
		lintBin := resolveGolangciLintBin(ctx, repoRoot)
		if lintBin == "" {
			return fmt.Sprintf("BLOCKED: [%s] golangci-lint is not available on PATH or cache; install golangci-lint %s to verify changed Go packages", relSlash, lintChangedGolangciVersion), true, true
		}
		newFromRev := mergeBase
		if strings.TrimSpace(newFromRev) == "" {
			newFromRev = "HEAD"
		}
		args := append([]string{"run", "--no-config", "--default=none", "--enable=unused,ineffassign", "--new-from-rev=" + newFromRev}, pkgs...)
		cmd := exec.CommandContext(ctx, lintBin, args...)
		cmd.Dir = modRoot
		cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
		if out, runErr := cmd.CombinedOutput(); runErr != nil {
			trimmed := strings.TrimSpace(string(out))
			if trimmed == "" {
				trimmed = runErr.Error()
			}
			return fmt.Sprintf("[%s] golangci-lint (unused/ineffassign) failed on %s:\n%s", relSlash, strings.Join(pkgs, " "), trimmed), false, true
		}
		return "", false, false
	}

	lintBin := resolveGolangciLintBin(ctx, repoRoot)
	if lintBin == "" {
		return fmt.Sprintf("BLOCKED: [%s] golangci-lint is not available on PATH or cache; install golangci-lint %s to verify changed Go packages", relSlash, lintChangedGolangciVersion), true, true
	}
	args := []string{"run"}
	cfg := filepath.Join(repoRoot, ".golangci.yml")
	if st, serr := os.Stat(cfg); serr == nil && !st.IsDir() {
		args = append(args, "--config", cfg)
	}
	args = append(args, pkgs...)
	cmd := exec.CommandContext(ctx, lintBin, args...)
	cmd.Dir = modRoot
	cmd.Env = append(os.Environ(), "GOFLAGS=-buildvcs=false")
	out, runErr := cmd.CombinedOutput()
	if runErr == nil {
		return "", false, false
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		trimmed = runErr.Error()
	}
	return fmt.Sprintf("[%s] golangci-lint failed on %s:\n%s", relSlash, strings.Join(pkgs, " "), trimmed), false, true
}

func lintChangedPythonFiles(ctx context.Context, repoRoot, pyRoot string, files []string) (string, bool, bool) {
	relMod, err := filepath.Rel(repoRoot, pyRoot)
	if err != nil {
		relMod = pyRoot
	}
	relSlash := filepath.ToSlash(relMod)

	uvBin, uerr := lintLookPathFn("uv")
	if uerr != nil {
		return fmt.Sprintf("BLOCKED: [%s] uv is not found on PATH; install uv and run 'uv sync --frozen' in %s", relSlash, relSlash), true, true
	}
	venvStat, venvErr := os.Stat(filepath.Join(pyRoot, ".venv"))
	if venvErr != nil || !venvStat.IsDir() {
		return fmt.Sprintf("BLOCKED: [%s] .venv is missing in %s; run 'uv sync --frozen' in %s", relSlash, relSlash, relSlash), true, true
	}

	probeCmd := exec.CommandContext(ctx, uvBin, "run", "--no-sync", "ruff", "--version")
	probeCmd.Dir = pyRoot
	if out, probeErr := probeCmd.CombinedOutput(); probeErr != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" {
			detail = probeErr.Error()
		}
		return fmt.Sprintf("BLOCKED: [%s] ruff cannot run via 'uv run --no-sync' (%s); run 'uv sync --frozen' in %s", relSlash, detail, relSlash), true, true
	}

	checkArgs := append([]string{"run", "--no-sync", "ruff", "check"}, files...)
	cmd := exec.CommandContext(ctx, uvBin, checkArgs...)
	cmd.Dir = pyRoot
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return fmt.Sprintf("[%s] ruff check failed:\n%s", relSlash, strings.TrimSpace(string(out))), false, true
	}

	fmtArgs := append([]string{"run", "--no-sync", "ruff", "format", "--check"}, files...)
	cmdFmt := exec.CommandContext(ctx, uvBin, fmtArgs...)
	cmdFmt.Dir = pyRoot
	if out, runErr := cmdFmt.CombinedOutput(); runErr != nil {
		return fmt.Sprintf("[%s] ruff format --check failed:\n%s", relSlash, strings.TrimSpace(string(out))), false, true
	}
	return "", false, false
}

func lintChangedTSFiles(ctx context.Context, repoRoot, tsRoot string, files []string) (string, bool, bool) {
	hasBiomeCfg := false
	for _, name := range []string{"biome.json", "biome.jsonc"} {
		if st, err := os.Stat(filepath.Join(tsRoot, name)); err == nil && !st.IsDir() {
			hasBiomeCfg = true
			break
		}
	}
	if !hasBiomeCfg {
		return "", false, false
	}
	relMod, err := filepath.Rel(repoRoot, tsRoot)
	if err != nil {
		relMod = tsRoot
	}
	relSlash := filepath.ToSlash(relMod)
	localBiome := filepath.Join(tsRoot, "node_modules", ".bin", "biome")
	if st, err := os.Stat(localBiome); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return fmt.Sprintf("BLOCKED: [%s] biome is missing at %s/node_modules/.bin/biome; run 'bun install --frozen-lockfile' in %s", relSlash, relSlash, relSlash), true, true
	}
	args := append([]string{"lint"}, files...)
	cmd := exec.CommandContext(ctx, localBiome, args...)
	cmd.Dir = tsRoot
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return fmt.Sprintf("[%s] biome lint failed:\n%s", relSlash, strings.TrimSpace(string(out))), false, true
	}
	return "", false, false
}

func lintChangedAstGrep(ctx context.Context, repoRoot string, files []string) (string, bool, bool) {
	sgCfg := filepath.Join(repoRoot, filepath.FromSlash(lintChangedSgConfigRel))
	if st, err := os.Stat(sgCfg); err != nil || st.IsDir() {
		return "", false, false
	}
	bin, err := lintResolveAstGrepFn()
	if err != nil {
		return fmt.Sprintf("BLOCKED: [ast-grep] %v; install ast-grep-cli==%s", err, lintChangedAstGrepVersion), true, true
	}
	args := append([]string{"scan", "-c", lintChangedSgConfigRel, "--"}, files...)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = repoRoot
	out, runErr := cmd.CombinedOutput()
	if runErr == nil {
		return "", false, false
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		return fmt.Sprintf("BLOCKED: [ast-grep] failed to execute ast-grep: %v", runErr), true, true
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		trimmed = runErr.Error()
	}
	return fmt.Sprintf("[ast-grep] ast-grep scan failed:\n%s", trimmed), false, true
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedSliceMapKeys(m map[string][]string) []string {
	return sortedKeys(m)
}

func uniqueSortedStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
