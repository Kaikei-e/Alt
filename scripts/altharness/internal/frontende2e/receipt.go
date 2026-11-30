package frontende2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"alt/scripts/altharness/internal/fsperm"
)

// Receipt is the durable proof written by `frontend-e2e run` and validated by
// `frontend-e2e verify`, `guard-exec`, `agy-hook pre-shell`, and `host-final`.
type Receipt struct {
	SchemaVersion int               `json:"schema_version"`
	Timestamp     string            `json:"timestamp"`
	GitHead       string            `json:"git_head"`
	ExitCode      int               `json:"exit_code"`
	Command       string            `json:"command"`
	Projects      []string          `json:"projects"`
	SpecsPassed   []string          `json:"specs_passed"`
	FileHashes    map[string]string `json:"file_hashes"`
	Resolution    Resolution        `json:"resolution"`
}

// VerifyResult is the structured result of receipt verification.
type VerifyResult struct {
	OK               bool     `json:"ok"`
	Signal           string   `json:"signal,omitempty"`
	Reason           string   `json:"reason"`
	SuggestedCommand string   `json:"suggested_command,omitempty"`
	RelevantFiles    []string `json:"relevant_files,omitempty"`
	ResolvedSpecs    []string `json:"resolved_specs,omitempty"`
	MissingSpecs     []string `json:"missing_specs,omitempty"`
	StaleFiles       []string `json:"stale_files,omitempty"`
	ReceiptPath      string   `json:"receipt_path,omitempty"`
}

// ComputeFileHashesFromDisk hashes the current working-tree bytes of each
// repo-relative file path. Deleted files hash to the sentinel "deleted".
func ComputeFileHashesFromDisk(repoRoot string, repoRelFiles []string) (map[string]string, error) {
	hashes := make(map[string]string, len(repoRelFiles))
	for _, rel := range uniqueSorted(repoRelFiles) {
		full := filepath.Join(repoRoot, filepath.FromSlash(rel))
		raw, err := os.ReadFile(full)
		if err != nil {
			if os.IsNotExist(err) {
				hashes[rel] = "deleted"
				continue
			}
			return nil, fmt.Errorf("hash %s: %w", rel, err)
		}
		hashes[rel] = sha256Hex(raw)
	}
	return hashes, nil
}

// ComputeFileHashesFromStaged hashes the git index (staged) bytes of each
// repo-relative file path. Staged deletions hash to "deleted".
func ComputeFileHashesFromStaged(ctx context.Context, repoRoot string, repoRelFiles []string) (map[string]string, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git not found in PATH: %w", err)
	}
	hashes := make(map[string]string, len(repoRelFiles))
	for _, rel := range uniqueSorted(repoRelFiles) {
		cmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "show", ":"+rel)
		raw, showErr := cmd.Output()
		if showErr != nil {
			hashes[rel] = "deleted"
			continue
		}
		hashes[rel] = sha256Hex(raw)
	}
	return hashes, nil
}

// WriteReceipt persists a passing Playwright E2E receipt under
// .harness/evidence/frontend-e2e/ (rejecting any symlink path components).
func WriteReceipt(repoRoot string, r Receipt) (string, error) {
	if r.SchemaVersion == 0 {
		r.SchemaVersion = SchemaVersion
	}
	dir := filepath.Join(repoRoot, filepath.FromSlash(ReceiptDirRel))
	if err := ensureNoSymlinkPath(dir); err != nil {
		return "", fmt.Errorf("unsafe receipt dir %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, fsperm.Dir); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", dir, err)
	}
	if err := ensureNoSymlinkPath(dir); err != nil {
		return "", fmt.Errorf("unsafe receipt dir %s: %w", dir, err)
	}

	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode receipt: %w", err)
	}
	raw = append(raw, '\n')

	fp := receiptFingerprint(r.FileHashes, r.SpecsPassed)
	specificPath := filepath.Join(dir, fp+".json")
	latestPath := filepath.Join(dir, "latest.json")
	for _, p := range []string{specificPath, latestPath} {
		if err := ensureNoSymlinkPath(p); err != nil {
			return "", fmt.Errorf("unsafe receipt path %s: %w", p, err)
		}
		if err := os.WriteFile(p, raw, fsperm.File); err != nil {
			return "", fmt.Errorf("write receipt %s: %w", p, err)
		}
	}
	return latestPath, nil
}

// VerifyFilesAgainstReceipts checks whether a passing receipt exists covering
// every resolved Playwright spec and matching the exact SHA-256 content hashes
// of all relevant frontend files.
func VerifyFilesAgainstReceipts(repoRoot string, changedFiles []string, fileHashes map[string]string) VerifyResult {
	res, err := ResolveImpact(repoRoot, changedFiles)
	if err != nil {
		return VerifyResult{
			OK:               false,
			Signal:           SignalUnverified,
			Reason:           fmt.Sprintf("failed to resolve frontend E2E impact: %v", err),
			SuggestedCommand: "./scripts/altharness/alt-harness frontend-e2e doctor",
		}
	}
	if len(res.RelevantFiles) == 0 || len(res.Specs) == 0 {
		return VerifyResult{
			OK:     true,
			Reason: "no frontend UI or managed Playwright E2E files changed",
		}
	}

	suggested := suggestedRunCommand(false)
	dir := filepath.Join(repoRoot, filepath.FromSlash(ReceiptDirRel))
	if err := ensureNoSymlinkPath(dir); err != nil {
		return VerifyResult{
			OK:               false,
			Signal:           SignalUnverified,
			Reason:           fmt.Sprintf("unsafe receipt directory: %v", err),
			SuggestedCommand: suggested,
			RelevantFiles:    res.RelevantFiles,
			ResolvedSpecs:    res.Specs,
			MissingSpecs:     res.Specs,
		}
	}

	receipts := loadCandidateReceipts(dir)
	if len(receipts) == 0 {
		return VerifyResult{
			OK:               false,
			Signal:           SignalUnverified,
			Reason:           fmt.Sprintf("no passing frontend E2E receipt found for %d changed frontend file(s); %d affected Playwright spec(s) have not been run", len(res.RelevantFiles), len(res.Specs)),
			SuggestedCommand: suggested,
			RelevantFiles:    res.RelevantFiles,
			ResolvedSpecs:    res.Specs,
			MissingSpecs:     res.Specs,
		}
	}

	var bestMissing []string
	var bestStale []string
	bestScore := -1

	for _, cand := range receipts {
		if cand.receipt.ExitCode != 0 {
			continue
		}
		passedSet := make(map[string]struct{}, len(cand.receipt.SpecsPassed))
		for _, s := range cand.receipt.SpecsPassed {
			passedSet[normalizeRel(s)] = struct{}{}
		}
		var missing []string
		for _, spec := range res.Specs {
			if _, ok := passedSet[spec]; !ok {
				missing = append(missing, spec)
			}
		}
		var stale []string
		for _, rel := range res.RelevantFiles {
			wantHash := fileHashes[rel]
			gotHash, ok := cand.receipt.FileHashes[rel]
			if !ok || wantHash == "" || gotHash != wantHash {
				stale = append(stale, rel)
			}
		}
		if len(missing) == 0 && len(stale) == 0 {
			return VerifyResult{
				OK:            true,
				Reason:        fmt.Sprintf("verified %d affected Playwright spec(s) via receipt %s", len(res.Specs), filepath.Base(cand.path)),
				RelevantFiles: res.RelevantFiles,
				ResolvedSpecs: res.Specs,
				ReceiptPath:   cand.path,
			}
		}
		score := len(res.Specs) - len(missing) + len(res.RelevantFiles) - len(stale)
		if score > bestScore {
			bestScore = score
			bestMissing = missing
			bestStale = stale
		}
	}

	var detailParts []string
	if len(bestStale) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("stale/unhashed file(s) edited since last E2E run: %s", strings.Join(bestStale, ", ")))
	}
	if len(bestMissing) > 0 {
		detailParts = append(detailParts, fmt.Sprintf("unverified affected Playwright spec(s): %s", strings.Join(bestMissing, ", ")))
	}
	if len(detailParts) == 0 {
		detailParts = append(detailParts, "existing receipt did not pass (exit_code != 0)")
		bestMissing = res.Specs
	}
	return VerifyResult{
		OK:               false,
		Signal:           SignalUnverified,
		Reason:           strings.Join(detailParts, "; "),
		SuggestedCommand: suggested,
		RelevantFiles:    res.RelevantFiles,
		ResolvedSpecs:    res.Specs,
		MissingSpecs:     bestMissing,
		StaleFiles:       bestStale,
	}
}

// VerifyGitCommitGate checks staged (and optionally unstaged tracked) frontend
// changes before allowing `git commit` to execute.
func VerifyGitCommitGate(ctx context.Context, repoRoot string, includeUnstaged bool) VerifyResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(repoRoot) == "" {
		return VerifyResult{OK: true, Reason: "no repository root"}
	}
	// If this repository has no alt-frontend-sv impact map, do not gate unrelated repos.
	if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(ManifestRelPath))); err != nil {
		return VerifyResult{OK: true, Reason: "frontend impact-map.toml absent in repository"}
	}

	var changed []string
	var err error
	if includeUnstaged {
		changed, err = listDirtyRepoFiles(ctx, repoRoot)
	} else {
		changed, err = listStagedRepoFiles(ctx, repoRoot)
	}
	if err != nil {
		return VerifyResult{
			OK:               false,
			Signal:           SignalUnverified,
			Reason:           fmt.Sprintf("unable to inspect git changes before commit: %v", err),
			SuggestedCommand: suggestedRunCommand(!includeUnstaged),
		}
	}
	if len(changed) == 0 {
		return VerifyResult{OK: true, Reason: "no staged frontend changes"}
	}

	res, err := ResolveImpact(repoRoot, changed)
	if err != nil {
		return VerifyResult{
			OK:               false,
			Signal:           SignalUnverified,
			Reason:           fmt.Sprintf("failed to resolve frontend E2E impact: %v", err),
			SuggestedCommand: "./scripts/altharness/alt-harness frontend-e2e doctor",
		}
	}
	if len(res.RelevantFiles) == 0 {
		return VerifyResult{OK: true, Reason: "no frontend UI or managed E2E spec in commit"}
	}

	var hashes map[string]string
	if includeUnstaged {
		hashes, err = ComputeFileHashesFromDisk(repoRoot, res.RelevantFiles)
	} else {
		hashes, err = ComputeFileHashesFromStaged(ctx, repoRoot, res.RelevantFiles)
	}
	if err != nil {
		return VerifyResult{
			OK:               false,
			Signal:           SignalUnverified,
			Reason:           fmt.Sprintf("failed to hash frontend files: %v", err),
			SuggestedCommand: suggestedRunCommand(!includeUnstaged),
			RelevantFiles:    res.RelevantFiles,
			ResolvedSpecs:    res.Specs,
		}
	}

	vr := VerifyFilesAgainstReceipts(repoRoot, res.RelevantFiles, hashes)
	if !vr.OK {
		vr.SuggestedCommand = suggestedRunCommand(!includeUnstaged)
	}
	return vr
}

// FormatGateBlockMessage renders an actionable error message for PreToolUse hooks.
func FormatGateBlockMessage(vr VerifyResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "BLOCKED [%s]: %s\n", SignalUnverified, vr.Reason)
	if len(vr.ResolvedSpecs) > 0 {
		fmt.Fprintf(&b, "Affected Playwright specs (%d): %s\n", len(vr.ResolvedSpecs), strings.Join(vr.ResolvedSpecs, ", "))
	}
	cmd := vr.SuggestedCommand
	if cmd == "" {
		cmd = suggestedRunCommand(true)
	}
	fmt.Fprintf(&b, "Run local mock-backed Playwright E2E first (no Docker stack required):\n  %s\n", cmd)
	return b.String()
}

// EvaluateCorpusC23 executes the deterministic Proven-to-Fail check for CORPUS-01 C-23:
//   - before == after: clean committed baseline passes VerifyGitCommitGate (exit 0).
//   - after != before: staging the modified article detail page without running
//     Playwright E2E is blocked with SignalUnverified and resolves detail.spec.ts.
func EvaluateCorpusC23(ctx context.Context, beforePath, afterPath, targetRelPath string) (bool, string, string) {
	if ctx == nil {
		ctx = context.Background()
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return false, "", "git binary not found in PATH"
	}
	if strings.TrimSpace(targetRelPath) == "" {
		targetRelPath = "alt-frontend-sv/src/routes/(app)/articles/[id]/+page.svelte"
	}
	beforeRaw, err := os.ReadFile(beforePath)
	if err != nil {
		return false, "", fmt.Sprintf("read before %s: %v", beforePath, err)
	}
	afterRaw, err := os.ReadFile(afterPath)
	if err != nil {
		return false, "", fmt.Sprintf("read after %s: %v", afterPath, err)
	}

	tmp, err := os.MkdirTemp("", "alt-corpus-c23-")
	if err != nil {
		return false, "", fmt.Sprintf("mkdirtemp: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	writeTmp := func(rel string, data []byte) error {
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		if mkErr := os.MkdirAll(filepath.Dir(full), fsperm.Dir); mkErr != nil {
			return mkErr
		}
		return os.WriteFile(full, data, fsperm.File)
	}

	manifest := `[meta]
frontend_dir = "alt-frontend-sv"
managed_suites = ["desktop"]
excluded_suites = ["integration", "visual"]
max_fanout_specs = 12

[fallback]
specs = ["tests/e2e/desktop/articles/detail.spec.ts"]

[[rules]]
name = "articles-detail-and-reader"
routes = ["src/routes/(app)/articles/[id]"]
specs = ["tests/e2e/desktop/articles/detail.spec.ts"]
`
	if err := writeTmp(ManifestRelPath, []byte(manifest)); err != nil {
		return false, "", err.Error()
	}
	if err := writeTmp("alt-frontend-sv/tests/e2e/desktop/articles/detail.spec.ts", []byte("expect(railBox.width).toBeLessThanOrEqual(354);\n")); err != nil {
		return false, "", err.Error()
	}
	if err := writeTmp(targetRelPath, beforeRaw); err != nil {
		return false, "", err.Error()
	}

	for _, step := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "Corpus Runner"},
		{"config", "user.email", "corpus@example.com"},
		{"add", "."},
		{"commit", "-q", "-m", "base: before 22rem rail"},
	} {
		cmd := exec.CommandContext(ctx, gitBin, append([]string{"-C", tmp}, step...)...)
		if out, gerr := cmd.CombinedOutput(); gerr != nil {
			return false, "", fmt.Sprintf("git %v failed: %v (%s)", step, gerr, strings.TrimSpace(string(out)))
		}
	}

	if bytes.Equal(beforeRaw, afterRaw) {
		vr := VerifyGitCommitGate(ctx, tmp, false)
		if !vr.OK {
			return false, vr.Signal, vr.Reason
		}
		return true, "", "baseline committed state passes frontend-e2e commit gate"
	}

	if err := writeTmp(targetRelPath, afterRaw); err != nil {
		return false, "", err.Error()
	}
	cmdAdd := exec.CommandContext(ctx, gitBin, "-C", tmp, "add", targetRelPath)
	if out, gerr := cmdAdd.CombinedOutput(); gerr != nil {
		return false, "", fmt.Sprintf("git add failed: %v (%s)", gerr, strings.TrimSpace(string(out)))
	}

	vr := VerifyGitCommitGate(ctx, tmp, false)
	if vr.OK {
		return true, "", "unexpectedly allowed unverified frontend commit"
	}
	return false, vr.Signal, FormatGateBlockMessage(vr)
}

type candidateReceipt struct {
	path    string
	receipt Receipt
}

func loadCandidateReceipts(dir string) []candidateReceipt {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type item struct {
		path    string
		modTime int64
	}
	var files []item
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, ent.Name())
		if st, lerr := os.Lstat(p); lerr != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		} else {
			files = append(files, item{path: p, modTime: st.ModTime().UnixNano()})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if filepath.Base(files[i].path) == "latest.json" {
			return true
		}
		if filepath.Base(files[j].path) == "latest.json" {
			return false
		}
		return files[i].modTime > files[j].modTime
	})
	var out []candidateReceipt
	for _, f := range files {
		raw, rerr := os.ReadFile(f.path)
		if rerr != nil {
			continue
		}
		var rec Receipt
		if json.Unmarshal(raw, &rec) != nil {
			continue
		}
		out = append(out, candidateReceipt{path: f.path, receipt: rec})
	}
	return out
}

func listStagedRepoFiles(ctx context.Context, repoRoot string) ([]string, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "diff", "--cached", "--name-only", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseNulPaths(out), nil
}

func listDirtyRepoFiles(ctx context.Context, repoRoot string) ([]string, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, gitBin, "-C", repoRoot, "--no-optional-locks", "status", "--porcelain", "-uall", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	entries := bytes.Split(out, []byte{0})
	var paths []string
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		xy := string(entry[:2])
		p := string(entry[3:])
		if strings.ContainsAny(xy, "RC") && i+1 < len(entries) {
			i++
			if orig := strings.TrimSpace(string(entries[i])); orig != "" {
				paths = append(paths, orig)
			}
		}
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			paths = append(paths, trimmed)
		}
	}
	return uniqueSorted(paths), nil
}

func parseNulPaths(raw []byte) []string {
	parts := bytes.Split(raw, []byte{0})
	var out []string
	for _, part := range parts {
		if s := strings.TrimSpace(string(part)); s != "" {
			out = append(out, s)
		}
	}
	return uniqueSorted(out)
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func receiptFingerprint(fileHashes map[string]string, specs []string) string {
	h := sha256.New()
	keys := make([]string, 0, len(fileHashes))
	for k := range fileHashes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "f:%s=%s\n", k, fileHashes[k])
	}
	for _, s := range uniqueSorted(specs) {
		_, _ = fmt.Fprintf(h, "s:%s\n", s)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func suggestedRunCommand(staged bool) string {
	if staged {
		return "./scripts/altharness/alt-harness frontend-e2e run --staged"
	}
	return "./scripts/altharness/alt-harness frontend-e2e run"
}
