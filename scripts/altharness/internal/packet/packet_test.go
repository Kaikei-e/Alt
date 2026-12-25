package packet

import (
	"alt/scripts/altharness/internal/fsperm"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatalf("abs %s: %v", path, err)
	}
	root, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		t.Fatalf("open root %s: %v", filepath.Dir(abs), err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(filepath.Base(abs))
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func TestCheckTemplates(t *testing.T) {
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	code := Run(ctx, []string{"check-templates"}, &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("check-templates exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "OK:") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "task-packet.md.tmpl") || !strings.Contains(stdout.String(), "task-handoff.md.tmpl") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestUnmeasuredPacketRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packet.json")
	body := `{
  "packet_version": "1.0",
  "packet_id": "UNMEAS-1",
  "base_commit": "0123456",
  "scope": {
    "target": "scripts",
    "allowed_paths": ["scripts/agent-harness/**"],
    "max_files": 10,
    "max_functions": 3,
    "allowed_rules": ["S101"],
    "stop_condition": "stop when the rule is fixed"
  },
  "execution_policy": {
    "foreground_only": true,
    "forbid_repo_wide_test_build": true,
    "forbid_bulk_autofix": true,
    "verification_command": "./scripts/lint/run.sh scripts",
    "max_command_budget_s": 180
  },
  "handoff_requirements": {
    "require_modified_files_and_lines": true,
    "require_runtime_behavior_impact": true,
    "require_change_rationale": true
  }
}`
	if err := os.WriteFile(path, []byte(body), fsperm.File); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"validate-packet", path}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "UNMEASURED_VERIFICATION_COMMAND") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestBackgroundTestCommandRejected(t *testing.T) {
	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"verify-sequence",
		"--base-commit", "HEAD",
		"--test-command", "echo hi &",
		"--repo-root", dir,
	}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "FORBIDDEN_BACKGROUND_EXECUTION") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func TestBulkAutofixRejected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packet.json")
	body := strings.Replace(unmeasuredPacket, "./scripts/lint/run.sh scripts", "golangci-lint run --fix", 1)
	body = strings.Replace(body, `"packet_id": "UNMEAS-1"`, `"packet_id": "AUTOFIX-1"`, 1)
	if err := os.WriteFile(path, []byte(body), fsperm.File); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"validate-packet", path}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "FORBIDDEN_AUTOFIX_COMMAND") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

const unmeasuredPacket = `{
  "packet_version": "1.0",
  "packet_id": "UNMEAS-1",
  "base_commit": "0123456",
  "scope": {
    "target": "scripts",
    "allowed_paths": ["scripts/agent-harness/**"],
    "max_files": 10,
    "max_functions": 3,
    "allowed_rules": ["S101"],
    "stop_condition": "stop when the rule is fixed"
  },
  "execution_policy": {
    "foreground_only": true,
    "forbid_repo_wide_test_build": true,
    "forbid_bulk_autofix": true,
    "verification_command": "./scripts/lint/run.sh scripts",
    "max_command_budget_s": 180
  },
  "handoff_requirements": {
    "require_modified_files_and_lines": true,
    "require_runtime_behavior_impact": true,
    "require_change_rationale": true
  }
}`

func TestPacketIDTraversalRejected(t *testing.T) {
	if _, ok := safeEvidencePath(t.TempDir(), "branch", "../../escaped_outside"); ok {
		t.Fatal("packet id with traversal was accepted")
	}
	runs := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(runs, "branch")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, ok := safeEvidencePath(runs, "branch", "SAFE-ID"); ok {
		t.Fatal("symlink runs component was accepted")
	}
	repo := initGitRepo(t)
	pkt := filepath.Join(repo, "evil-packet.json")
	ho := filepath.Join(repo, "evil-handoff.json")
	if err := os.WriteFile(pkt, []byte(strings.Replace(measuredPacket, "SPEC-04-SAMPLE", "../../escaped_outside", 1)), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ho, []byte(strings.Replace(handoffDoc, "SPEC-04-SAMPLE", "../../escaped_outside", 1)), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runsDir := filepath.Join(repo, "runs")
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"verify-handoff", ho,
		"--packet", pkt,
		"--repo-root", repo,
		"--base-commit", gitHead(t, repo),
		"--runs-dir", runsDir,
		"--no-rerun",
	}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "..", "escaped_outside.json")); err == nil {
		t.Fatal("wrote escaped_outside.json")
	}
	matches, _ := filepath.Glob(filepath.Join(runsDir, "**", "*.json"))
	if len(matches) != 0 {
		t.Fatalf("runs dir has json: %v", matches)
	}
	if strings.Contains(stderr.String(), "UNSAFE_EVIDENCE_PATH") || strings.Contains(stderr.String(), "SCHEMA_PATTERN") || strings.Contains(stderr.String(), "INVALID_PACKET_ID") {
		return
	}
	t.Fatalf("stderr missing traversal rejection: %s", stderr.String())
}

func TestContextCancelKillsChild(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "packet.json")
	body := strings.Replace(unmeasuredPacket, "./scripts/lint/run.sh scripts", "sleep 30", 1)
	if err := os.WriteFile(path, []byte(body), fsperm.File); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		done <- Run(ctx, []string{"measure", path, "--repo-root", dir}, &stdout, &stderr)
	}()
	time.Sleep(300 * time.Millisecond)
	cancel()
	select {
	case code := <-done:
		if code == exitOK {
			t.Fatal("cancelled measure returned 0")
		}
	case <-time.After(4 * time.Second):
		t.Fatal("context cancellation did not kill the child process")
	}
}

const measuredPacket = `{
  "packet_version": "1.0",
  "packet_id": "SPEC-04-SAMPLE",
  "base_commit": "0123456",
  "scope": {
    "target": "scripts",
    "allowed_paths": ["scripts/**"],
    "max_files": 10,
    "max_functions": 3,
    "allowed_rules": ["S101"],
    "stop_condition": "stop when the rule is fixed"
  },
  "execution_policy": {
    "foreground_only": true,
    "forbid_repo_wide_test_build": true,
    "forbid_bulk_autofix": true,
    "verification_command": "./scripts/lint/run.sh scripts",
    "max_command_budget_s": 180,
    "measured": {
      "duration_s": 1.25,
      "exit_code": 0,
      "at_commit": "0123456",
      "command_sha256": "19a6f68d9a7983303fca6f0c924c02aaabc34fea3a0a84ac28bbf7a6eaa889e9"
    }
  },
  "handoff_requirements": {
    "require_modified_files_and_lines": true,
    "require_runtime_behavior_impact": true,
    "require_change_rationale": true
  }
}`

const handoffDoc = `{
  "packet_id": "SPEC-04-SAMPLE",
  "status": "completed",
  "modified_files": [],
  "modified_functions_count": 0,
  "runtime_behavior_impact": {
    "has_change": false,
    "checked_dimensions": ["timeout"],
    "summary": "変更なし"
  },
  "rationale": "変更なし",
  "verification": {"command": "./scripts/lint/run.sh scripts", "exit_code": 0}
}`

func TestNonexistentCandidateTest(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "tests"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "tests", "test_real.py"), []byte("def test_real():\n    assert True\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ho := filepath.Join(dir, "handoff.json")
	body := `{
  "packet_id": "CAND-1",
  "status": "completed",
  "modified_files": [],
  "modified_functions_count": 0,
  "runtime_behavior_impact": {
    "has_change": true,
    "checked_dimensions": ["control_flow"],
    "summary": "intentional behavior change covered by a named test",
    "candidate_responses": [
      {"disposition": "intended", "test_name": "test_does_not_exist"}
    ]
  },
  "rationale": "the change is covered by the named test",
  "verification": {"command": "./scripts/lint/run.sh scripts", "exit_code": 0}
}`
	if err := os.WriteFile(ho, []byte(body), fsperm.File); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"validate-handoff", ho, "--repo-root", repo}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "NONEXISTENT_CANDIDATE_TEST") {
		t.Fatalf("stderr = %s", stderr.String())
	}
}

func initGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("hi\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	git("add", "README")
	git("commit", "-q", "-m", "init")
	return dir
}

func TestGoFunctionCountMasksCommentsAndReceivers(t *testing.T) {
	before := "package p\nfunc (s *Server) Foo() int { return 1 } // keep\n"
	afterComment := "package p\nfunc (s *Server) Foo() int { return 1 } // changed comment\n"
	n, err := countModifiedFunctionsInFile("p.go", before, afterComment)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("comment-only change counted %d functions", n)
	}
	afterBody := "package p\nfunc (s *Server) Foo() int { return 2 } // keep\n"
	n, err = countModifiedFunctionsInFile("p.go", before, afterBody)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("body change counted %d functions", n)
	}
	bodies := extractGoFuncBodies("package p\nfunc (s *Server) Foo() int { return 1 }\nfunc Foo() {}\n")
	if _, ok := bodies["(Server).Foo"]; !ok {
		t.Fatalf("receiver was not normalized: %#v", bodies)
	}
	if _, ok := bodies["Foo"]; !ok {
		t.Fatalf("plain func missing: %#v", bodies)
	}
	quoted := "package p\nfunc Foo() {\n\ts := \"func Bar() { return 1 }\"\n\treturn\n}\n"
	quotedAfter := "package p\nfunc Foo() {\n\ts := \"func Bar() { return 2 }\"\n\treturn\n}\n"
	n, err = countModifiedFunctionsInFile("p.go", quoted, quotedAfter)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("string change counted %d functions (want only Foo)", n)
	}
}

func gitHead(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestPythonFunctionCountRuffFormatInvariance(t *testing.T) {
	before := `def greet(name: str, items: list[str]) -> str:
    msg = 'hello ' + name
    vals = [
        'a',
        'b'
    ]
    return msg + ",".join(vals)
`
	afterRuff := `def greet(
    name: str,
    items: list[str],
) -> str:
    # ruff format changed quotes, trailing commas, and parenthesized wrap
    msg = (
        "hello "
        + name
    )
    vals = [
        "a",
        "b",
    ]
    return (
        msg
        + ",".join(
            vals,
        )
    )
`
	n, err := countModifiedFunctionsInFile("pkg/greet.py", before, afterRuff)
	if err != nil {
		t.Fatalf("unexpected error on ruff-formatted python: %v", err)
	}
	if n != 0 {
		t.Fatalf("ruff format-only edit counted %d modified functions, want 0", n)
	}

	afterLogic := strings.Replace(afterRuff, `"hello "`, `"hi "`, 1)
	n, err = countModifiedFunctionsInFile("pkg/greet.py", before, afterLogic)
	if err != nil {
		t.Fatalf("unexpected error on logic edit: %v", err)
	}
	if n != 1 {
		t.Fatalf("logic edit counted %d modified functions, want 1", n)
	}
}

func TestPythonFunctionCountSyntaxErrorFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"broken_def_header", "def foo(:\n    return 1\n"},
		{"unclosed_paren", "def foo(x):\n    return (x + 1\n"},
		{"unclosed_string", "def foo():\n    return 'unterminated\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := countModifiedFunctionsInFile("pkg/broken.py", "def foo():\n    return 1\n", tc.src); err == nil {
				t.Fatalf("expected non-nil error for broken Python syntax (%s), got nil", tc.name)
			}
		})
	}
}

func TestPythonFunctionCountNestedDecoratedFunc(t *testing.T) {
	before := `def outer(x: int) -> int:
    @decorator_a
    @decorator_b(arg='v1')
    def inner(y: int) -> int:
        return y + 1

    return inner(x)
`
	afterInnerBody := `def outer(x: int) -> int:
    @decorator_a
    @decorator_b(arg='v1')
    def inner(y: int) -> int:
        return y + 2

    return inner(x)
`
	n, err := countModifiedFunctionsInFile("pkg/nested.py", before, afterInnerBody)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 {
		t.Fatalf("nested decorated inner body edit counted %d functions, want 1 (outer must not be double-counted)", n)
	}

	afterInnerDeco := `def outer(x: int) -> int:
    @decorator_a
    @decorator_b(arg='v2')
    def inner(y: int) -> int:
        return y + 1

    return inner(x)
`
	n, err = countModifiedFunctionsInFile("pkg/nested.py", before, afterInnerDeco)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 {
		t.Fatalf("nested decorator edit counted %d functions, want 1 (outer must not be double-counted)", n)
	}

	afterOuterOnly := `def outer(x: int) -> int:
    @decorator_a
    @decorator_b(arg='v1')
    def inner(y: int) -> int:
        return y + 1

    return inner(x) + 10
`
	n, err = countModifiedFunctionsInFile("pkg/nested.py", before, afterOuterOnly)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n != 1 {
		t.Fatalf("outer-only edit counted %d functions, want 1", n)
	}
}

func TestVerifyHandoffInProcessScreenerAndPreValidation(t *testing.T) {
	// 1. In-process screener must detect behavior changes even without python3 on PATH.
	repo := initGitRepo(t)
	pyFile := filepath.Join(repo, "svc.py")
	if err := os.WriteFile(pyFile, []byte("def compute(x):\n    try:\n        return int(x)\n    except ValueError:\n        return 0\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	gitRun := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitRun("add", "svc.py")
	gitRun("commit", "-q", "-m", "add svc")
	base := gitHead(t, repo)
	if err := os.WriteFile(pyFile, []byte("def compute(x):\n    try:\n        return int(x)\n    except Exception:\n        return 0\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}

	// Ensure git is still found if PATH is restricted, by running screener in-process without python3.
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	noPyDir := t.TempDir()
	if err := os.Symlink(gitBin, filepath.Join(noPyDir, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", noPyDir)

	cands, err := runBehaviorScreener(context.Background(), repo, base)
	if err != nil {
		t.Fatalf("in-process runBehaviorScreener failed without python3 in PATH: %v", err)
	}
	if len(cands) == 0 {
		t.Fatalf("expected behavior candidate from in-process screener, got 0")
	}
}

func TestPythonPureGoFallbackHandlesQuotesSyntaxAndNestedDecorators(t *testing.T) {
	before := "def outer(x: int) -> int:\n    @deco('a')\n    def inner(y: int,) -> int:\n        return y + 1  # old\n    return inner(x)\n"
	afterFmt := "def outer(\n    x: int,\n) -> int:\n    @deco(\"a\")\n    def inner(\n        y: int\n    ) -> int:\n        return y + 1  # new comment\n    return inner(x)\n"
	bMap, err := extractPythonFuncBodiesPureGo(before)
	if err != nil {
		t.Fatalf("pure-go parse before: %v", err)
	}
	aMap, err := extractPythonFuncBodiesPureGo(afterFmt)
	if err != nil {
		t.Fatalf("pure-go parse afterFmt: %v", err)
	}
	for k, bv := range bMap {
		if aMap[k] != bv {
			t.Fatalf("pure-go digest mismatch for %s on format-only diff", k)
		}
	}

	afterInnerDeco := strings.Replace(before, "@deco('a')", "@deco('b')", 1)
	dMap, err := extractPythonFuncBodiesPureGo(afterInnerDeco)
	if err != nil {
		t.Fatalf("pure-go parse afterInnerDeco: %v", err)
	}
	if dMap["outer"] != bMap["outer"] {
		t.Fatalf("pure-go fallback double-counted outer on nested decorator edit")
	}
	if dMap["outer.inner"] == bMap["outer.inner"] {
		t.Fatalf("pure-go fallback missed nested decorator edit on outer.inner")
	}

	for _, bad := range []string{"def foo(:\n    return 1\n", "def foo():\n    return 'unclosed\n", "def foo(x):\n    return (x + 1\n"} {
		if _, err := extractPythonFuncBodiesPureGo(bad); err == nil {
			t.Fatalf("pure-go fallback accepted broken Python syntax: %q", bad)
		}
	}
}

func TestVerifyHandoffRejectsUnsafePathBeforeScreener(t *testing.T) {
	repo := initGitRepo(t)
	base := gitHead(t, repo)

	// Invalid packet_id must fail immediately BEFORE git/screener even if base_commit is nonexistent.
	pkt := filepath.Join(repo, "evil-packet.json")
	ho := filepath.Join(repo, "evil-handoff.json")
	if err := os.WriteFile(pkt, []byte(strings.Replace(measuredPacket, "SPEC-04-SAMPLE", "../../escaped_outside", 1)), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ho, []byte(strings.Replace(handoffDoc, "SPEC-04-SAMPLE", "../../escaped_outside", 1)), fsperm.File); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{
		"verify-handoff", ho,
		"--packet", pkt,
		"--repo-root", repo,
		"--base-commit", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		"--no-rerun",
	}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "SCHEMA_PATTERN") && !strings.Contains(stderr.String(), "INVALID_PACKET_ID") {
		t.Fatalf("expected immediate packet_id rejection before base/screener, got: %s", stderr.String())
	}

	// Symlinked runsDir branch component must also fail with UNSAFE_EVIDENCE_PATH before screener/rerun.
	runsDir := t.TempDir()
	outside := t.TempDir()
	branch := currentBranchSanitized(repo)
	if err := os.Symlink(outside, filepath.Join(runsDir, branch)); err != nil {
		t.Fatal(err)
	}
	goodPkt := filepath.Join(repo, "good-packet.json")
	goodHo := filepath.Join(repo, "good-handoff.json")
	if err := os.WriteFile(goodPkt, []byte(measuredPacket), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goodHo, []byte(handoffDoc), fsperm.File); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{
		"verify-handoff", goodHo,
		"--packet", goodPkt,
		"--repo-root", repo,
		"--base-commit", base,
		"--runs-dir", runsDir,
	}, &stdout, &stderr)
	if code != exitInvalid {
		t.Fatalf("exit %d stdout %s stderr %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "UNSAFE_EVIDENCE_PATH") {
		t.Fatalf("expected UNSAFE_EVIDENCE_PATH on symlinked runsDir, got: %s", stderr.String())
	}
}

func TestPacketTemplateIncludesBaseCommit(t *testing.T) {
	doc, err := loadDocument(packetTemplatePath())
	if err != nil {
		t.Fatalf("load packet template: %v", err)
	}
	bc, ok := asString(doc.Data["base_commit"])
	if !ok || strings.TrimSpace(bc) == "" {
		t.Fatalf("task-packet.md.tmpl must define non-empty base_commit, got %#v", doc.Data["base_commit"])
	}
}

func TestCheckTemplatesRepoRootFlag(t *testing.T) {
	t.Parallel()

	t.Run("valid fixture repo-root succeeds", func(t *testing.T) {
		t.Parallel()
		dst := t.TempDir()
		srcRoot := repoRoot()
		for _, rel := range []string{
			"scripts/agent-harness/task_packet.schema.json",
			"scripts/agent-harness/templates/task-packet.md.tmpl",
			"scripts/agent-harness/templates/task-handoff.md.tmpl",
		} {
			raw, err := os.ReadFile(filepath.Join(srcRoot, rel))
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(dst, rel)
			if err := os.MkdirAll(filepath.Dir(target), fsperm.Dir); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, raw, fsperm.File); err != nil {
				t.Fatal(err)
			}
		}
		var stdout, stderr bytes.Buffer
		rc := Run(context.Background(), []string{"check-templates", "--repo-root", dst}, &stdout, &stderr)
		if rc != exitOK {
			t.Fatalf("rc=%d want %d stdout=%q stderr=%q", rc, exitOK, stdout.String(), stderr.String())
		}
		if !strings.Contains(stdout.String(), "OK:") {
			t.Fatalf("stdout=%q missing OK:", stdout.String())
		}
	})

	t.Run("empty temp repo-root reports missing schema and templates", func(t *testing.T) {
		t.Parallel()
		empty := t.TempDir()
		var stdout, stderr bytes.Buffer
		rc := Run(context.Background(), []string{"check-templates", "--repo-root", empty}, &stdout, &stderr)
		if rc != exitInvalid {
			t.Fatalf("rc=%d want %d stdout=%q stderr=%q", rc, exitInvalid, stdout.String(), stderr.String())
		}
		if !strings.Contains(stderr.String(), "MISSING_SCHEMA") || !strings.Contains(stderr.String(), "MISSING_TEMPLATE") {
			t.Fatalf("stderr=%q missing expected error codes", stderr.String())
		}
	})

	t.Run("nonexistent repo-root returns usage error", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		rc := Run(context.Background(), []string{"check-templates", "--repo-root", filepath.Join(t.TempDir(), "missing")}, &stdout, &stderr)
		if rc != exitUsage {
			t.Fatalf("rc=%d want %d stderr=%q", rc, exitUsage, stderr.String())
		}
	})
}

func TestPythonFingerprintingSemanticChangesDetected(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		before string
		after  string
		want   int
	}{
		{
			name:   "multiline triple-quoted string whitespace change",
			before: "def query() -> str:\n    return \"\"\"SELECT a\n    FROM t\"\"\"\n",
			after:  "def query() -> str:\n    return \"\"\"SELECT a FROM t\"\"\"\n",
			want:   1,
		},
		{
			name:   "pep701 nested-quote f-string hash key change",
			before: "def fmt(d: dict[str, str]) -> str:\n    return f\"v={d[\"a#1\"]}\"\n",
			after:  "def fmt(d: dict[str, str]) -> str:\n    return f\"v={d[\"a#2\"]}\"\n",
			want:   1,
		},
		{
			name:   "pep701 nested-quote f-string closing paren inside string",
			before: "def fmt(d: dict[str, str]) -> str:\n    return f\"v={d[\"a)\"]}\"\n",
			after:  "def fmt(d: dict[str, str]) -> str:\n    return f\"v={d[\"b)\"]}\"\n",
			want:   1,
		},
		{
			name:   "pep701 multiline f-string expression change",
			before: "def join_items(items: list[str]) -> str:\n    return f\"items: {\n        ', '.join(items)\n    }\"\n",
			after:  "def join_items(items: list[str]) -> str:\n    return f\"items: {\n        '; '.join(items)\n    }\"\n",
			want:   1,
		},
		{
			name:   "pep695 generic function body change",
			before: "def first[T](items: list[T]) -> T:\n    return items[0]\n",
			after:  "def first[T](items: list[T]) -> T:\n    return items[-1]\n",
			want:   1,
		},
		{
			name:   "pep695 generic class method change",
			before: "class Box[T]:\n    def unwrap(self) -> T:\n        return self.val\n",
			after:  "class Box[T]:\n    def unwrap(self) -> T:\n        return self.other\n",
			want:   1,
		},
		{
			name:   "1-tuple vs grouping paren semantic change",
			before: "def f(a):\n    return (a,)\n",
			after:  "def f(a):\n    return (a)\n",
			want:   1,
		},
		{
			name:   "moving statement out of if block changes hash",
			before: "def f(cond, x):\n    if cond:\n        x += 1\n        return x\n    return 0\n",
			after:  "def f(cond, x):\n    if cond:\n        x += 1\n    return x\n    return 0\n",
			want:   1,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			n, err := countModifiedFunctionsInFile("pkg/sample.py", tc.before, tc.after)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if n != tc.want {
				t.Fatalf("modified=%d want %d", n, tc.want)
			}
		})
	}
}

func TestPythonFingerprintingFormatInvariance(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		before string
		after  string
	}{
		{
			name:   "re.match and obj.case trailing comma after dot",
			before: "def f(re, obj, pat, x):\n    a = re.match(pat)\n    b = obj.case(x)\n    return a, b\n",
			after:  "def f(re, obj, pat, x):\n    a = re.match(\n        pat,\n    )\n    b = obj.case(\n        x,\n    )\n    return a, b\n",
		},
		{
			name:   "implicit plain and f-string concatenation",
			before: "def f(u: str) -> str:\n    return f\"prefix {u} suffix\"\n",
			after:  "def f(u: str) -> str:\n    return (\n        \"prefix \"\n        f\"{u} suffix\"\n    )\n",
		},
		{
			name:   "pep701 multiline f-string vs single-line f-string",
			before: "def f(items: list[str]) -> str:\n    return f\"items: {', '.join(items)}\"\n",
			after:  "def f(items: list[str]) -> str:\n    return f\"items: {\n        \", \".join(items)\n    }\"\n",
		},
		{
			name:   "parenthesized with statement",
			before: "def f(a, b):\n    with open(a) as fa, open(b) as fb:\n        return fa.read() + fb.read()\n",
			after:  "def f(a, b):\n    with (\n        open(a) as fa,\n        open(b) as fb,\n    ):\n        return fa.read() + fb.read()\n",
		},
		{
			name:   "parenthesized for iterable",
			before: "def f(items):\n    out = []\n    for x in items:\n        out.append(x)\n    return out\n",
			after:  "def f(items):\n    out = []\n    for x in (\n        items\n    ):\n        out.append(x)\n    return out\n",
		},
		{
			name:   "parenthesized from import",
			before: "def f():\n    from m import A, B\n    return A, B\n",
			after:  "def f():\n    from m import (\n        A,\n        B,\n    )\n    return A, B\n",
		},
		{
			name:   "parenthesized match and case",
			before: "def f(code):\n    match code:\n        case 200:\n            return 'ok'\n        case _:\n            return 'err'\n",
			after:  "def f(code):\n    match (\n        code\n    ):\n        case (\n            200\n        ):\n            return \"ok\"\n        case _:\n            return \"err\"\n",
		},
		{
			name:   "parenthesized return annotation and pep695 generics",
			before: "def first[T](items: list[T]) -> dict[str, int] | None:\n    return None\n",
			after:  "def first[T](\n    items: list[T],\n) -> (\n    dict[str, int] | None\n):\n    return None\n",
		},
		{
			name:   "numeric underscores and quote styles",
			before: "def f():\n    n = 1000\n    s1 = 'a'\n    s2 = \"\"\"b\"\"\"\n    return n, s1, s2\n",
			after:  "def f():\n    n = 1_000\n    s1 = \"a\"\n    s2 = 'b'\n    return n, s1, s2\n",
		},
		{
			name:   "pep695 generic class format-only",
			before: "class Box[T]:\n    def get(self, x: T) -> T:\n        return x\n",
			after:  "class Box[T]:\n    def get(\n        self,\n        x: T,\n    ) -> (\n        T\n    ):\n        return x\n",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			n, err := countModifiedFunctionsInFile("pkg/sample.py", tc.before, tc.after)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if n != 0 {
				t.Fatalf("format-only diff counted %d modified functions, want 0", n)
			}
		})
	}
}

func TestPythonIndentationAndSyntaxErrorsFailClosed(t *testing.T) {
	t.Parallel()

	badSources := []struct {
		name string
		src  string
	}{
		{"unexpected_indent", "def f():\n    x = 1\n      y = 2\n    return x\n"},
		{"missing_indented_block", "def f():\nreturn 1\n"},
		{"missing_indented_block_if", "def f(x):\n    if x:\n    return 1\n"},
		{"inconsistent_dedent", "def f():\n    if True:\n        x = 1\n      y = 2\n    return x\n"},
		{"mismatched_bracket", "def f():\n    return [1, 2)\n"},
		{"unmatched_closing_bracket", "def f():\n    return 1)\n"},
		{"unclosed_fstring_expr", "def f(x):\n    return f\"{x\"\n"},
		{"broken_def_missing_paren", "def foo x:\n    return x\n"},
	}

	for _, tc := range badSources {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := countModifiedFunctionsInFile("pkg/bad.py", "def f():\n    return 1\n", tc.src); err == nil {
				t.Fatalf("expected error for invalid Python (%s), got nil", tc.name)
			}
		})
	}
}

func TestGoMultilineRawStringWhitespaceDetected(t *testing.T) {
	t.Parallel()
	before := "package p\nfunc Query() string { return `SELECT a\n    FROM t` }\n"
	after := "package p\nfunc Query() string { return `SELECT a FROM t` }\n"
	n, err := countModifiedFunctionsInFile("p.go", before, after)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("Go raw string whitespace edit counted %d modified functions, want 1", n)
	}
}

func TestVerifySequencePacketAutoLoadsBaseCommitAndMode(t *testing.T) {
	t.Parallel()

	t.Run("packet auto-loads base_commit, packet_id, and behavior_preserving", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		repo := initGitRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "app.sh"), []byte("echo 1\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "base")
		base := gitHead(t, repo)

		if err := os.WriteFile(filepath.Join(repo, "test_app.sh"), []byte("test \"$(sh app.sh)\" = 1\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "c1: characterization test")

		if err := os.WriteFile(filepath.Join(repo, "app.sh"), []byte("val=1\necho \"$val\"\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "c2: behavior-preserving refactor")

		pkt := basePacketMap()
		pkt["packet_id"] = "V01-AUTO-PRESERVE"
		pkt["base_commit"] = base
		pkt["behavior_preserving"] = true
		pktPath := writeJSONFile(t, tmp, "preserve.json", pkt)

		rc, out, errB := runPacketCLI("verify-sequence", "--packet", pktPath, "--test-command", "sh test_app.sh", "--repo-root", repo)
		if rc != exitOK || !strings.Contains(out, "packet_id=V01-AUTO-PRESERVE") {
			t.Fatalf("auto-load preserve failed: rc=%d out=%q err=%q", rc, out, errB)
		}

		// --bugfix with --packet must STILL load base_commit & packet_id, and reject already-green C1.
		rc, out, errB = runPacketCLI("verify-sequence", "--packet", pktPath, "--bugfix", "--test-command", "sh test_app.sh", "--repo-root", repo, "--format", "json")
		if rc != exitInvalid || !strings.Contains(out, "SEQUENCE_BUGFIX_NOT_RED") || !strings.Contains(out, `"packet_id": "V01-AUTO-PRESERVE"`) {
			t.Fatalf("--packet + --bugfix should reject already-green C1 with packet_id: rc=%d out=%q err=%q", rc, out, errB)
		}
	})

	t.Run("packet behavior_preserving=false and --behavior-preserving override", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		repo := initGitRepo(t)
		if err := os.WriteFile(filepath.Join(repo, "app.sh"), []byte("echo broken\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "base buggy")
		base := gitHead(t, repo)

		if err := os.WriteFile(filepath.Join(repo, "test_app.sh"), []byte("test \"$(sh app.sh)\" = fixed\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "c1: red test")

		if err := os.WriteFile(filepath.Join(repo, "app.sh"), []byte("echo fixed\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "c2: green fix")

		pkt := basePacketMap()
		pkt["packet_id"] = "V01-AUTO-BUGFIX"
		pkt["base_commit"] = base
		pkt["task_kind"] = "bugfix"
		pkt["behavior_preserving"] = false
		pktPath := writeJSONFile(t, tmp, "bugfix.json", pkt)

		rc, out, errB := runPacketCLI("verify-sequence", "--packet", pktPath, "--test-command", "sh test_app.sh", "--repo-root", repo)
		if rc != exitOK || !strings.Contains(out, "packet_id=V01-AUTO-BUGFIX") {
			t.Fatalf("auto-load bugfix failed: rc=%d out=%q err=%q", rc, out, errB)
		}

		// --behavior-preserving override still reads base_commit & packet_id and fails baseline.
		rc, out, errB = runPacketCLI("verify-sequence", "--packet", pktPath, "--behavior-preserving", "--test-command", "sh test_app.sh", "--repo-root", repo, "--format", "json")
		if rc != exitInvalid || !strings.Contains(out, "SEQUENCE_BASELINE_TEST_FAILED") || !strings.Contains(out, `"packet_id": "V01-AUTO-BUGFIX"`) {
			t.Fatalf("--packet + --behavior-preserving should fail baseline with packet_id: rc=%d out=%q err=%q", rc, out, errB)
		}
	})

	t.Run("packet missing or unsafe base_commit fails closed", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		repo := initGitRepo(t)

		pktMissing := basePacketMap()
		pktMissing["packet_id"] = "V01-NO-BASE"
		delete(pktMissing, "base_commit")
		missingPath := writeJSONFile(t, tmp, "missing_base.json", pktMissing)
		rc, _, errB := runPacketCLI("verify-sequence", "--packet", missingPath, "--test-command", "true", "--repo-root", repo)
		if rc != exitInvalid || !strings.Contains(errB, "MISSING_BASE_COMMIT") {
			t.Fatalf("missing packet base_commit rc=%d err=%q", rc, errB)
		}

		pktEvil := basePacketMap()
		pktEvil["packet_id"] = "V01-EVIL-BASE"
		pktEvil["base_commit"] = "--upload-pack=evil"
		evilPath := writeJSONFile(t, tmp, "evil_base.json", pktEvil)
		rc, _, errB = runPacketCLI("verify-sequence", "--packet", evilPath, "--test-command", "true", "--repo-root", repo)
		if rc != exitInvalid || !strings.Contains(errB, "INVALID_BASE_COMMIT") {
			t.Fatalf("unsafe packet base_commit rc=%d err=%q", rc, errB)
		}
	})
}

func TestVerifySequenceCorpusCasesC06C15C18(t *testing.T) {
	t.Parallel()

	root := repoRoot()
	cases := []struct {
		id         string
		beforeName string
		afterName  string
		targetName string
	}{
		{id: "C-06", beforeName: "before.py", afterName: "after.py", targetName: "hybrid_priority_semaphore.py"},
		{id: "C-15", beforeName: "before.go", afterName: "after.go", targetName: "server.go"},
		{id: "C-18", beforeName: "before.sh", afterName: "after.sh", targetName: "check-compose-variables.sh"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			caseDir := filepath.Join(root, "scripts", "harness", "corpus", tc.id)
			beforeBytes, err := os.ReadFile(filepath.Join(caseDir, tc.beforeName))
			if err != nil {
				t.Fatal(err)
			}
			afterBytes, err := os.ReadFile(filepath.Join(caseDir, tc.afterName))
			if err != nil {
				t.Fatal(err)
			}
			testBytes, err := os.ReadFile(filepath.Join(caseDir, "test_characterization.sh"))
			if err != nil {
				t.Fatal(err)
			}

			repo := initGitRepo(t)
			targetPath := filepath.Join(repo, tc.targetName)
			if strings.HasSuffix(tc.targetName, ".sh") {
				if err := fsperm.WriteExecutable(targetPath, beforeBytes); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(targetPath, beforeBytes, fsperm.File); err != nil {
				t.Fatal(err)
			}
			runGitCmd(t, repo, "add", tc.targetName)
			runGitCmd(t, repo, "commit", "-q", "-m", "base: "+tc.id+" before")
			base := gitHead(t, repo)

			testPath := filepath.Join(repo, "test_characterization.sh")
			if err := fsperm.WriteExecutable(testPath, testBytes); err != nil {
				t.Fatal(err)
			}
			runGitCmd(t, repo, "add", "test_characterization.sh")
			runGitCmd(t, repo, "commit", "-q", "-m", "c1: add characterization test")

			// Commit 2 introduces the corpus regression -> must fail SEQUENCE_FINAL_TEST_FAILED.
			if strings.HasSuffix(tc.targetName, ".sh") {
				if err := fsperm.WriteExecutable(targetPath, afterBytes); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(targetPath, afterBytes, fsperm.File); err != nil {
				t.Fatal(err)
			}
			runGitCmd(t, repo, "add", tc.targetName)
			runGitCmd(t, repo, "commit", "-q", "-m", "c2: apply regression")

			pkt := basePacketMap()
			pkt["packet_id"] = "CORPUS-" + tc.id
			pkt["base_commit"] = base
			pkt["behavior_preserving"] = true
			pktPath := writeJSONFile(t, t.TempDir(), "packet.json", pkt)

			rc, out, errB := runPacketCLI("verify-sequence", "--packet", pktPath, "--test-command", "bash ./test_characterization.sh", "--repo-root", repo)
			if rc != exitInvalid || !strings.Contains(errB, "SEQUENCE_FINAL_TEST_FAILED") {
				t.Fatalf("%s expected SEQUENCE_FINAL_TEST_FAILED, rc=%d out=%q err=%q", tc.id, rc, out, errB)
			}

			// Mutating Commit 1 test in a follow-up commit must fail SEQUENCE_TEST_MUTATED_IN_IMPL.
			if err := fsperm.WriteExecutable(testPath, []byte("#!/usr/bin/env bash\nexit 0\n")); err != nil {
				t.Fatal(err)
			}
			runGitCmd(t, repo, "add", "test_characterization.sh")
			runGitCmd(t, repo, "commit", "-q", "-m", "c3: tamper characterization test")
			rc, out, errB = runPacketCLI("verify-sequence", "--packet", pktPath, "--test-command", "bash ./test_characterization.sh", "--repo-root", repo)
			if rc != exitInvalid || !strings.Contains(errB, "SEQUENCE_TEST_MUTATED_IN_IMPL") {
				t.Fatalf("%s expected SEQUENCE_TEST_MUTATED_IN_IMPL, rc=%d out=%q err=%q", tc.id, rc, out, errB)
			}
		})
	}
}

func TestVerifyHandoffLoop01RejectsFabricatedAndDriftedHandoffs(t *testing.T) {
	t.Parallel()

	setupFixture := func(t *testing.T, runShExit int) (string, string, string, string) {
		t.Helper()
		tmp := t.TempDir()
		repo := initGitRepo(t)
		runGitCmd(t, repo, "checkout", "-q", "-b", "feat/loop01-fixture")
		writeStubRunSh(t, repo, runShExit, "")
		if err := os.MkdirAll(filepath.Join(repo, "pkg"), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "pkg", "svc.py"), []byte("def handle(x):\n    try:\n        return int(x)\n    except ValueError:\n        return 0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "pkg", "extra.py"), []byte("def extra():\n    return 1\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "base")
		base := gitHead(t, repo)

		pkt := basePacketMap()
		pkt["packet_id"] = "LOOP01-FIXTURE"
		pkt["task_kind"] = "refactor"
		pkt["base_commit"] = base
		pkt["scope"].(map[string]any)["allowed_paths"] = []any{"pkg/**"}
		pktPath := writeJSONFile(t, tmp, "packet.json", pkt)
		runsDir := filepath.Join(tmp, "runs")
		return tmp, repo, pktPath, runsDir
	}

	t.Run("(a) undeclared modified file rejected", func(t *testing.T) {
		t.Parallel()
		tmp, repo, pktPath, runsDir := setupFixture(t, 0)
		if err := os.WriteFile(filepath.Join(repo, "pkg", "svc.py"), []byte("def handle(x):\n    try:\n        val = int(x)\n        return val\n    except ValueError:\n        return 0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "pkg", "extra.py"), []byte("def extra():\n    return 2\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		ho := baseHandoffMap()
		ho["packet_id"] = "LOOP01-FIXTURE"
		ho["modified_files"] = []any{map[string]any{"path": "pkg/svc.py", "added_lines": 2, "deleted_lines": 1}}
		ho["modified_functions_count"] = 2
		hoPath := writeJSONFile(t, tmp, "ho_undeclared.json", ho)

		rc, out, errB := runPacketCLI("verify-handoff", hoPath, "--packet", pktPath, "--repo-root", repo, "--runs-dir", runsDir, "--no-rerun")
		if rc != exitInvalid || !strings.Contains(errB, "UNDECLARED_MODIFIED_FILE") {
			t.Fatalf("expected UNDECLARED_MODIFIED_FILE, rc=%d out=%q err=%q", rc, out, errB)
		}
	})

	t.Run("(b) phantom modified file rejected", func(t *testing.T) {
		t.Parallel()
		tmp, repo, pktPath, runsDir := setupFixture(t, 0)
		if err := os.WriteFile(filepath.Join(repo, "pkg", "svc.py"), []byte("def handle(x):\n    try:\n        val = int(x)\n        return val\n    except ValueError:\n        return 0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		ho := baseHandoffMap()
		ho["packet_id"] = "LOOP01-FIXTURE"
		ho["modified_files"] = []any{
			map[string]any{"path": "pkg/svc.py", "added_lines": 2, "deleted_lines": 1},
			map[string]any{"path": "pkg/ghost.py", "added_lines": 5, "deleted_lines": 0},
		}
		ho["modified_functions_count"] = 1
		hoPath := writeJSONFile(t, tmp, "ho_phantom.json", ho)

		rc, out, errB := runPacketCLI("verify-handoff", hoPath, "--packet", pktPath, "--repo-root", repo, "--runs-dir", runsDir, "--no-rerun")
		if rc != exitInvalid || !strings.Contains(errB, "PHANTOM_MODIFIED_FILE") {
			t.Fatalf("expected PHANTOM_MODIFIED_FILE, rc=%d out=%q err=%q", rc, out, errB)
		}
	})

	t.Run("(c) fabricated exit_code 0 rejected when host rerun fails", func(t *testing.T) {
		t.Parallel()
		tmp, repo, pktPath, runsDir := setupFixture(t, 1)
		if err := os.WriteFile(filepath.Join(repo, "pkg", "svc.py"), []byte("def handle(x):\n    try:\n        val = int(x)\n        return val\n    except ValueError:\n        return 0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		ho := baseHandoffMap()
		ho["packet_id"] = "LOOP01-FIXTURE"
		ho["modified_files"] = []any{map[string]any{"path": "pkg/svc.py", "added_lines": 2, "deleted_lines": 1}}
		ho["modified_functions_count"] = 1
		ho["verification"] = map[string]any{"command": "./scripts/lint/run.sh scripts", "exit_code": 0}
		hoPath := writeJSONFile(t, tmp, "ho_fabricated.json", ho)

		rc, out, errB := runPacketCLI("verify-handoff", hoPath, "--packet", pktPath, "--repo-root", repo, "--runs-dir", runsDir)
		if rc != exitInvalid || !strings.Contains(errB, "VERIFICATION_EXIT_CODE_MISMATCH") || !strings.Contains(errB, "VERIFICATION_RERUN_FAILED") {
			t.Fatalf("expected VERIFICATION_EXIT_CODE_MISMATCH and VERIFICATION_RERUN_FAILED, rc=%d out=%q err=%q", rc, out, errB)
		}
	})

	t.Run("(d) mismatched modified_functions_count rejected", func(t *testing.T) {
		t.Parallel()
		tmp, repo, pktPath, runsDir := setupFixture(t, 0)
		if err := os.WriteFile(filepath.Join(repo, "pkg", "svc.py"), []byte("def handle(x):\n    try:\n        val = int(x)\n        return val\n    except ValueError:\n        return 0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		ho := baseHandoffMap()
		ho["packet_id"] = "LOOP01-FIXTURE"
		ho["modified_files"] = []any{map[string]any{"path": "pkg/svc.py", "added_lines": 2, "deleted_lines": 1}}
		ho["modified_functions_count"] = 3
		hoPath := writeJSONFile(t, tmp, "ho_fn_mismatch.json", ho)

		rc, out, errB := runPacketCLI("verify-handoff", hoPath, "--packet", pktPath, "--repo-root", repo, "--runs-dir", runsDir, "--no-rerun")
		if rc != exitInvalid || !strings.Contains(errB, "MODIFIED_FUNCTIONS_MISMATCH") {
			t.Fatalf("expected MODIFIED_FUNCTIONS_MISMATCH, rc=%d out=%q err=%q", rc, out, errB)
		}
	})

	t.Run("(e) unaddressed CHECK-01 behavior candidate rejected", func(t *testing.T) {
		t.Parallel()
		tmp, repo, pktPath, runsDir := setupFixture(t, 0)
		// Broaden except ValueError -> except Exception so CHECK-01 screener emits a behavior candidate.
		if err := os.WriteFile(filepath.Join(repo, "pkg", "svc.py"), []byte("def handle(x):\n    try:\n        return int(x)\n    except Exception:\n        return 0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		ho := baseHandoffMap()
		ho["packet_id"] = "LOOP01-FIXTURE"
		ho["modified_files"] = []any{map[string]any{"path": "pkg/svc.py", "added_lines": 1, "deleted_lines": 1}}
		ho["modified_functions_count"] = 1
		hoPath := writeJSONFile(t, tmp, "ho_unaddressed_cand.json", ho)

		rc, out, errB := runPacketCLI("verify-handoff", hoPath, "--packet", pktPath, "--repo-root", repo, "--runs-dir", runsDir, "--no-rerun")
		if rc != exitInvalid || !strings.Contains(errB, "UNANSWERED_BEHAVIOR_CANDIDATE") {
			t.Fatalf("expected UNANSWERED_BEHAVIOR_CANDIDATE, rc=%d out=%q err=%q", rc, out, errB)
		}
	})
}

func TestMeasureTurnLimitBudgetAndLogRun(t *testing.T) {
	t.Parallel()

	t.Run("rejects non-positive and non-integer --turn-limit-s with exit 2", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		repo := initGitRepo(t)
		writeStubRunSh(t, repo, 0, "")
		pktPath := writeJSONFile(t, tmp, "pkt.json", basePacketMap())
		for _, bad := range []string{"0", "-10", "abc", "12.5"} {
			rc, _, errB := runPacketCLI("measure", pktPath, "--repo-root", repo, "--turn-limit-s", bad)
			if rc != exitUsage {
				t.Fatalf("--turn-limit-s %q: rc=%d want %d err=%q", bad, rc, exitUsage, errB)
			}
		}
	})

	t.Run("computes 1/5 budget, clamps 1..600, updates JSON and Markdown packets, and logs run", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		repo := initGitRepo(t)
		runGitCmd(t, repo, "checkout", "-q", "-b", "feat/measure-loop02")
		writeStubRunSh(t, repo, 0, "")
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "stub")

		// 1. JSON packet with --turn-limit-s 300 -> budget 60, JSON output records turn_limit_s & max_command_budget_s.
		pktMap := basePacketMap()
		delete(pktMap["execution_policy"].(map[string]any), "measured")
		pktJSON := writeJSONFile(t, tmp, "pkt.json", pktMap)
		runsDir := filepath.Join(tmp, "runs")

		rc, out, errB := runPacketCLI("measure", pktJSON, "--repo-root", repo, "--turn-limit-s", "300", "--log-run", "--runs-dir", runsDir, "--format", "json")
		if rc != exitOK {
			t.Fatalf("measure json rc=%d out=%q err=%q", rc, out, errB)
		}
		var res map[string]any
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("invalid json output: %v (%s)", err, out)
		}
		if res["valid"] != true || res["turn_limit_s"] != float64(300) || res["max_command_budget_s"] != float64(60) {
			t.Fatalf("unexpected measure json result: %#v", res)
		}
		doc, err := loadDocument(pktJSON)
		if err != nil {
			t.Fatal(err)
		}
		ep, _ := asMap(doc.Data["execution_policy"])
		if got, ok := asInt(ep["max_command_budget_s"]); !ok || got != 60 {
			t.Fatalf("packet max_command_budget_s=%v want 60", ep["max_command_budget_s"])
		}
		if rc, _, errB := runPacketCLI("validate-packet", pktJSON); rc != exitOK {
			t.Fatalf("validate-packet after turn-limit measure failed: rc=%d err=%q", rc, errB)
		}
		decisionsRaw := readTestFile(t, filepath.Join(runsDir, "feat-measure-loop02", "decisions.tsv"))
		if !strings.Contains(string(decisionsRaw), "\tmeasure\t") || !strings.Contains(string(decisionsRaw), "turn_limit_s=300") {
			t.Fatalf("unexpected decisions.tsv from --log-run:\n%s", string(decisionsRaw))
		}

		// 2. Markdown block-style YAML (with existing budget replaced, and without existing budget inserted) + clamping.
		mdWithBudget := filepath.Join(tmp, "with_budget.md")
		if err := os.WriteFile(mdWithBudget, []byte(validPacketMD("")), fsperm.File); err != nil {
			t.Fatal(err)
		}
		rc, out, errB = runPacketCLI("measure", mdWithBudget, "--repo-root", repo, "--turn-limit-s", "5000")
		if rc != exitOK || !strings.Contains(out, "turn_limit_s=5000") || !strings.Contains(out, "max_command_budget_s=600") {
			t.Fatalf("measure md clamp-high rc=%d out=%q err=%q", rc, out, errB)
		}
		mdDoc, err := loadDocument(mdWithBudget)
		if err != nil {
			t.Fatal(err)
		}
		mdEP, _ := asMap(mdDoc.Data["execution_policy"])
		if got, ok := asInt(mdEP["max_command_budget_s"]); !ok || got != 600 {
			t.Fatalf("clamped high max_command_budget_s=%v want 600", mdEP["max_command_budget_s"])
		}
		if rc, _, errB := runPacketCLI("validate-packet", mdWithBudget); rc != exitOK {
			t.Fatalf("validate-packet mdWithBudget rc=%d err=%q", rc, errB)
		}

		// Markdown without max_command_budget_s key -> inserted cleanly and clamped low (3/5 -> 1).
		mdNoBudget := filepath.Join(tmp, "no_budget.md")
		noBudgetBody := strings.Replace(validPacketMD(""), "  max_command_budget_s: 180\n", "", 1)
		if err := os.WriteFile(mdNoBudget, []byte(noBudgetBody), fsperm.File); err != nil {
			t.Fatal(err)
		}
		rc, out, errB = runPacketCLI("measure", mdNoBudget, "--repo-root", repo, "--turn-limit-s", "3")
		if rc != exitOK || !strings.Contains(out, "max_command_budget_s=1") {
			t.Fatalf("measure md clamp-low rc=%d out=%q err=%q", rc, out, errB)
		}
		mdNoDoc, err := loadDocument(mdNoBudget)
		if err != nil {
			t.Fatal(err)
		}
		mdNoEP, _ := asMap(mdNoDoc.Data["execution_policy"])
		if got, ok := asInt(mdNoEP["max_command_budget_s"]); !ok || got != 1 {
			t.Fatalf("clamped low max_command_budget_s=%v want 1", mdNoEP["max_command_budget_s"])
		}
		if rc, _, errB := runPacketCLI("validate-packet", mdNoBudget); rc != exitOK {
			t.Fatalf("validate-packet mdNoBudget rc=%d err=%q", rc, errB)
		}
	})

	t.Run("over-budget command rejected using --turn-limit-s derived budget", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		repo := initGitRepo(t)
		writeStubRunSh(t, repo, 0, "1.2")
		runGitCmd(t, repo, "add", ".")
		runGitCmd(t, repo, "commit", "-q", "-m", "slow stub")

		pktMap := basePacketMap()
		delete(pktMap["execution_policy"].(map[string]any), "measured")
		pktPath := writeJSONFile(t, tmp, "slow.json", pktMap)

		rc, out, errB := runPacketCLI("measure", pktPath, "--repo-root", repo, "--turn-limit-s", "5")
		if rc != exitInvalid || !strings.Contains(errB, "VERIFICATION_BUDGET_EXCEEDED") {
			t.Fatalf("expected VERIFICATION_BUDGET_EXCEEDED for 1.2s > 1s budget, rc=%d out=%q err=%q", rc, out, errB)
		}
		// Subsequent validate-packet must also fail closed with VERIFICATION_BUDGET_EXCEEDED.
		if rc, _, errB := runPacketCLI("validate-packet", pktPath); rc != exitInvalid || !strings.Contains(errB, "VERIFICATION_BUDGET_EXCEEDED") {
			t.Fatalf("validate-packet expected VERIFICATION_BUDGET_EXCEEDED, rc=%d err=%q", rc, errB)
		}
	})
}

func TestTaskPacketRequiresBaseCommitAndRenderTemplateEmitsIt(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()

	// Missing base_commit MUST be rejected by validate-packet (SPEC-07).
	pkt := basePacketMap()
	delete(pkt, "base_commit")
	missingPath := writeJSONFile(t, tmp, "no_base_commit.json", pkt)
	rc, out, errB := runPacketCLI("validate-packet", missingPath, "--format", "json")
	if rc != exitInvalid || !strings.Contains(out, "base_commit") {
		t.Fatalf("expected validate-packet to reject missing base_commit, rc=%d out=%q err=%q", rc, out, errB)
	}

	// render-template --kind packet emits default base_commit in both markdown and json.
	rc, mdOut, errB := runPacketCLI("render-template", "--kind", "packet", "--packet-id", "SPEC07-1")
	if rc != exitOK || !strings.Contains(mdOut, `base_commit: "1111111111111111111111111111111111111111"`) {
		t.Fatalf("render-template md rc=%d out=%q err=%q", rc, mdOut, errB)
	}
	rc, jsonOut, errB := runPacketCLI("render-template", "--kind", "packet", "--packet-id", "SPEC07-1", "--format", "json")
	if rc != exitOK {
		t.Fatalf("render-template json rc=%d err=%q", rc, errB)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, jsonOut)
	}
	if parsed["base_commit"] != "1111111111111111111111111111111111111111" {
		t.Fatalf("render-template json base_commit=%v want default 40-char 1s", parsed["base_commit"])
	}

	// Custom --base-commit overrides default in both markdown and json; invalid SHA exits 2.
	rc, customJSON, errB := runPacketCLI("render-template", "--kind", "packet", "--packet-id", "SPEC07-2", "--base-commit", "deadbeef1234", "--format", "json")
	if rc != exitOK || !strings.Contains(customJSON, `"base_commit": "deadbeef1234"`) {
		t.Fatalf("render-template custom --base-commit rc=%d out=%q err=%q", rc, customJSON, errB)
	}
	if rc, _, _ := runPacketCLI("render-template", "--kind", "packet", "--base-commit", "not-a-sha!"); rc != exitUsage {
		t.Fatalf("invalid --base-commit rc=%d want 2", rc)
	}
}

func TestBackgroundAmpersandEscapeAndSubshellBypass(t *testing.T) {
	t.Parallel()
	cases := []struct {
		cmd  string
		want bool
	}{
		{`echo \" ; echo BG &`, true},
		{`echo \' ; echo BG &`, true},
		{`echo "$(sleep 1 &)"`, true},
		{"echo \"`sleep 1 &`\"", true},
		{`echo \\&`, true},
		{"# comment\nsleep 1 &", true},
		{`echo "a & b"`, false},
		{`echo 'a & b'`, false},
		{`echo a \& b`, false},
		{`echo '$(sleep 1 &)'`, false},
		{`echo "$(echo "a & b")"`, false},
		{"./scripts/lint/run.sh scripts && echo ok", false},
		{"./scripts/lint/run.sh scripts 2>&1", false},
	}
	for _, tc := range cases {
		if got := HasBackgroundAmpersand(tc.cmd); got != tc.want {
			t.Errorf("HasBackgroundAmpersand(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

func TestMeasureLogRunAutoInitSymlinkAndSpaceEvidence(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	repo := initGitRepo(t)
	runGitCmd(t, repo, "checkout", "-q", "-b", "feat/sec01-measure")
	writeStubRunSh(t, repo, 0, "")
	runGitCmd(t, repo, "add", ".")
	runGitCmd(t, repo, "commit", "-q", "-m", "stub")

	// 1. Packet path with spaces outside repo writes valid Row 1 init + valid pointer evidence (no unencoded spaces).
	spaceDir := filepath.Join(tmp, "dir with spaces")
	if err := os.MkdirAll(spaceDir, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	pktMap := basePacketMap()
	delete(pktMap["execution_policy"].(map[string]any), "measured")
	pktPath := writeJSONFile(t, spaceDir, "pkt with space.json", pktMap)
	runsDir := filepath.Join(tmp, "runs")

	rc, out, errB := runPacketCLI("measure", pktPath, "--repo-root", repo, "--log-run", "--runs-dir", runsDir)
	if rc != exitOK {
		t.Fatalf("measure --log-run rc=%d out=%q err=%q", rc, out, errB)
	}
	decPath := filepath.Join(runsDir, "feat-sec01-measure", "decisions.tsv")
	raw := readTestFile(t, decPath)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected header + Row 1 init + measure row (3 lines), got %d:\n%s", len(lines), string(raw))
	}
	row1 := strings.Split(lines[1], "\t")
	if len(row1) != 6 || row1[1] != "init" || !strings.Contains(row1[2], "policy=") || !strings.Contains(row1[2], "completion=") {
		t.Fatalf("unexpected Row 1 init: %q", lines[1])
	}
	row2 := strings.Split(lines[2], "\t")
	if len(row2) != 6 || row2[1] != "measure" || strings.Contains(row2[4], " ") || !strings.HasPrefix(row2[4], "file://") {
		t.Fatalf("expected encoded file:// evidence pointer without spaces, got %q (line=%q)", row2[4], lines[2])
	}

	// 2. Symlinked --runs-dir MUST be rejected.
	outside := t.TempDir()
	symRuns := filepath.Join(tmp, "sym-runs")
	if err := os.Symlink(outside, symRuns); err != nil {
		t.Fatal(err)
	}
	if rc, _, _ := runPacketCLI("measure", pktPath, "--repo-root", repo, "--log-run", "--runs-dir", symRuns); rc == exitOK {
		t.Fatal("measure --log-run accepted symlinked --runs-dir")
	}

	// 3. Dangling symlink decisions.tsv MUST be rejected without creating target.
	runsDangling := filepath.Join(tmp, "runs-dangling")
	branchDir := filepath.Join(runsDangling, "feat-sec01-measure")
	if err := os.MkdirAll(branchDir, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(outside, "victim-measure.tsv")
	if err := os.Symlink(victim, filepath.Join(branchDir, "decisions.tsv")); err != nil {
		t.Fatal(err)
	}
	if rc, _, _ := runPacketCLI("measure", pktPath, "--repo-root", repo, "--log-run", "--runs-dir", runsDangling); rc == exitOK {
		t.Fatal("measure --log-run followed dangling decisions.tsv symlink")
	}
	if _, err := os.Stat(victim); !os.IsNotExist(err) {
		t.Fatal("measure --log-run created victim file through dangling symlink!")
	}
}

func TestDecodePyEscapesUnicode(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		`\u0041b`:    "Ab",
		`\uFFFF`:     "\uFFFF",
		`\uD800`:     "\uFFFD",
		`\u00g1`:     `\u00g1`,
		`\U0001F600`: "\U0001F600",
		`\U0010FFFF`: "\U0010FFFF",
		`\U0000D800`: `\U0000D800`,
		`\U00110000`: `\U00110000`,
		`\U80000041`: `\U80000041`,
		`\UFFFFFFFF`: `\UFFFFFFFF`,
		`\U0000004`:  `\U0000004`,
	} {
		if got := decodePyEscapes(src); got != want {
			t.Errorf("decodePyEscapes(%q) = %q, want %q", src, got, want)
		}
	}
}
