package guards

import (
	"alt/scripts/altharness/internal/fsperm"
	"alt/scripts/altharness/internal/packet"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	harnessExitOK    = 0
	harnessExitError = 1
	harnessExitUsage = 2

	parallelismBaseDefault = 2
	parallelismWindow      = 10
	parallelismMax         = 8
	parallelismMin         = 1
	parallelismStep        = 2
	scaleUpMaxReverted     = 1
	scaleDownMinReverted   = 3
	scaleDownMinMismatch   = 2
	maxAssistantMsgChars   = 4000
	detachedSHALen         = 12
	activePacketFilename   = "active-packet.json"
	decisionsFilename      = "decisions.tsv"
	parallelismFilename    = "parallelism.json"
	subagentsFilename      = "subagents.jsonl"
)

var (
	tsvColumns          = []string{"ts", "phase", "decision", "why", "evidence", "result"}
	terminalResults     = map[string]struct{}{"adopted": {}, "reverted": {}, "mismatch": {}, "cancelled": {}}
	validResults        = map[string]struct{}{"adopted": {}, "reverted": {}, "mismatch": {}, "cancelled": {}, "info": {}}
	validPolicies       = map[string]struct{}{"fix-existing": {}, "block-new": {}}
	placeholderEvidence = map[string]struct{}{
		"": {}, "tbd": {}, "n/a": {}, "na": {}, "-": {}, "--": {}, "—": {}, "todo": {}, "none": {},
		"null": {}, "done": {}, "ok": {}, "なし": {}, "無し": {}, "未記入": {}, "未定": {}, "xxx": {}, "...": {},
	}
	placeholderInitValues = map[string]struct{}{
		"": {}, "tbd": {}, "n/a": {}, "na": {}, "-": {}, "--": {}, "—": {}, "todo": {}, "none": {},
		"null": {}, "なし": {}, "無し": {}, "未記入": {}, "未定": {}, "xxx": {}, "...": {},
	}
	pointerRE          = regexp.MustCompile(`(?i)^(?:#\d+|(?:ADR-\d{6}|PM-\d{4}-\d{3}|C-\d{2,})(?:\b|$)|commit:[0-9a-fA-F]{4,40}|cmd:\S[^\t\r\n]*|https?://\S+|file://\S+|[^\s=+@][^\s]*/[^\s]+|[^\s=+@][^\s]*\.(?:py|go|rs|ts|tsx|js|jsx|svelte|sh|md|json|jsonl|tsv|toml|yaml|yml|txt|log|sql|proto))$`)
	packetIDRE         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,63}$`)
	initPolicyRE       = regexp.MustCompile(`(?:^|[\s;])policy=([^\s;]+)`)
	initCompletionRE   = regexp.MustCompile(`(?:^|[\s;])completion=(.+)$`)
	parallelismArrowRE = regexp.MustCompile(`parallelism\s+\d+\s*->\s*(\d+)`)
	parallelismEqRE    = regexp.MustCompile(`parallelism=(\d+)`)
)

// SanitizeBranchName collapses a git branch into one safe directory component.
func SanitizeBranchName(branch string) string {
	cleaned := regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(strings.TrimSpace(branch), "-")
	cleaned = regexp.MustCompile(`\.{2,}`).ReplaceAllString(cleaned, "-")
	cleaned = regexp.MustCompile(`-{2,}`).ReplaceAllString(cleaned, "-")
	cleaned = strings.Trim(cleaned, ".-")
	if cleaned == "" {
		return "default"
	}
	return cleaned
}

// ResolveRepoRoot finds the repository root without spawning a subprocess.
func ResolveRepoRoot(override, startDir string) string {
	if strings.TrimSpace(override) != "" {
		return resolveExisting(override)
	}
	if env := strings.TrimSpace(os.Getenv("ALT_HARNESS_REPO_ROOT")); env != "" {
		return resolveExisting(env)
	}
	probe := startDir
	if probe == "" {
		if cwd, err := os.Getwd(); err == nil {
			probe = cwd
		}
	}
	probe = resolveExisting(probe)
	dir := probe
	for dir != "" {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	if claude := strings.TrimSpace(os.Getenv("CLAUDE_PROJECT_DIR")); claude != "" {
		p := resolveExisting(claude)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	return probe
}

func resolveExisting(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

func readGitHead(repoRoot string) string {
	dot := filepath.Join(repoRoot, ".git")
	info, err := os.Lstat(dot)
	if err != nil {
		return ""
	}
	headFile := filepath.Join(dot, "HEAD")
	if !info.IsDir() {
		raw, err := os.ReadFile(dot)
		if err != nil {
			return ""
		}
		line := strings.TrimSpace(strings.Split(string(raw), "\n")[0])
		if !strings.HasPrefix(line, "gitdir:") {
			return ""
		}
		gitDir := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
		if !filepath.IsAbs(gitDir) {
			gitDir = resolveExisting(filepath.Join(repoRoot, gitDir))
		}
		headFile = filepath.Join(gitDir, "HEAD")
	}
	raw, err := os.ReadFile(headFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// ResolveGitBranch reads the current branch from .git/HEAD.
func ResolveGitBranch(repoRoot, override string) string {
	if strings.TrimSpace(override) != "" {
		return strings.TrimSpace(override)
	}
	if env := strings.TrimSpace(os.Getenv("ALT_HARNESS_BRANCH")); env != "" {
		return env
	}
	head := readGitHead(repoRoot)
	if head == "" {
		return "default"
	}
	if strings.HasPrefix(head, "ref: refs/heads/") {
		name := strings.TrimSpace(strings.TrimPrefix(head, "ref: refs/heads/"))
		if name == "" {
			return "default"
		}
		return name
	}
	if strings.HasPrefix(head, "ref: ") {
		name := strings.TrimSpace(strings.TrimPrefix(head, "ref: "))
		if name == "" {
			return "default"
		}
		return name
	}
	if len(head) > detachedSHALen {
		head = head[:detachedSHALen]
	}
	return "detached-" + head
}

// RunDirForBranch returns <repo>/.harness/runs/<sanitized-branch>.
func RunDirForBranch(repoRoot, branch string) (string, error) {
	repoResolved := resolveExisting(repoRoot)
	if repoResolved == "" {
		return "", fmt.Errorf("empty repository root")
	}
	harnessDir := filepath.Join(repoResolved, ".harness")
	runsDir := filepath.Join(harnessDir, "runs")
	safe := SanitizeBranchName(ResolveGitBranch(repoResolved, branch))
	branchDir := filepath.Join(runsDir, safe)
	for _, component := range []string{harnessDir, runsDir, branchDir} {
		info, err := os.Lstat(component)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", fmt.Errorf("inspect run directory component %s: %w", component, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("run directory component must not be a symlink: %s", component)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("run directory component is not a directory: %s", component)
		}
	}
	resolvedRunsBase, err := resolveNonStrict(runsDir)
	if err != nil {
		return "", fmt.Errorf("resolve .harness/runs: %w", err)
	}
	if !pathWithin(resolvedRunsBase, repoResolved) || resolvedRunsBase == repoResolved {
		return "", fmt.Errorf("resolved .harness/runs escapes repository root: %s", resolvedRunsBase)
	}
	resolvedTarget, err := resolveNonStrict(branchDir)
	if err != nil {
		return "", fmt.Errorf("resolve run directory: %w", err)
	}
	if !pathWithin(resolvedTarget, resolvedRunsBase) || resolvedTarget == resolvedRunsBase {
		return "", fmt.Errorf("resolved run directory escapes .harness/runs: %s", resolvedTarget)
	}
	return branchDir, nil
}

// LoadActivePacket loads active-packet.json when active=true.
// A malformed file or symlink returns an error. A missing file returns (nil, "").
func LoadActivePacket(repoRoot, branch string) (map[string]any, string) {
	var pktPath string
	if env := strings.TrimSpace(os.Getenv("ALT_ACTIVE_PACKET")); env != "" {
		pktPath = env
	} else {
		runDir, err := RunDirForBranch(repoRoot, branch)
		if err != nil {
			return nil, err.Error()
		}
		pktPath = filepath.Join(runDir, activePacketFilename)
	}
	info, err := os.Lstat(pktPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ""
		}
		return nil, fmt.Sprintf("could not resolve active packet path: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Sprintf("active packet file must not be a symlink: %s", pktPath)
	}
	if strings.TrimSpace(os.Getenv("ALT_ACTIVE_PACKET")) == "" {
		resolved, err := filepath.EvalSymlinks(pktPath)
		if err != nil {
			return nil, fmt.Sprintf("could not resolve active packet path: %v", err)
		}
		repoResolved := resolveExisting(repoRoot)
		if !pathWithin(resolved, repoResolved) && resolved != repoResolved {
			return nil, fmt.Sprintf("active packet file escapes repository root: %s", pktPath)
		}
	}
	raw, err := os.ReadFile(pktPath)
	if err != nil {
		return nil, fmt.Sprintf("malformed active packet JSON (%s): %v", pktPath, err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Sprintf("malformed active packet JSON (%s): %v", pktPath, err)
	}
	if data["active"] != true {
		return nil, ""
	}
	return data, ""
}

func validateTSVField(name, value string) (string, error) {
	if strings.ContainsAny(value, "\t\n\r") {
		return "", fmt.Errorf("field '%s' must not contain tabs or newlines", name)
	}
	cleaned := strings.TrimSpace(value)
	if cleaned == "" {
		return "", fmt.Errorf("field '%s' must not be empty", name)
	}
	return cleaned, nil
}

// IsValidEvidencePointer reports whether evidence is a concrete pointer.
func IsValidEvidencePointer(evidence string) bool {
	if strings.ContainsAny(evidence, "\t\r\n") {
		return false
	}
	cleaned := strings.TrimSpace(evidence)
	if _, ok := placeholderEvidence[strings.ToLower(cleaned)]; ok {
		return false
	}
	if isFormulaTrigger(cleaned) {
		return false
	}
	return pointerRE.MatchString(cleaned)
}

// Parallelism is the LOOP-06 recommendation.
type Parallelism struct {
	Base        int
	Delta       int
	Recommended int
	WindowSize  int
	Counts      map[string]int
	Reason      string
}

// ComputeRecommendedParallelism starts at base (default 2), adds 2 after 10 clean packets, and subtracts 2 on trouble.
func ComputeRecommendedParallelism(outcomes []string, base int) Parallelism {
	if base < parallelismMin {
		base = parallelismMin
	}
	if base > parallelismMax {
		base = parallelismMax
	}
	var terminal []string
	for _, r := range outcomes {
		if _, ok := terminalResults[r]; ok {
			terminal = append(terminal, r)
		}
	}
	window := terminal
	if len(window) > parallelismWindow {
		window = window[len(window)-parallelismWindow:]
	}
	counts := map[string]int{"adopted": 0, "reverted": 0, "mismatch": 0, "cancelled": 0}
	for _, item := range window {
		counts[item]++
	}
	out := Parallelism{Base: base, WindowSize: len(window), Counts: counts}
	if len(window) == 0 {
		out.Recommended = base
		out.Reason = "no terminal packet outcomes recorded yet; holding base parallelism"
		return out
	}
	if counts["reverted"] >= scaleDownMinReverted || counts["mismatch"] >= scaleDownMinMismatch {
		out.Delta = -parallelismStep
		out.Recommended = base + out.Delta
		if out.Recommended < parallelismMin {
			out.Recommended = parallelismMin
		}
		out.Reason = fmt.Sprintf("last %d outcomes had reverted=%d, mismatch=%d; scaling down (-2, floor %d)", len(window), counts["reverted"], counts["mismatch"], parallelismMin)
		return out
	}
	if len(window) >= parallelismWindow && counts["adopted"] > 0 && counts["reverted"] <= scaleUpMaxReverted && counts["mismatch"] == 0 {
		out.Delta = parallelismStep
		out.Recommended = base + out.Delta
		if out.Recommended > parallelismMax {
			out.Recommended = parallelismMax
		}
		out.Reason = fmt.Sprintf("last %d outcomes had adopted=%d, reverted=%d, mismatch=0; scaling up (+2, cap %d)", len(window), counts["adopted"], counts["reverted"], parallelismMax)
		return out
	}
	out.Recommended = base
	out.Reason = fmt.Sprintf("last %d outcomes in steady/warm-up band (adopted=%d, reverted=%d, mismatch=%d, required_window=%d); holding parallelism", len(window), counts["adopted"], counts["reverted"], counts["mismatch"], parallelismWindow)
	return out
}

func utcNow() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

func ensureDecisions(runDir string) (string, error) {
	if err := os.MkdirAll(runDir, fsperm.Dir); err != nil {
		return "", err
	}
	path := filepath.Join(runDir, decisionsFilename)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		header := strings.Join(tsvColumns, "\t") + "\n"
		if err := os.WriteFile(path, []byte(header), fsperm.File); err != nil {
			return "", err
		}
	}
	return path, nil
}

func appendDecision(runDir, phase, decision, why, evidence, result string) (string, error) {
	path := filepath.Join(runDir, decisionsFilename)
	if err := AppendDecisionToFile(path, phase, decision, why, evidence, result); err != nil {
		return "", err
	}
	return path, nil
}

func isFormulaTrigger(value string) bool {
	if value == "" {
		return false
	}
	switch value[0] {
	case '=', '+', '@':
		return true
	case '-':
		if len(value) >= 2 {
			switch value[1] {
			case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '=', '+', '@', '(':
				return true
			}
		}
	}
	return false
}

func sanitizeTSVFormula(value string) string {
	if isFormulaTrigger(value) {
		return "'" + value
	}
	return value
}

func isInvalidInitValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if strings.Trim(trimmed, "; \t") == "" {
		return true
	}
	_, isPlaceholder := placeholderInitValues[strings.ToLower(trimmed)]
	return isPlaceholder
}

func checkHarnessPrefixSymlinks(absPath string) error {
	slash := filepath.ToSlash(absPath)
	idx := strings.Index(slash, "/.harness/")
	if idx < 0 {
		return nil
	}
	prefix := filepath.FromSlash(slash[:idx])
	harnessDir := filepath.Join(prefix, ".harness")
	runsDir := filepath.Join(harnessDir, "runs")
	for _, p := range []string{harnessDir, runsDir} {
		if st, err := os.Lstat(p); err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("harness directory component must not be a symlink: %s", p)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func ensureNoSymlinkParent(parentDir string) error {
	cur := filepath.Clean(parentDir)
	for {
		st, err := os.Lstat(cur)
		if err == nil {
			if st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("parent directory must not be a symlink: %s", cur)
			}
			if !st.IsDir() {
				return fmt.Errorf("parent path is not a directory: %s", cur)
			}
			return nil
		}
		if !os.IsNotExist(err) {
			return err
		}
		next := filepath.Dir(cur)
		if next == cur {
			return nil
		}
		cur = next
	}
}

func readRegularFileNoSymlink(path string) ([]byte, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := checkHarnessPrefixSymlinks(absPath); err != nil {
		return nil, err
	}
	parentDir := filepath.Dir(absPath)
	if st, err := os.Lstat(parentDir); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("parent directory must not be a symlink: %s", parentDir)
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("file must not be a symlink: %s", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	root, err := os.OpenRoot(parentDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.Base(absPath))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

func writeFileInDirRoot(dir, filename string, data []byte) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := checkHarnessPrefixSymlinks(filepath.Join(absDir, filename)); err != nil {
		return err
	}
	if st, err := os.Lstat(absDir); err != nil {
		return err
	} else if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("directory must not be a symlink: %s", dir)
	} else if !st.IsDir() {
		return fmt.Errorf("path is not a directory: %s", dir)
	}
	root, err := os.OpenRoot(absDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if st, err := root.Lstat(filename); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("target file must not be a symlink: %s", filepath.Join(dir, filename))
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("target file is not a regular file: %s", filepath.Join(dir, filename))
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := root.OpenFile(filename, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fsperm.File)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// DecisionFinding is one LOOP-03 integrity issue found in decisions.tsv.
type DecisionFinding struct {
	Line    int    `json:"line"`
	Column  string `json:"column"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ValidateDecisionsFile validates a decisions.tsv file against the LOOP-03
// 6-column schema, Row 1 init invariant, RFC3339 timestamps, concrete evidence
// pointers, and canonical result vocabulary.
func ValidateDecisionsFile(path string) (int, []DecisionFinding, error) {
	raw, err := readRegularFileNoSymlink(path)
	if err != nil {
		return 0, nil, err
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if text == "" {
		return 0, []DecisionFinding{{
			Line: 1, Column: "header", Code: "INVALID_HEADER",
			Message: "decisions.tsv is empty",
		}}, nil
	}
	text = strings.TrimSuffix(text, "\n")
	lines := strings.Split(text, "\n")
	expectedHeader := strings.Join(tsvColumns, "\t")
	var findings []DecisionFinding
	if lines[0] != expectedHeader {
		findings = append(findings, DecisionFinding{
			Line: 1, Column: "header", Code: "INVALID_HEADER",
			Message: fmt.Sprintf("expected exact 6-column header %q, got %q", expectedHeader, lines[0]),
		})
	}
	if len(lines) < 2 {
		findings = append(findings, DecisionFinding{
			Line: 2, Column: "phase", Code: "MISSING_INIT_ROW",
			Message: "decisions.tsv must contain Row 1 with phase='init' recording policy= and completion=",
		})
		return 0, findings, nil
	}
	rowCount := 0
	for idx, line := range lines[1:] {
		lineNo := idx + 2
		rowIdx := idx + 1
		rowCount++
		if line == "" {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "row", Code: "EMPTY_ROW",
				Message: "blank row is not allowed in decisions.tsv",
			})
			continue
		}
		if strings.ContainsRune(line, '\r') {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "row", Code: "MULTILINE_FIELD",
				Message: "row must not contain carriage return characters",
			})
		}
		parts := strings.Split(line, "\t")
		if len(parts) != len(tsvColumns) {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "row", Code: "INVALID_COLUMN_COUNT",
				Message: fmt.Sprintf("expected %d tab-separated columns, got %d", len(tsvColumns), len(parts)),
			})
			continue
		}
		ts, phase, decision, why, evidence, result := parts[0], parts[1], parts[2], parts[3], parts[4], parts[5]
		if ts == "" || strings.TrimSpace(ts) != ts {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "ts", Code: "INVALID_TIMESTAMP",
				Message: fmt.Sprintf("invalid RFC3339/ISO8601 timestamp %q", ts),
			})
		} else if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "ts", Code: "INVALID_TIMESTAMP",
				Message: fmt.Sprintf("invalid RFC3339/ISO8601 timestamp %q: %v", ts, err),
			})
		}
		for _, field := range []struct {
			name string
			val  string
		}{
			{"phase", phase},
			{"decision", decision},
			{"why", why},
		} {
			trimmed := strings.TrimSpace(field.val)
			if trimmed == "" {
				findings = append(findings, DecisionFinding{
					Line: lineNo, Column: field.name, Code: "EMPTY_FIELD",
					Message: fmt.Sprintf("field %q must not be empty", field.name),
				})
			} else if isFormulaTrigger(trimmed) {
				findings = append(findings, DecisionFinding{
					Line: lineNo, Column: field.name, Code: "FORMULA_INJECTION",
					Message: fmt.Sprintf("field %q contains unescaped spreadsheet formula trigger", field.name),
				})
			}
		}
		if isFormulaTrigger(strings.TrimSpace(evidence)) {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "evidence", Code: "FORMULA_INJECTION",
				Message: fmt.Sprintf("evidence %q contains unescaped spreadsheet formula trigger", evidence),
			})
		}
		if !IsValidEvidencePointer(evidence) {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "evidence", Code: "INVALID_EVIDENCE",
				Message: fmt.Sprintf("evidence %q must be a concrete pointer", evidence),
			})
		}
		if _, ok := validResults[result]; !ok {
			findings = append(findings, DecisionFinding{
				Line: lineNo, Column: "result", Code: "INVALID_RESULT",
				Message: fmt.Sprintf("invalid result %q", result),
			})
		}
		if rowIdx == 1 {
			if phase != "init" {
				findings = append(findings, DecisionFinding{
					Line: lineNo, Column: "phase", Code: "MISSING_INIT_PHASE",
					Message: fmt.Sprintf("Row 1 phase must be 'init', got %q", phase),
				})
			}
			polMatch := initPolicyRE.FindStringSubmatch(decision)
			if len(polMatch) < 2 {
				findings = append(findings, DecisionFinding{
					Line: lineNo, Column: "decision", Code: "INVALID_INIT_POLICY",
					Message: "Row 1 decision must specify policy=fix-existing or policy=block-new",
				})
			} else if _, ok := validPolicies[polMatch[1]]; !ok {
				findings = append(findings, DecisionFinding{
					Line: lineNo, Column: "decision", Code: "INVALID_INIT_POLICY",
					Message: fmt.Sprintf("Row 1 decision has invalid policy=%q (expected fix-existing or block-new)", polMatch[1]),
				})
			}
			compMatch := initCompletionRE.FindStringSubmatch(decision)
			if len(compMatch) < 2 || strings.Trim(strings.TrimSpace(compMatch[1]), "; \t") == "" {
				findings = append(findings, DecisionFinding{
					Line: lineNo, Column: "decision", Code: "MISSING_INIT_COMPLETION",
					Message: "Row 1 decision must specify non-empty completion=<criteria>",
				})
			}
		}
	}
	return rowCount, findings, nil
}

// AppendDecisionToFile validates fields against the canonical LOOP-03/LOOP-06
// decisions.tsv schema and appends one row to decisionsPath (creating the
// header and canonical Row 1 init if the file does not exist yet or is empty).
func AppendDecisionToFile(decisionsPath, phase, decision, why, evidence, result string) error {
	var err error
	phase, err = validateTSVField("phase", phase)
	if err != nil {
		return err
	}
	phase = sanitizeTSVFormula(phase)
	decision, err = validateTSVField("decision", decision)
	if err != nil {
		return err
	}
	decision = sanitizeTSVFormula(decision)
	why, err = validateTSVField("why", why)
	if err != nil {
		return err
	}
	why = sanitizeTSVFormula(why)
	evidence, err = validateTSVField("evidence", evidence)
	if err != nil {
		return err
	}
	if !IsValidEvidencePointer(evidence) {
		return fmt.Errorf("evidence '%s' must be a concrete pointer (file path, commit:<sha>, cmd:<command>, #<seq>, ADR/PM/C id, or URL)", evidence)
	}
	if _, ok := validResults[result]; !ok {
		return fmt.Errorf("invalid result '%s'", result)
	}
	absPath, err := filepath.Abs(decisionsPath)
	if err != nil {
		return err
	}
	if err := checkHarnessPrefixSymlinks(absPath); err != nil {
		return err
	}
	if info, lerr := os.Lstat(absPath); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("decisions file must not be a symlink: %s", decisionsPath)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("decisions file is not a regular file: %s", decisionsPath)
		}
	} else if !os.IsNotExist(lerr) {
		return lerr
	}
	parentDir := filepath.Dir(absPath)
	if err := ensureNoSymlinkParent(parentDir); err != nil {
		return err
	}
	if err := os.MkdirAll(parentDir, fsperm.Dir); err != nil {
		return err
	}
	if err := ensureNoSymlinkParent(parentDir); err != nil {
		return err
	}
	root, err := os.OpenRoot(parentDir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	baseName := filepath.Base(absPath)
	if info, lerr := root.Lstat(baseName); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("decisions file must not be a symlink: %s", decisionsPath)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("decisions file is not a regular file: %s", decisionsPath)
		}
	} else if !os.IsNotExist(lerr) {
		return lerr
	}
	f, err := root.OpenFile(baseName, os.O_CREATE|os.O_APPEND|os.O_WRONLY, fsperm.File)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return fmt.Errorf("decisions file is not a regular file: %s", decisionsPath)
	}
	now := utcNow()
	var buf strings.Builder
	if st.Size() == 0 {
		buf.WriteString(strings.Join(tsvColumns, "\t") + "\n")
		if phase != "init" {
			buf.WriteString(strings.Join([]string{
				now,
				"init",
				"policy=fix-existing; goal=auto-initialized harness run; completion=./scripts/lint/run.sh <target> exit 0",
				"auto-initialized LOOP-03 decision log (override via harness-run init --force)",
				"docs/ADR/001039.md",
				"info",
			}, "\t") + "\n")
		}
	}
	buf.WriteString(strings.Join([]string{now, phase, decision, why, evidence, result}, "\t") + "\n")
	if _, err := f.WriteString(buf.String()); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func readDecisions(runDir string) []map[string]string {
	path := filepath.Join(runDir, decisionsFilename)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	header := strings.Join(tsvColumns, "\t")
	start := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == header {
		start = 1
	}
	var rows []map[string]string
	for _, line := range lines[start:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		for len(parts) < len(tsvColumns) {
			parts = append(parts, "")
		}
		row := map[string]string{}
		for i, col := range tsvColumns {
			row[col] = parts[i]
		}
		rows = append(rows, row)
	}
	return rows
}

// RunHarness is the harness_run.py CLI.
func RunHarness(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, harnessUsage())
		if len(args) == 0 {
			fmt.Fprintln(stderr, "error: a subcommand is required")
			return harnessExitUsage
		}
		return harnessExitOK
	}
	sub := args[0]
	rest := args[1:]
	repoFlag, branch, rest, err := takeCommon(rest)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	repo := ResolveRepoRoot(repoFlag, "")
	switch sub {
	case "init":
		return cmdInit(repo, branch, rest, stdout, stderr)
	case "log":
		return cmdLog(repo, branch, rest, stdout, stderr)
	case "validate":
		return cmdValidate(repo, branch, rest, stdout, stderr)
	case "parallelism":
		return cmdParallelism(repo, branch, rest, stdout, stderr)
	case "deactivate-packet":
		return cmdDeactivate(repo, branch, rest, stdout, stderr)
	case "status":
		return cmdStatus(repo, branch, rest, stdout, stderr)
	case "subagent-stop":
		return cmdSubagentStop(ctx, repo, branch, rest, stdin, stderr)
	case "activate-packet":
		return cmdActivate(ctx, repo, branch, rest, stdout, stderr)
	case "record-handoff":
		return cmdHandoff(ctx, repo, branch, rest, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "error: unknown subcommand %s\n", sub)
		return harnessExitUsage
	}
}

func harnessUsage() string {
	return "usage: harness <init|log|validate|parallelism|activate-packet|deactivate-packet|record-handoff|subagent-stop|status> [flags]\n"
}

func takeCommon(args []string) (repo, branch string, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--repo-root":
			if i+1 >= len(args) {
				return "", "", nil, fmt.Errorf("argument --repo-root: expected one argument")
			}
			repo = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--repo-root="):
			repo = strings.TrimPrefix(args[i], "--repo-root=")
		case args[i] == "--branch":
			if i+1 >= len(args) {
				return "", "", nil, fmt.Errorf("argument --branch: expected one argument")
			}
			branch = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--branch="):
			branch = strings.TrimPrefix(args[i], "--branch=")
		default:
			rest = append(rest, args[i])
		}
	}
	return repo, branch, rest, nil
}

type parsedHarnessFlags struct {
	values      map[string]string
	bools       map[string]bool
	positionals []string
	help        bool
}

func parseSubFlags(args []string, valueNames, boolNames map[string]bool) (parsedHarnessFlags, error) {
	out := parsedHarnessFlags{
		values: map[string]string{},
		bools:  map[string]bool{},
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" || a == "--help" {
			out.help = true
			return out, nil
		}
		if a == "--" {
			out.positionals = append(out.positionals, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			out.positionals = append(out.positionals, a)
			continue
		}
		name := a
		val := ""
		hasEq := false
		if eq := strings.IndexByte(a, '='); eq >= 0 {
			name = a[:eq]
			val = a[eq+1:]
			hasEq = true
		}
		if boolNames[name] {
			if hasEq {
				return out, fmt.Errorf("argument %s does not accept a value", name)
			}
			out.bools[name] = true
			continue
		}
		if valueNames[name] {
			if !hasEq {
				if i+1 >= len(args) {
					return out, fmt.Errorf("argument %s: expected one argument", name)
				}
				i++
				val = args[i]
			}
			out.values[name] = val
			continue
		}
		return out, fmt.Errorf("unrecognized arguments: %s", a)
	}
	return out, nil
}

func cmdInit(repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args,
		map[string]bool{"--policy": true, "--goal": true, "--completion": true},
		map[string]bool{"--force": true},
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	policy, ok := p.values["--policy"]
	goal, okG := p.values["--goal"]
	completion, okC := p.values["--completion"]
	if !ok || !okG || !okC {
		fmt.Fprintln(stderr, "error: init requires --policy, --goal, and --completion")
		return harnessExitUsage
	}
	if _, ok := validPolicies[policy]; !ok {
		fmt.Fprintf(stderr, "error: invalid policy %s\n", policy)
		return harnessExitUsage
	}
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	decisions := filepath.Join(runDir, decisionsFilename)
	if info, lerr := os.Lstat(decisions); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			_, _ = fmt.Fprintf(stderr, "error: decisions file must not be a symlink: %s\n", decisions)
			return harnessExitError
		}
		if !p.bools["--force"] {
			_, _ = fmt.Fprintf(stderr, "error: run already initialized at %s (pass --force to reinitialize)\n", decisions)
			return harnessExitError
		}
	} else if !os.IsNotExist(lerr) {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", lerr)
		return harnessExitError
	}
	goal, err = validateTSVField("goal", goal)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if strings.Contains(goal, ";") {
		_, _ = fmt.Fprintln(stderr, "error: field 'goal' must not contain ';'")
		return harnessExitUsage
	}
	if isInvalidInitValue(goal) {
		_, _ = fmt.Fprintf(stderr, "error: field 'goal' must not be empty, placeholder, or punctuation-only (%q)\n", goal)
		return harnessExitUsage
	}
	completion, err = validateTSVField("completion", completion)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if isInvalidInitValue(completion) {
		_, _ = fmt.Fprintf(stderr, "error: field 'completion' must not be empty, placeholder, or punctuation-only (%q)\n", completion)
		return harnessExitUsage
	}
	if err := os.MkdirAll(runDir, fsperm.Dir); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	for _, sub := range []string{"packets", "handoffs", "verify", "evidence"} {
		subDir := filepath.Join(runDir, sub)
		if info, lerr := os.Lstat(subDir); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			_, _ = fmt.Fprintf(stderr, "error: run subdirectory must not be a symlink: %s\n", subDir)
			return harnessExitError
		}
		if err := os.MkdirAll(subDir, fsperm.Dir); err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
	}
	header := strings.Join(tsvColumns, "\t") + "\n"
	if err := writeFileInDirRoot(runDir, decisionsFilename, []byte(header)); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	rel, err := filepath.Rel(resolveExisting(repo), decisions)
	if err != nil {
		rel = decisions
	}
	rel = filepath.ToSlash(rel)
	if _, err := appendDecision(runDir, "init", "policy="+policy+"; goal="+goal+"; completion="+completion, "LOOP-03 run initialization: record policy and completion criteria", rel, "info"); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	_, _ = fmt.Fprintf(stdout, "initialized harness run at %s\n", runDir)
	return harnessExitOK
}

func cmdLog(repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args,
		map[string]bool{"--phase": true, "--decision": true, "--why": true, "--evidence": true, "--result": true},
		nil,
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	phase, ok1 := p.values["--phase"]
	decision, ok2 := p.values["--decision"]
	why, ok3 := p.values["--why"]
	evidence, ok4 := p.values["--evidence"]
	result, ok5 := p.values["--result"]
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
		fmt.Fprintln(stderr, "error: log requires --phase, --decision, --why, --evidence, and --result")
		return harnessExitUsage
	}
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	path, err := appendDecision(runDir, phase, decision, why, evidence, result)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	fmt.Fprintf(stdout, "logged decision to %s\n", path)
	return harnessExitOK
}

func cmdValidate(repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args,
		map[string]bool{"--decisions-file": true, "--format": true},
		nil,
	)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		_, _ = fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		_, _ = fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	format := "text"
	if f, ok := p.values["--format"]; ok {
		if f != "text" && f != "json" {
			_, _ = fmt.Fprintf(stderr, "error: argument --format: invalid choice: '%s' (choose from 'text', 'json')\n", f)
			return harnessExitUsage
		}
		format = f
	}
	decisionsPath := p.values["--decisions-file"]
	if strings.TrimSpace(decisionsPath) == "" {
		runDir, err := RunDirForBranch(repo, branch)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitUsage
		}
		decisionsPath = filepath.Join(runDir, decisionsFilename)
	}
	rowCount, findings, err := ValidateDecisionsFile(decisionsPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: unable to read decisions file %s: %v\n", decisionsPath, err)
		return harnessExitUsage
	}
	valid := len(findings) == 0
	if format == "json" {
		outFindings := findings
		if outFindings == nil {
			outFindings = []DecisionFinding{}
		}
		payload := map[string]any{
			"valid":    valid,
			"path":     decisionsPath,
			"rows":     rowCount,
			"findings": outFindings,
		}
		enc, encErr := json.MarshalIndent(payload, "", "  ")
		if encErr != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", encErr)
			return harnessExitError
		}
		_, _ = fmt.Fprintln(stdout, string(enc))
		if valid {
			return harnessExitOK
		}
		return harnessExitError
	}
	if valid {
		_, _ = fmt.Fprintf(stdout, "OK: decisions.tsv valid (%d row(s)) -> %s\n", rowCount, decisionsPath)
		return harnessExitOK
	}
	for _, f := range findings {
		_, _ = fmt.Fprintf(stderr, "ERROR [%s] line %d (%s): %s\n", f.Code, f.Line, f.Column, f.Message)
	}
	_, _ = fmt.Fprintf(stderr, "INVALID: %d finding(s) in %s\n", len(findings), decisionsPath)
	return harnessExitError
}

func clampParallelism(n int) int {
	if n < parallelismMin {
		return parallelismMin
	}
	if n > parallelismMax {
		return parallelismMax
	}
	return n
}

func lastRecordedParallelism(rows []map[string]string) (int, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i]["phase"] != "parallelism" {
			continue
		}
		dec := rows[i]["decision"]
		if m := parallelismArrowRE.FindStringSubmatch(dec); len(m) >= 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= parallelismMin {
				return clampParallelism(n), true
			}
		}
		if m := parallelismEqRE.FindStringSubmatch(dec); len(m) >= 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n >= parallelismMin {
				return clampParallelism(n), true
			}
		}
	}
	return 0, false
}

func outcomesSinceLastParallelism(rows []map[string]string) []string {
	start := 0
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i]["phase"] == "parallelism" {
			start = i + 1
			break
		}
	}
	outcomes := make([]string, 0, len(rows)-start)
	for _, row := range rows[start:] {
		outcomes = append(outcomes, row["result"])
	}
	return outcomes
}

func cmdParallelism(repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args,
		map[string]bool{"--current": true, "--base-parallelism": true, "--format": true},
		map[string]bool{"--apply": true, "--record-hold": true},
	)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		_, _ = fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		_, _ = fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	format := "text"
	if f, ok := p.values["--format"]; ok {
		if f != "text" && f != "json" {
			_, _ = fmt.Fprintf(stderr, "error: argument --format: invalid choice: '%s' (choose from 'text', 'json')\n", f)
			return harnessExitUsage
		}
		format = f
	}
	base := parallelismBaseDefault
	if raw, ok := p.values["--base-parallelism"]; ok {
		n, convErr := strconv.Atoi(strings.TrimSpace(raw))
		if convErr != nil || n < parallelismMin || n > parallelismMax {
			_, _ = fmt.Fprintf(stderr, "error: invalid --base-parallelism: %s (must be %d..%d)\n", raw, parallelismMin, parallelismMax)
			return harnessExitUsage
		}
		base = clampParallelism(n)
	}
	hasExplicitCurrent := false
	explicitCurrent := 0
	if raw, ok := p.values["--current"]; ok {
		n, convErr := strconv.Atoi(strings.TrimSpace(raw))
		if convErr != nil || n < parallelismMin || n > parallelismMax {
			_, _ = fmt.Fprintf(stderr, "error: invalid --current: %s (must be %d..%d)\n", raw, parallelismMin, parallelismMax)
			return harnessExitUsage
		}
		explicitCurrent = clampParallelism(n)
		hasExplicitCurrent = true
	}
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	rows := readDecisions(runDir)
	effectiveCurrent := clampParallelism(base)
	if hasExplicitCurrent {
		effectiveCurrent = explicitCurrent
	} else if recorded, ok := lastRecordedParallelism(rows); ok {
		effectiveCurrent = recorded
	}
	outcomes := outcomesSinceLastParallelism(rows)
	par := ComputeRecommendedParallelism(outcomes, effectiveCurrent)
	changed := par.Recommended != effectiveCurrent
	actualDelta := par.Recommended - effectiveCurrent
	updatedAt := utcNow()

	shouldRecord := (p.bools["--apply"] && changed) || (p.bools["--record-hold"] && !changed)
	statePath := filepath.Join(runDir, parallelismFilename)
	decisionsPath := filepath.Join(runDir, decisionsFilename)
	payload := map[string]any{
		"current":     effectiveCurrent,
		"recommended": par.Recommended,
		"delta":       actualDelta,
		"window_size": par.WindowSize,
		"counts":      par.Counts,
		"reason":      par.Reason,
		"updated_at":  updatedAt,
		"changed":     changed,
	}
	if shouldRecord {
		for _, target := range []string{decisionsPath, statePath} {
			if info, lerr := os.Lstat(target); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
				_, _ = fmt.Fprintf(stderr, "error: target file must not be a symlink: %s\n", target)
				return harnessExitError
			} else if lerr != nil && !os.IsNotExist(lerr) {
				_, _ = fmt.Fprintf(stderr, "error: %v\n", lerr)
				return harnessExitError
			}
		}
		if err := os.MkdirAll(runDir, fsperm.Dir); err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
		rel, relErr := filepath.Rel(resolveExisting(repo), decisionsPath)
		if relErr != nil || rel == "" || strings.HasPrefix(rel, "..") {
			rel = decisionsPath
		}
		rel = filepath.ToSlash(rel)
		decisionText := fmt.Sprintf("parallelism %d -> %d", effectiveCurrent, par.Recommended)
		if _, err := appendDecision(runDir, "parallelism", decisionText, par.Reason, rel, "info"); err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
		encState, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
		if err := writeFileInDirRoot(runDir, parallelismFilename, append(encState, '\n')); err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
	}
	if format == "json" {
		enc, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
		_, _ = fmt.Fprintln(stdout, string(enc))
		return harnessExitOK
	}
	_, _ = fmt.Fprintf(stdout,
		"Parallelism (branch=%s): current=%d recommended=%d delta=%+d changed=%t recorded=%t\n"+
			"  window_size : %d (adopted=%d, reverted=%d, mismatch=%d, cancelled=%d)\n"+
			"  reason      : %s\n",
		filepath.Base(runDir),
		effectiveCurrent,
		par.Recommended,
		actualDelta,
		changed,
		shouldRecord,
		par.WindowSize,
		par.Counts["adopted"],
		par.Counts["reverted"],
		par.Counts["mismatch"],
		par.Counts["cancelled"],
		par.Reason,
	)
	if shouldRecord {
		_, _ = fmt.Fprintf(stdout, "  state       : %s\n", statePath)
	}
	return harnessExitOK
}

func cmdDeactivate(repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args, nil, nil)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		fmt.Fprintf(stdout, "no active packet to deactivate\n")
		return harnessExitOK
	}
	state := filepath.Join(runDir, activePacketFilename)
	raw, err := os.ReadFile(state)
	if err != nil {
		fmt.Fprintf(stdout, "no active packet to deactivate in %s\n", runDir)
		return harnessExitOK
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		data = map[string]any{}
	}
	data["active"] = false
	data["deactivated_at"] = utcNow()
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return harnessExitError
	}
	if err := os.WriteFile(state, append(encoded, '\n'), fsperm.File); err != nil {
		return harnessExitError
	}
	fmt.Fprintf(stdout, "deactivated active packet in %s\n", runDir)
	return harnessExitOK
}

func listRegularFileNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{}
	}
	names := []string{}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, ent.Name())); err == nil && info.Mode().IsRegular() {
			names = append(names, ent.Name())
		}
	}
	sort.Strings(names)
	return names
}

func summarizeRunDir(runDir string, baseParallelism int) map[string]any {
	rows := readDecisions(runDir)
	effectiveBase := clampParallelism(baseParallelism)
	if recorded, ok := lastRecordedParallelism(rows); ok {
		effectiveBase = recorded
	}
	outcomes := outcomesSinceLastParallelism(rows)
	par := ComputeRecommendedParallelism(outcomes, effectiveBase)

	var activePacket any
	activeFile := filepath.Join(runDir, activePacketFilename)
	if info, err := os.Stat(activeFile); err == nil && info.Mode().IsRegular() {
		raw, err := os.ReadFile(activeFile)
		if err != nil {
			activePacket = map[string]any{"active": false, "error": "malformed active-packet.json"}
		} else {
			var loaded map[string]any
			if err := json.Unmarshal(raw, &loaded); err != nil || loaded == nil {
				activePacket = map[string]any{"active": false, "error": "malformed active-packet.json"}
			} else {
				activePacket = loaded
			}
		}
	}

	subagentsCount := 0
	subagentsFile := filepath.Join(runDir, subagentsFilename)
	if raw, err := os.ReadFile(subagentsFile); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(line) != "" {
				subagentsCount++
			}
		}
	}

	sanitized := filepath.Base(runDir)
	return map[string]any{
		"branch":           sanitized,
		"sanitized_branch": sanitized,
		"path":             runDir,
		"decisions_count":  len(rows),
		"active_packet":    activePacket,
		"packets":          listRegularFileNames(filepath.Join(runDir, "packets")),
		"handoffs":         listRegularFileNames(filepath.Join(runDir, "handoffs")),
		"verify":           listRegularFileNames(filepath.Join(runDir, "verify")),
		"evidence":         listRegularFileNames(filepath.Join(runDir, "evidence")),
		"subagents_count":  subagentsCount,
		"parallelism": map[string]any{
			"base":        par.Base,
			"delta":       par.Delta,
			"recommended": par.Recommended,
			"window_size": par.WindowSize,
			"counts":      par.Counts,
			"reason":      par.Reason,
		},
	}
}

func cmdStatus(repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args,
		map[string]bool{"--format": true, "--base-parallelism": true},
		nil,
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	format := "text"
	if f, ok := p.values["--format"]; ok {
		if f != "text" && f != "json" {
			fmt.Fprintf(stderr, "error: argument --format: invalid choice: '%s' (choose from 'text', 'json')\n", f)
			return harnessExitUsage
		}
		format = f
	}
	base := parallelismBaseDefault
	if raw, ok := p.values["--base-parallelism"]; ok {
		n, convErr := strconv.Atoi(strings.TrimSpace(raw))
		if convErr != nil || n < parallelismMin || n > parallelismMax {
			_, _ = fmt.Fprintf(stderr, "error: invalid --base-parallelism: %s (must be %d..%d)\n", raw, parallelismMin, parallelismMax)
			return harnessExitUsage
		}
		base = n
	}
	currentDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	runsBase := filepath.Join(repo, ".harness", "runs")
	summaries := []map[string]any{}
	if entries, err := os.ReadDir(runsBase); err == nil {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, ent := range entries {
			if ent.IsDir() {
				summaries = append(summaries, summarizeRunDir(filepath.Join(runsBase, ent.Name()), base))
			}
		}
	}
	currentSummary := summarizeRunDir(currentDir, base)
	payload := map[string]any{
		"repo_root":      repo,
		"current_branch": ResolveGitBranch(repo, branch),
		"current_run":    currentSummary,
		"runs":           summaries,
	}
	if format == "json" {
		enc, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return harnessExitError
		}
		fmt.Fprintln(stdout, string(enc))
		return harnessExitOK
	}
	par := currentSummary["parallelism"].(map[string]any)
	pktLabel := "none"
	if pkt, ok := currentSummary["active_packet"].(map[string]any); ok && pkt["active"] == true {
		pktLabel = fmt.Sprintf("%v (active)", pkt["packet_id"])
	}
	packets := currentSummary["packets"].([]string)
	handoffs := currentSummary["handoffs"].([]string)
	fmt.Fprintf(stdout,
		"Harness Run Status (branch=%s)\n"+
			"  active_packet : %s\n"+
			"  decisions     : %d\n"+
			"  packets       : %d\n"+
			"  handoffs      : %d\n"+
			"  subagents     : %d\n"+
			"  parallelism   : %d (base=%d, delta=%+d; %s)\n"+
			"  total_runs    : %d\n",
		currentSummary["branch"],
		pktLabel,
		currentSummary["decisions_count"],
		len(packets),
		len(handoffs),
		currentSummary["subagents_count"],
		par["recommended"],
		par["base"],
		par["delta"],
		par["reason"],
		len(summaries),
	)
	return harnessExitOK
}

func cmdSubagentStop(ctx context.Context, repo, branch string, args []string, stdin io.Reader, stderr io.Writer) int {
	p, err := parseSubFlags(args, nil, nil)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		return harnessExitOK
	}
	if len(p.positionals) > 0 {
		fmt.Fprintf(stderr, "error: unrecognized arguments: %s\n", strings.Join(p.positionals, " "))
		return harnessExitUsage
	}
	if stdin == nil {
		return harnessExitOK
	}
	raw, err := io.ReadAll(stdin)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return harnessExitOK
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return harnessExitOK
	}
	last, _ := payload["last_assistant_message"].(string)
	if len(last) > maxAssistantMsgChars {
		last = last[:maxAssistantMsgChars] + "...(truncated)"
	}
	transcriptPath := strings.TrimSpace(stringOr(payload["agent_transcript_path"], ""))
	cwd := strings.TrimSpace(stringOr(payload["cwd"], ""))
	record := map[string]any{
		"ts":                     utcNow(),
		"hook_event_name":        stringOr(payload["hook_event_name"], "SubagentStop"),
		"session_id":             stringOr(payload["session_id"], ""),
		"agent_id":               stringOr(payload["agent_id"], ""),
		"subagent_type":          firstString(payload["subagent_type"], payload["agent_type"]),
		"agent_transcript_path":  transcriptPath,
		"cwd":                    cwd,
		"last_assistant_message": last,
	}
	telemetryRC := appendSubagentRecord(repo, branch, record)

	if transcriptPath == "" || !transcriptHasEditToolUse(transcriptPath) {
		return telemetryRC
	}
	targetDir := cwd
	if targetDir == "" {
		targetDir = repo
	}
	stopHookActive, _ := payload["stop_hook_active"].(bool)
	if gateRC := runLintChangedGate(ctx, targetDir, true, stopHookActive, stderr); gateRC != 0 {
		return gateRC
	}
	return telemetryRC
}

var subagentEditToolNames = map[string]struct{}{
	"Edit":         {},
	"Write":        {},
	"NotebookEdit": {},
}

func transcriptHasEditToolUse(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()

	reader := bufio.NewReader(f)
	for {
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var evt map[string]any
			if json.Unmarshal(trimmed, &evt) == nil && eventHasEditToolUse(evt) {
				return true
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			break
		}
	}
	return false
}

func eventHasEditToolUse(evt map[string]any) bool {
	if evt == nil {
		return false
	}
	outerType := strings.ToLower(strings.TrimSpace(stringOr(evt["type"], "")))
	if outerType == "user" || outerType == "system" || outerType == "tool_result" {
		return false
	}
	role := strings.ToLower(strings.TrimSpace(stringOr(evt["role"], "")))
	if role == "user" || role == "system" {
		return false
	}
	if outerType == "tool_use" && isSubagentEditToolName(stringOr(evt["name"], "")) {
		return true
	}
	if contentHasEditToolUse(evt["content"]) {
		return true
	}
	if msg, ok := evt["message"].(map[string]any); ok {
		msgRole := strings.ToLower(strings.TrimSpace(stringOr(msg["role"], "")))
		if msgRole != "user" && msgRole != "system" && contentHasEditToolUse(msg["content"]) {
			return true
		}
	}
	return false
}

func contentHasEditToolUse(raw any) bool {
	items, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if strings.ToLower(strings.TrimSpace(stringOr(obj["type"], ""))) == "tool_use" && isSubagentEditToolName(stringOr(obj["name"], "")) {
			return true
		}
	}
	return false
}

func isSubagentEditToolName(name string) bool {
	_, ok := subagentEditToolNames[strings.TrimSpace(name)]
	return ok
}

func appendSubagentRecord(repo, branch string, record map[string]any) int {
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		return harnessExitError
	}
	if err := os.MkdirAll(runDir, fsperm.Dir); err != nil {
		return harnessExitError
	}
	f, err := os.OpenFile(filepath.Join(runDir, subagentsFilename), os.O_CREATE|os.O_APPEND|os.O_WRONLY, fsperm.File)
	if err != nil {
		return harnessExitError
	}
	defer f.Close()
	enc, _ := json.Marshal(record)
	_, _ = f.Write(append(enc, '\n'))
	return harnessExitOK
}

func stringOr(v any, fallback string) string {
	s, ok := v.(string)
	if !ok {
		return fallback
	}
	return s
}

func firstString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func cmdActivate(ctx context.Context, repo, branch string, args []string, stdout, stderr io.Writer) int {
	p, err := parseSubFlags(args, nil, nil)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) != 1 {
		fmt.Fprintln(stderr, "error: activate-packet requires a packet path")
		return harnessExitUsage
	}
	src := p.positionals[0]
	info, err := os.Stat(src)
	if err != nil || !info.Mode().IsRegular() {
		fmt.Fprintf(stderr, "error: packet file not found: %s\n", src)
		return harnessExitUsage
	}
	data, issues, rc, errText := validatePacketInProcess(ctx, src)
	if errText != "" && rc != harnessExitOK && data == nil {
		fmt.Fprint(stderr, errText)
		return rc
	}
	if len(issues) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "error: packet %s failed validation (%d issue(s)):\n", src, len(issues))
		for _, issue := range issues {
			fmt.Fprintf(&b, "  [%s] %s: %s\n", issue.code, issue.path, issue.message)
		}
		fmt.Fprint(stderr, b.String())
		return harnessExitError
	}
	if data == nil {
		fmt.Fprintf(stderr, "error: failed to parse packet %s\n", src)
		return harnessExitUsage
	}
	packetID, _ := data["packet_id"].(string)
	if !packetIDRE.MatchString(packetID) {
		fmt.Fprintf(stderr, "error: failed to extract packet_id from %s: invalid or missing packet_id: %#v\n", src, data["packet_id"])
		return harnessExitUsage
	}
	scope, _ := data["scope"].(map[string]any)
	if scope == nil {
		fmt.Fprintln(stderr, "error: packet missing 'scope' mapping")
		return harnessExitUsage
	}
	allowed, okAllowed := strictStringList(scope["allowed_paths"], false, true, true)
	if !okAllowed {
		fmt.Fprintln(stderr, "error: packet scope.allowed_paths must be a non-empty list of strings")
		return harnessExitUsage
	}
	forbidden, okForbidden := strictStringList(scope["forbidden_paths"], true, false, false)
	if !okForbidden {
		fmt.Fprintln(stderr, "error: packet scope.forbidden_paths must be a list of strings")
		return harnessExitUsage
	}
	execPolicy, _ := data["execution_policy"].(map[string]any)
	if execPolicy == nil {
		execPolicy = map[string]any{}
	}
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	packets := filepath.Join(runDir, "packets")
	if err := os.MkdirAll(packets, fsperm.Dir); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	dest := filepath.Join(packets, packetID+".md")
	raw, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	if err := os.WriteFile(dest, raw, fsperm.File); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	rel, _ := filepath.Rel(resolveExisting(repo), dest)
	rel = filepath.ToSlash(rel)
	state := map[string]any{
		"active":                      true,
		"packet_id":                   packetID,
		"packet_file":                 rel,
		"activated_at":                utcNow(),
		"allowed_paths":               allowed,
		"forbidden_paths":             forbidden,
		"allow_generated_code_edits":  scope["allow_generated_code_edits"] == true,
		"forbid_repo_wide_test_build": boolOr(execPolicy["forbid_repo_wide_test_build"], true),
		"foreground_only":             boolOr(execPolicy["foreground_only"], true),
	}
	encoded, _ := json.MarshalIndent(state, "", "  ")
	statePath := filepath.Join(runDir, activePacketFilename)
	if err := os.WriteFile(statePath, append(encoded, '\n'), fsperm.File); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	if _, err := appendDecision(runDir, "dispatch", "activate packet "+packetID, fmt.Sprintf("dispatch bounded task packet (allowed_paths=%d)", len(allowed)), rel, "info"); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	fmt.Fprintf(stdout, "activated packet %s -> %s\n", packetID, statePath)
	return harnessExitOK
}

func boolOr(v any, fallback bool) bool {
	b, ok := v.(bool)
	if !ok {
		return fallback
	}
	return b
}

type packetIssue struct {
	code, path, message string
}

func validatePacketInProcess(ctx context.Context, src string) (map[string]any, []packetIssue, int, string) {
	if ctx == nil {
		ctx = context.Background()
	}
	doc, err := packet.LoadDocument(src)
	if err != nil {
		return nil, nil, harnessExitUsage, fmt.Sprintf("error: failed to parse packet %s: %v\n", src, err)
	}
	var outBuf, errBuf bytes.Buffer
	rc := packet.Run(ctx, []string{"validate-packet", "--format", "json", src}, &outBuf, &errBuf)
	if rc == harnessExitOK {
		return doc.Data, nil, harnessExitOK, ""
	}
	var parsed struct {
		Errors []struct {
			Code    string `json:"code"`
			Path    string `json:"path"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(outBuf.Bytes(), &parsed); err != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, nil, harnessExitUsage, fmt.Sprintf("error: failed to validate packet %s: %s\n", src, detail)
	}
	issues := make([]packetIssue, 0, len(parsed.Errors))
	for _, item := range parsed.Errors {
		issues = append(issues, packetIssue{code: item.Code, path: item.Path, message: item.Message})
	}
	if len(issues) == 1 && issues[0].code == "PARSE_ERROR" {
		return nil, nil, harnessExitUsage, fmt.Sprintf("error: failed to parse packet %s: %s\n", src, issues[0].message)
	}
	return doc.Data, issues, harnessExitError, ""
}

func cmdHandoff(ctx context.Context, repo, branch string, args []string, stdout, stderr io.Writer) int {
	_ = ctx
	p, err := parseSubFlags(args,
		map[string]bool{"--result": true, "--why": true},
		nil,
	)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	if p.help {
		fmt.Fprint(stdout, harnessUsage())
		return harnessExitOK
	}
	if len(p.positionals) != 1 {
		fmt.Fprintln(stderr, "error: record-handoff requires a handoff path")
		return harnessExitUsage
	}
	path := p.positionals[0]
	result := p.values["--result"]
	why := p.values["--why"]
	if _, ok := terminalResults[result]; !ok {
		fmt.Fprintf(stderr, "error: invalid result %s\n", result)
		return harnessExitUsage
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		fmt.Fprintf(stderr, "error: handoff file not found: %s\n", path)
		return harnessExitUsage
	}
	doc, err := packet.LoadDocument(path)
	if err != nil || doc == nil || doc.Data == nil {
		msg := "invalid document"
		if err != nil {
			msg = err.Error()
		}
		fmt.Fprintf(stderr, "error: failed to parse handoff %s: %s\n", path, msg)
		return harnessExitUsage
	}
	packetID, _ := doc.Data["packet_id"].(string)
	if !packetIDRE.MatchString(packetID) {
		fmt.Fprintf(stderr, "error: failed to parse handoff %s: invalid or missing packet_id\n", path)
		return harnessExitUsage
	}
	runDir, err := RunDirForBranch(repo, branch)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	if err := os.MkdirAll(filepath.Join(runDir, "handoffs"), fsperm.Dir); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".md" && ext != ".json" {
		ext = ".md"
	}
	dest := filepath.Join(runDir, "handoffs", packetID+ext)
	raw, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	if err := os.WriteFile(dest, raw, fsperm.File); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitError
	}
	_ = deactivateQuiet(runDir)
	rel, _ := filepath.Rel(resolveExisting(repo), dest)
	rel = filepath.ToSlash(rel)
	if why == "" {
		why = "recorded handoff outcome for " + packetID
	}
	if _, err := appendDecision(runDir, "handoff", "handoff "+packetID+": "+result, why, rel, result); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return harnessExitUsage
	}
	fmt.Fprintf(stdout, "recorded handoff %s (%s) -> %s\n", packetID, result, dest)
	return harnessExitOK
}

func deactivateQuiet(runDir string) bool {
	state := filepath.Join(runDir, activePacketFilename)
	raw, err := os.ReadFile(state)
	if err != nil {
		return false
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		data = map[string]any{}
	}
	data["active"] = false
	data["deactivated_at"] = utcNow()
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return false
	}
	return os.WriteFile(state, append(encoded, '\n'), fsperm.File) == nil
}
