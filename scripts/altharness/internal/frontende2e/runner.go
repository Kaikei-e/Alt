package frontende2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"alt/scripts/altharness/internal/fsperm"
)

// PlaywrightExecFunc invokes Playwright inside frontendDir with the prepared
// isolated environment and CLI arguments. Injectable for unit tests.
type PlaywrightExecFunc func(ctx context.Context, frontendDir string, env []string, args []string) (exitCode int, output string, err error)

// RunOptions configures `Execute`.
type RunOptions struct {
	RepoRoot         string
	StagedOnly       bool
	ExplicitSpecs    []string
	ExplicitFiles    []string
	DryRun           bool
	Task             string
	EvidenceDir      string
	Env              map[string]string
	PlaywrightRunner PlaywrightExecFunc
}

// RunResult is the structured outcome of `Execute`.
type RunResult struct {
	OK           bool       `json:"ok"`
	ExitCode     int        `json:"exit_code"`
	DurationMS   int64      `json:"duration_ms"`
	Port         int        `json:"port,omitempty"`
	Projects     []string   `json:"projects"`
	Specs        []string   `json:"specs"`
	Command      string     `json:"command"`
	ReceiptPath  string     `json:"receipt_path,omitempty"`
	EvidenceJSON string     `json:"evidence_json,omitempty"`
	EvidenceLog  string     `json:"evidence_log,omitempty"`
	Error        string     `json:"error,omitempty"`
	Output       string     `json:"output,omitempty"`
	Resolution   Resolution `json:"resolution"`
}

// Execute resolves affected Playwright specs, enforces production isolation and
// loopback NO_PROXY, executes Playwright synchronously, checks ARCH-05 clean
// worktree preservation, and writes a verifiable receipt on exit code 0.
func Execute(ctx context.Context, opts RunOptions) RunResult {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := CheckIsolation(opts.Env); err != nil {
		return RunResult{
			OK:         false,
			ExitCode:   ExitFail,
			DurationMS: time.Since(start).Milliseconds(),
			Error:      err.Error(),
		}
	}

	m, err := LoadManifest(opts.RepoRoot)
	if err != nil {
		return RunResult{
			OK:         false,
			ExitCode:   ExitFail,
			DurationMS: time.Since(start).Milliseconds(),
			Error:      err.Error(),
		}
	}
	frontendDir := filepath.Join(opts.RepoRoot, filepath.FromSlash(m.Meta.FrontendDir))

	res, fileHashes, err := resolveForRun(ctx, opts)
	if err != nil {
		return RunResult{
			OK:         false,
			ExitCode:   ExitFail,
			DurationMS: time.Since(start).Milliseconds(),
			Error:      err.Error(),
		}
	}
	if len(res.Specs) == 0 {
		return RunResult{
			OK:         true,
			ExitCode:   ExitOK,
			DurationMS: time.Since(start).Milliseconds(),
			Resolution: *res,
			Output:     "no affected frontend Playwright E2E specs to run",
		}
	}

	port, err := pickIsolatedPort(opts.Env)
	if err != nil {
		return RunResult{
			OK:         false,
			ExitCode:   ExitFail,
			DurationMS: time.Since(start).Milliseconds(),
			Error:      err.Error(),
			Resolution: *res,
		}
	}

	pwArgs := buildPlaywrightArgs(res.Projects, res.Specs)
	cmdDisplay := fmt.Sprintf("ALT_E2E_PORT=%d NO_PROXY=127.0.0.1,localhost npx %s", port, strings.Join(pwArgs, " "))

	if opts.DryRun {
		return RunResult{
			OK:         true,
			ExitCode:   ExitOK,
			DurationMS: time.Since(start).Milliseconds(),
			Port:       port,
			Projects:   res.Projects,
			Specs:      res.Specs,
			Command:    cmdDisplay,
			Resolution: *res,
		}
	}

	beforeStatus := snapshotTrackedStatus(ctx, opts.RepoRoot)
	env := buildIsolatedEnv(opts.Env, port)

	runner := opts.PlaywrightRunner
	if runner == nil {
		runner = defaultPlaywrightRunner
	}
	exitCode, output, runErr := runner(ctx, frontendDir, env, pwArgs)
	afterStatus := snapshotTrackedStatus(ctx, opts.RepoRoot)

	result := RunResult{
		OK:         runErr == nil && exitCode == 0,
		ExitCode:   exitCode,
		DurationMS: time.Since(start).Milliseconds(),
		Port:       port,
		Projects:   res.Projects,
		Specs:      res.Specs,
		Command:    cmdDisplay,
		Output:     output,
		Resolution: *res,
	}
	if runErr != nil {
		result.OK = false
		if result.ExitCode == 0 {
			result.ExitCode = ExitFail
		}
		result.Error = runErr.Error()
	} else if exitCode != 0 {
		result.Error = fmt.Sprintf("playwright exited with code %d", exitCode)
	}

	if result.OK && beforeStatus != "" && afterStatus != "" && beforeStatus != afterStatus {
		result.OK = false
		result.ExitCode = ExitFail
		result.Error = "ARCH-05 violation: Playwright E2E modified tracked repository files"
	}

	if result.OK {
		rec := Receipt{
			SchemaVersion: SchemaVersion,
			Timestamp:     time.Now().UTC().Format(time.RFC3339),
			GitHead:       resolveGitHead(ctx, opts.RepoRoot),
			ExitCode:      0,
			Command:       cmdDisplay,
			Projects:      res.Projects,
			SpecsPassed:   res.Specs,
			FileHashes:    fileHashes,
			Resolution:    *res,
		}
		if rp, werr := WriteReceipt(opts.RepoRoot, rec); werr != nil {
			result.OK = false
			result.ExitCode = ExitFail
			result.Error = fmt.Sprintf("write receipt: %v", werr)
		} else {
			result.ReceiptPath = rp
		}
	}

	if opts.EvidenceDir != "" {
		if jPath, lPath, eErr := writeTaskEvidence(opts.EvidenceDir, result, output); eErr != nil {
			result.OK = false
			result.ExitCode = ExitFail
			result.Error = fmt.Sprintf("write evidence: %v", eErr)
		} else {
			result.EvidenceJSON = jPath
			result.EvidenceLog = lPath
		}
	}

	return result
}

func resolveForRun(ctx context.Context, opts RunOptions) (*Resolution, map[string]string, error) {
	if len(opts.ExplicitSpecs) > 0 {
		var specs []string
		projSet := map[string]struct{}{}
		for _, raw := range opts.ExplicitSpecs {
			s := normalizeRel(raw)
			s = strings.TrimPrefix(s, "alt-frontend-sv/")
			if ProjectForSpec(s) == "" {
				return nil, nil, fmt.Errorf("spec %q does not belong to a managed Playwright project (auth/desktop/mobile/a11y)", raw)
			}
			specs = append(specs, s)
			projSet[ProjectForSpec(s)] = struct{}{}
		}
		specs = uniqueSorted(specs)
		changed, _ := listCurrentFiles(ctx, opts.RepoRoot, opts.StagedOnly)
		var relevant []string
		if res, err := ResolveImpact(opts.RepoRoot, changed); err == nil {
			relevant = res.RelevantFiles
		}
		hashes, err := computeHashes(ctx, opts.RepoRoot, relevant, opts.StagedOnly)
		if err != nil {
			return nil, nil, err
		}
		return &Resolution{
			ChangedFiles:  changed,
			RelevantFiles: relevant,
			Specs:         specs,
			Projects:      mapKeysSorted(projSet),
		}, hashes, nil
	}

	changed := opts.ExplicitFiles
	var err error
	if len(changed) == 0 {
		changed, err = listCurrentFiles(ctx, opts.RepoRoot, opts.StagedOnly)
		if err != nil {
			return nil, nil, fmt.Errorf("list changed files: %w", err)
		}
	}
	res, err := ResolveImpact(opts.RepoRoot, changed)
	if err != nil {
		return nil, nil, err
	}
	hashes, err := computeHashes(ctx, opts.RepoRoot, res.RelevantFiles, opts.StagedOnly)
	if err != nil {
		return nil, nil, err
	}
	return res, hashes, nil
}

func listCurrentFiles(ctx context.Context, repoRoot string, stagedOnly bool) ([]string, error) {
	if stagedOnly {
		return listStagedRepoFiles(ctx, repoRoot)
	}
	return listDirtyRepoFiles(ctx, repoRoot)
}

func computeHashes(ctx context.Context, repoRoot string, relevant []string, stagedOnly bool) (map[string]string, error) {
	if len(relevant) == 0 {
		return map[string]string{}, nil
	}
	if stagedOnly {
		return ComputeFileHashesFromStaged(ctx, repoRoot, relevant)
	}
	return ComputeFileHashesFromDisk(repoRoot, relevant)
}

func pickIsolatedPort(envOverrides map[string]string) (int, error) {
	if envOverrides != nil {
		if raw := strings.TrimSpace(envOverrides["ALT_E2E_PORT"]); raw != "" {
			return strconv.Atoi(raw)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("ALT_E2E_PORT")); raw != "" {
		return strconv.Atoi(raw)
	}
	for range 10 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("allocate isolated loopback port: %w", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if !forbiddenProductionPorts[port] {
			return port, nil
		}
	}
	return 0, errors.New("could not allocate non-production loopback port")
}

func buildPlaywrightArgs(projects, specs []string) []string {
	args := []string{"playwright", "test", "--reporter=list"}
	for _, p := range projects {
		args = append(args, "--project="+p)
	}
	args = append(args, specs...)
	return args
}

func buildIsolatedEnv(overrides map[string]string, port int) []string {
	merged := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			merged[k] = v
		}
	}
	for k, v := range overrides {
		merged[k] = v
	}
	merged["NO_PROXY"] = mergeNoProxy(merged["NO_PROXY"])
	merged["no_proxy"] = mergeNoProxy(merged["no_proxy"])
	merged["ALT_E2E_PORT"] = strconv.Itoa(port)
	// Ensure preview webServer launches cleanly unless explicitly opted out.
	if overrides == nil || overrides["PW_NO_WEBSERVER"] == "" {
		delete(merged, "PW_NO_WEBSERVER")
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	// Deterministic env order.
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out
}

func mergeNoProxy(existing string) string {
	base := []string{"127.0.0.1", "localhost"}
	if strings.TrimSpace(existing) == "" {
		return strings.Join(base, ",")
	}
	parts := strings.Split(existing, ",")
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	for _, req := range base {
		if !seen[req] {
			out = append(out, req)
		}
	}
	return strings.Join(out, ",")
}

func defaultPlaywrightRunner(ctx context.Context, frontendDir string, env []string, args []string) (int, string, error) {
	localPW := filepath.Join(frontendDir, "node_modules", ".bin", "playwright")
	var bin string
	var cmdArgs []string
	if st, err := os.Stat(localPW); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
		bin = localPW
		cmdArgs = args[1:] // drop leading "playwright"
	} else {
		npxBin, err := exec.LookPath("npx")
		if err != nil {
			return ExitFail, "", errors.New("playwright/npx executable not found; run `bun install --frozen-lockfile` in alt-frontend-sv")
		}
		bin = npxBin
		cmdArgs = args
	}
	cmd := exec.CommandContext(ctx, bin, cmdArgs...)
	cmd.Dir = frontendDir
	cmd.Env = env
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err == nil {
		return 0, buf.String(), nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), buf.String(), nil
	}
	return ExitFail, buf.String(), err
}

func snapshotTrackedStatus(ctx context.Context, repoRoot string) string {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	cmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "status", "--porcelain", "--untracked-files=no")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func resolveGitHead(ctx context.Context, repoRoot string) string {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return "unknown"
	}
	cmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "rev-parse", "--short", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	return "unknown"
}

func writeTaskEvidence(evidenceDir string, res RunResult, logText string) (string, string, error) {
	if err := ensureNoSymlinkPath(evidenceDir); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(evidenceDir, fsperm.Dir); err != nil {
		return "", "", err
	}
	jsonPath := filepath.Join(evidenceDir, "frontend-e2e.json")
	logPath := filepath.Join(evidenceDir, "frontend-e2e.log")
	if err := ensureNoSymlinkPath(jsonPath); err != nil {
		return "", "", err
	}
	if err := ensureNoSymlinkPath(logPath); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(logPath, []byte(logText), fsperm.File); err != nil {
		return "", "", err
	}
	copyRes := res
	copyRes.Output = ""
	copyRes.EvidenceJSON = jsonPath
	copyRes.EvidenceLog = logPath
	raw, err := json.MarshalIndent(copyRes, "", "  ")
	if err != nil {
		return "", "", err
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(jsonPath, raw, fsperm.File); err != nil {
		return "", "", err
	}
	return jsonPath, logPath, nil
}
