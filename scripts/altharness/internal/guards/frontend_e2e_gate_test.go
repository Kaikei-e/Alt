package guards

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/frontende2e"
	"alt/scripts/altharness/internal/fsperm"
)

func setupFrontendGateRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(body), fsperm.File); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	pageRel := "alt-frontend-sv/src/routes/(app)/articles/[id]/+page.svelte"
	write(pageRel, "<style>.article-layout { grid-template-columns: minmax(0, 1fr) 22rem; }</style>\n")
	write("alt-frontend-sv/tests/e2e/desktop/articles/detail.spec.ts", "test('rail', () => {});\n")
	write("README.md", "hello\n")
	write(frontende2e.ManifestRelPath, `[meta]
frontend_dir = "alt-frontend-sv"
managed_suites = ["desktop"]
excluded_suites = ["integration", "visual"]
max_fanout_specs = 12

[fallback]
specs = ["tests/e2e/desktop/articles/detail.spec.ts"]

[[rules]]
name = "articles-detail"
routes = ["src/routes/(app)/articles/[id]"]
specs = ["tests/e2e/desktop/articles/detail.spec.ts"]
`)
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "initial")
	return root, pageRel
}

func TestCheckGitCommitCommandDetection(t *testing.T) {
	cases := []struct {
		cmd           string
		wantCommit    bool
		wantUnstaged  bool
		wantTargetDir string
	}{
		{`git status`, false, false, ""},
		{`git commit --dry-run -m "x"`, false, false, ""},
		{`git commit --help`, false, false, ""},
		{`git commit -m "feat"`, true, false, ""},
		{`git commit -am "feat"`, true, true, ""},
		{`git add alt-frontend-sv/src/app.css && git commit -m "feat"`, true, true, ""},
		{`git -C /tmp/work commit -m "feat"`, true, false, "/tmp/work"},
		{`bash -c 'git commit -a -m "nested"'`, true, true, ""},
	}
	for _, tc := range cases {
		got, err := CheckGitCommitCommand(tc.cmd, 0)
		if err != nil {
			t.Fatalf("CheckGitCommitCommand(%q) err=%v", tc.cmd, err)
		}
		if got.isCommit != tc.wantCommit || got.includeUnstaged != tc.wantUnstaged || got.targetDir != tc.wantTargetDir {
			t.Errorf("CheckGitCommitCommand(%q) = %+v, want commit=%v unstaged=%v dir=%q",
				tc.cmd, got, tc.wantCommit, tc.wantUnstaged, tc.wantTargetDir)
		}
	}
}

func TestFrontendE2ECommitGateThreeEnvParity(t *testing.T) {
	root, pageRel := setupFrontendGateRepo(t)

	// Stage a non-frontend change -> both RunExec (Claude/Codex) and agy-hook pre-shell allow.
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("updated\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", root, "add", "README.md").CombinedOutput(); err != nil {
		t.Fatalf("git add readme: %v %s", err, out)
	}

	claudePayload, _ := json.Marshal(map[string]any{
		"tool_name":  "Bash",
		"cwd":        root,
		"tool_input": map[string]any{"command": `git commit -m "docs: readme"`},
	})
	var stdout, stderr bytes.Buffer
	if rc := RunExec(context.Background(), nil, bytes.NewReader(claudePayload), &stdout, &stderr); rc != 0 {
		t.Fatalf("expected non-frontend commit to pass RunExec, rc=%d stderr=%s", rc, stderr.String())
	}

	agyPayload, _ := json.Marshal(map[string]any{
		"cwd": root,
		"toolCall": map[string]any{
			"name": "run_command",
			"args": map[string]any{"CommandLine": `git commit -m "docs: readme"`},
		},
	})
	stdout.Reset()
	stderr.Reset()
	if rc := RunAgyHook(context.Background(), []string{"pre-shell"}, bytes.NewReader(agyPayload), &stdout, &stderr); rc != 0 {
		t.Fatalf("agy pre-shell rc=%d", rc)
	}
	if !strings.Contains(stdout.String(), `"decision":"allow"`) {
		t.Fatalf("expected agy pre-shell allow for non-frontend commit, got %s", stdout.String())
	}

	// Stage frontend edit without running Playwright E2E -> BOTH hooks MUST DENY.
	fullPage := filepath.Join(root, filepath.FromSlash(pageRel))
	if err := os.WriteFile(fullPage, []byte("<style>.article-layout { grid-template-columns: minmax(0, 1fr) 24rem; }</style>\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", root, "add", pageRel).CombinedOutput(); err != nil {
		t.Fatalf("git add page: %v %s", err, out)
	}

	stdout.Reset()
	stderr.Reset()
	if rc := RunExec(context.Background(), nil, bytes.NewReader(claudePayload), &stdout, &stderr); rc != 2 {
		t.Fatalf("expected RunExec to block unverified frontend commit with rc=2, got rc=%d stderr=%s", rc, stderr.String())
	}
	if !strings.Contains(stderr.String(), frontende2e.SignalUnverified) || !strings.Contains(stderr.String(), "detail.spec.ts") {
		t.Fatalf("expected actionable block message with signal and detail.spec.ts, got: %s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := RunAgyHook(context.Background(), []string{"pre-shell"}, bytes.NewReader(agyPayload), &stdout, &stderr); rc != 0 {
		t.Fatalf("agy pre-shell rc=%d", rc)
	}
	if !strings.Contains(stdout.String(), `"decision":"deny"`) || !strings.Contains(stdout.String(), frontende2e.SignalUnverified) {
		t.Fatalf("expected agy pre-shell deny with %s, got %s", frontende2e.SignalUnverified, stdout.String())
	}

	// Run stubbed frontend-e2e -> writes valid receipt -> BOTH hooks MUST ALLOW.
	runRes := frontende2e.Execute(context.Background(), frontende2e.RunOptions{
		RepoRoot:   root,
		StagedOnly: true,
		PlaywrightRunner: func(_ context.Context, _ string, _ []string, _ []string) (int, string, error) {
			return 0, "1 passed\n", nil
		},
	})
	if !runRes.OK {
		t.Fatalf("stubbed frontend-e2e run failed: %+v", runRes)
	}

	stdout.Reset()
	stderr.Reset()
	if rc := RunExec(context.Background(), nil, bytes.NewReader(claudePayload), &stdout, &stderr); rc != 0 {
		t.Fatalf("expected RunExec allow after receipt, rc=%d stderr=%s", rc, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if rc := RunAgyHook(context.Background(), []string{"pre-shell"}, bytes.NewReader(agyPayload), &stdout, &stderr); rc != 0 {
		t.Fatalf("agy pre-shell rc=%d", rc)
	}
	if !strings.Contains(stdout.String(), `"decision":"allow"`) {
		t.Fatalf("expected agy pre-shell allow after receipt, got %s", stdout.String())
	}
}
