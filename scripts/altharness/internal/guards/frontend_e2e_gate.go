package guards

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"alt/scripts/altharness/internal/frontende2e"
)

// Test seam for frontend E2E commit-gate verification in exec.go and agy.go.
var frontendE2ECommitGateFn = defaultFrontendE2ECommitGate

func defaultFrontendE2ECommitGate(ctx context.Context, repoRoot string, includeUnstaged bool) frontende2e.VerifyResult {
	return frontende2e.VerifyGitCommitGate(ctx, repoRoot, includeUnstaged)
}

type gitCommitCheck struct {
	isCommit        bool
	includeUnstaged bool
	targetDir       string
}

// CheckGitCommitCommand detects whether a shell command invokes `git commit`
// (excluding read-only `--dry-run`, `-h`, `--help`), whether unstaged files
// will be included (`-a`/`--all` or a preceding `git add` in the same command),
// and any explicit `git -C <dir>` target directory.
func CheckGitCommitCommand(command string, depth int) (gitCommitCheck, error) {
	if depth > execMaxRecursion {
		return gitCommitCheck{}, fmt.Errorf("command nesting exceeded maximum recursion depth")
	}
	if strings.TrimSpace(command) == "" {
		return gitCommitCheck{}, nil
	}
	var out gitCommitCheck
	sawGitAdd := false
	for _, seg := range splitShellSegments(command) {
		segAdd, segCommit, err := checkGitCommitSegment(seg, depth)
		if err != nil {
			return gitCommitCheck{}, err
		}
		if segAdd {
			sawGitAdd = true
		}
		if segCommit.isCommit {
			out.isCommit = true
			if segCommit.includeUnstaged || sawGitAdd {
				out.includeUnstaged = true
			}
			if segCommit.targetDir != "" {
				out.targetDir = segCommit.targetDir
			}
		}
	}
	for _, sub := range extractSubstitutions(command) {
		subRes, err := CheckGitCommitCommand(sub, depth+1)
		if err != nil {
			return gitCommitCheck{}, err
		}
		if subRes.isCommit {
			out.isCommit = true
			if subRes.includeUnstaged || sawGitAdd {
				out.includeUnstaged = true
			}
			if subRes.targetDir != "" {
				out.targetDir = subRes.targetDir
			}
		}
	}
	return out, nil
}

// CheckGitCommitArgv detects `git commit` in argv form.
func CheckGitCommitArgv(argv []string) (gitCommitCheck, error) {
	if len(argv) == 0 {
		return gitCommitCheck{}, nil
	}
	tokens := make([]Token, len(argv))
	for i, part := range argv {
		tokens[i] = Token{Text: part, Quoted: false}
	}
	_, res, err := checkGitCommitSegment(tokens, 0)
	return res, err
}

func checkGitCommitSegment(seg []Token, depth int) (bool, gitCommitCheck, error) {
	remaining, _, _, extra := unwrapCommandPrefix(seg)
	var out gitCommitCheck
	sawAdd := false
	for _, script := range extra {
		subRes, err := CheckGitCommitCommand(script, depth+1)
		if err != nil {
			return false, gitCommitCheck{}, err
		}
		if subRes.isCommit {
			out.isCommit = true
			out.includeUnstaged = out.includeUnstaged || subRes.includeUnstaged
			if subRes.targetDir != "" {
				out.targetDir = subRes.targetDir
			}
		}
	}
	if len(remaining) == 0 {
		return sawAdd, out, nil
	}
	cmd := make([]string, len(remaining))
	for i, t := range remaining {
		cmd[i] = t.Text
	}
	if baseName(cmd[0]) == "git" {
		isAdd, res := inspectGitCommitArgs(cmd[1:])
		if isAdd {
			sawAdd = true
		}
		if res.isCommit {
			out.isCommit = true
			out.includeUnstaged = out.includeUnstaged || res.includeUnstaged
			if res.targetDir != "" {
				out.targetDir = res.targetDir
			}
		}
	}
	for _, nestedScript := range extractNestedScripts(remaining) {
		subRes, err := CheckGitCommitCommand(nestedScript, depth+1)
		if err != nil {
			return false, gitCommitCheck{}, err
		}
		if subRes.isCommit {
			out.isCommit = true
			out.includeUnstaged = out.includeUnstaged || subRes.includeUnstaged
			if subRes.targetDir != "" {
				out.targetDir = subRes.targetDir
			}
		}
	}
	return sawAdd, out, nil
}

func inspectGitCommitArgs(args []string) (bool, gitCommitCheck) {
	i := 0
	targetDir := ""
	for i < len(args) {
		tok := args[i]
		if tok == "--" {
			i++
			break
		}
		if tok == "-C" && i+1 < len(args) {
			targetDir = args[i+1]
			i += 2
			continue
		}
		if strings.HasPrefix(tok, "-C") && len(tok) > 2 {
			targetDir = tok[2:]
			i++
			continue
		}
		if _, ok := gitValueFlags[tok]; ok {
			i += 2
			continue
		}
		attached := false
		for _, pfx := range gitAttachedFlags {
			if strings.HasPrefix(tok, pfx) && len(tok) > len(pfx) {
				attached = true
				break
			}
		}
		if attached || strings.HasPrefix(tok, "-") {
			i++
			continue
		}
		break
	}
	if i >= len(args) {
		return false, gitCommitCheck{}
	}
	sub := args[i]
	rest := args[i+1:]
	if sub == "add" {
		return true, gitCommitCheck{targetDir: targetDir}
	}
	if sub != "commit" {
		return false, gitCommitCheck{}
	}
	includeUnstaged := false
	for _, a := range rest {
		if a == "--" {
			break
		}
		if a == "--dry-run" || a == "--help" || a == "-h" {
			return false, gitCommitCheck{}
		}
		if a == "-a" || a == "--all" {
			includeUnstaged = true
			continue
		}
		// Combined short flags like `-am`, `-as`, `-av` (but not `--...`).
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && len(a) > 2 {
			if strings.ContainsRune(a[1:], 'a') {
				includeUnstaged = true
			}
		}
	}
	return false, gitCommitCheck{
		isCommit:        true,
		includeUnstaged: includeUnstaged,
		targetDir:       targetDir,
	}
}

func evaluateFrontendE2ECommitGate(ctx context.Context, cmdStr string, cmdList []string, cwd, repoRoot string) string {
	if os.Getenv("ALT_FRONTEND_E2E_GATE") == "disabled" {
		return ""
	}
	var chk gitCommitCheck
	var err error
	if cmdList != nil {
		chk, err = CheckGitCommitArgv(cmdList)
	} else {
		chk, err = CheckGitCommitCommand(cmdStr, 0)
	}
	if err != nil {
		return fmt.Sprintf("BLOCKED [%s]: failed to analyze git commit command (%v).\n", frontende2e.SignalUnverified, err)
	}
	if !chk.isCommit {
		return ""
	}
	targetRepo := repoRoot
	if chk.targetDir != "" {
		dir := chk.targetDir
		if !filepath.IsAbs(dir) && cwd != "" {
			dir = filepath.Join(cwd, dir)
		}
		targetRepo = ResolveRepoRoot("", dir)
	}
	vr := frontendE2ECommitGateFn(ctx, targetRepo, chk.includeUnstaged)
	if vr.OK {
		return ""
	}
	return frontende2e.FormatGateBlockMessage(vr)
}
