package main

import (
	"alt/scripts/altharness/internal/fsperm"
	"alt/scripts/altharness/internal/guards"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunUsageAndUnknown(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(context.Background(), nil, strings.NewReader(""), &out, &errb); code != 2 {
		t.Fatalf("empty args code=%d, want 2", code)
	}
	if !strings.Contains(errb.String(), "usage:") {
		t.Fatalf("missing usage: %s", errb.String())
	}

	out.Reset()
	errb.Reset()
	if code := run(context.Background(), []string{"does-not-exist"}, strings.NewReader(""), &out, &errb); code != 2 {
		t.Fatalf("unknown cmd code=%d, want 2", code)
	}
	if !strings.Contains(errb.String(), "unknown command") {
		t.Fatalf("missing unknown command msg: %s", errb.String())
	}
}

func TestHelpListsAllSubcommands(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"--help"}, strings.NewReader(""), &out, &errb); code != 0 {
		t.Fatalf("--help code=%d err=%s", code, errb.String())
	}
	want := []string{
		"lint", "lang", "layers", "host-final", "link-naming",
		"sync-go", "pki", "pyver", "workflow",
		"hygiene", "ratchet", "suppressions", "suppression-diff",
		"generated", "screener", "packet", "corpus", "selfcheck",
		"canary", "entrypoint-canary", "postmortem", "migration-gate", "adr-gate",
		"guard-exec", "guard-scope", "guard-ops", "guard-protected", "guard-event-time", "guard-adr-read",
		"harness-run", "agy-hook", "lint-changed", "comment-check", "preflight", "pytest-rand",
		"verify-claims", "verify-diff", "verify-golden", "verify-live", "frontend-e2e", "flaky-hunt",
		"loop-review", "loop-eval", "loop-correct", "affected", "adr-search", "adr-show", "gate",
	}
	help := out.String()
	for _, cmd := range want {
		if !strings.Contains(help, cmd) {
			t.Errorf("--help missing subcommand %q in %q", cmd, help)
		}
	}
	if guards.PreflightRunner == nil {
		t.Error("expected guards.PreflightRunner to be wired in-process by main init")
	}
}

func TestWiredSubcommandsHelpAndErrors(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
		wantErr  string
	}{
		{"pki help", []string{"pki", "--help"}, 0, "sync_python_pki.py", ""},
		{"pyver help", []string{"pyver", "--help"}, 0, "check_python_versions.py", ""},
		{"sync-go help", []string{"sync-go", "--help"}, 0, "sync-go", ""},
		{"hygiene help", []string{"hygiene", "--help"}, 0, "hygiene", ""},
		{"entrypoint-canary help", []string{"entrypoint-canary", "--help"}, 0, "entrypoint canary", ""},
		{"pytest-rand help", []string{"pytest-rand", "--help"}, 0, "pytest", ""},
		{"verify-claims help", []string{"verify-claims", "--help"}, 0, "verify-06", ""},
		{"verify-diff help", []string{"verify-diff", "--help"}, 0, "verify-diff", ""},
		{"verify-golden help", []string{"verify-golden", "--help"}, 0, "verify-golden", ""},
		{"verify-live help", []string{"verify-live", "--help"}, 0, "verify-live", ""},
		{"frontend-e2e help", []string{"frontend-e2e", "--help"}, 0, "frontend-e2e", ""},
		{"flaky-hunt help", []string{"flaky-hunt", "--help"}, 0, "flaky-hunt", ""},
		{"loop-review help", []string{"loop-review", "--help"}, 0, "loop-04", ""},
		{"loop-eval help", []string{"loop-eval", "--help"}, 0, "loop-05", ""},
		{"loop-correct help", []string{"loop-correct", "--help"}, 0, "loop-07", ""},
		{"lint-changed help", []string{"lint-changed", "--help"}, 0, "lint-changed", ""},
		{"comment-check help", []string{"comment-check", "--help"}, 0, "comment-check", ""},
		{"affected help", []string{"affected", "--help"}, 0, "affected", ""},
		{"adr-search help", []string{"adr-search", "--help"}, 0, "adr-search", ""},
		{"adr-show help", []string{"adr-show", "--help"}, 0, "adr-show", ""},
		{"lang missing", []string{"lang"}, 2, "", "usage: alt-harness lang"},
		{"lang unknown", []string{"lang", "bogus"}, 2, "", "unknown language runner"},
		{"gate bad arity", []string{"gate"}, 2, "", "usage: alt-harness gate"},
		{"gate unknown", []string{"gate", "bogus"}, 2, "", "unknown gate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(context.Background(), tc.args, strings.NewReader(""), &out, &errb)
			if code != tc.wantCode {
				t.Fatalf("code=%d want=%d stdout=%q stderr=%q", code, tc.wantCode, out.String(), errb.String())
			}
			if tc.wantOut != "" && !strings.Contains(strings.ToLower(out.String()), strings.ToLower(tc.wantOut)) {
				t.Errorf("stdout=%q missing %q", out.String(), tc.wantOut)
			}
			if tc.wantErr != "" && !strings.Contains(errb.String(), tc.wantErr) {
				t.Errorf("stderr=%q missing %q", errb.String(), tc.wantErr)
			}
		})
	}
}

func TestResolveRepoRootFromSubdir(t *testing.T) {
	// Walk up from package dir to repo root.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	wantRoot := filepath.Clean(filepath.Join(wd, "..", "..", "..", ".."))
	subdir := filepath.Join(wantRoot, "alt-backend", "app")
	if _, err := os.Stat(subdir); err != nil {
		t.Skipf("subdir %s absent", subdir)
	}
	t.Chdir(subdir)
	got, err := resolveRepoRoot()
	if err != nil {
		t.Fatalf("resolveRepoRoot failed: %v", err)
	}
	if filepath.Clean(got) != wantRoot {
		t.Fatalf("resolveRepoRoot()=%q, want %q", got, wantRoot)
	}
}

func TestAdrReadReceiptSurvivesCompactAndClearsOnStartup(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	repo := filepath.Join(tmp, "repo")
	binDir := filepath.Join(tmp, "bin")
	for _, d := range []string{stateDir, repo, binDir} {
		if err := os.MkdirAll(d, fsperm.Dir); err != nil {
			t.Fatal(err)
		}
	}
	for _, gargs := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@example.com"},
		{"config", "commit.gpgsign", "false"},
	} {
		cmd := exec.Command("git", gargs...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", gargs, err, out)
		}
	}
	stubDocdag := filepath.Join(binDir, "docdag")
	if err := fsperm.WriteExecutable(stubDocdag, []byte("#!/bin/sh\necho 'OK: 0 docs, 0 typed edges, no cycles'\n")); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALT_ADR_PREFLIGHT_STATE_DIR", stateDir)
	t.Setenv("ALT_ADR_PREFLIGHT", "")
	t.Setenv("CLAUDE_PROJECT_DIR", repo)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	makeBash := func(agentID string) string {
		p := map[string]any{
			"hook_event_name": "PreToolUse",
			"tool_name":       "Bash",
			"cwd":             repo,
			"session_id":      "sess-e2e",
			"tool_input":      map[string]any{"command": "cat docs/ADR/000979.md"},
		}
		if agentID != "" {
			p["agent_id"] = agentID
		}
		raw, _ := json.Marshal(p)
		return string(raw)
	}
	makeStart := func(source string) string {
		raw, _ := json.Marshal(map[string]any{
			"hook_event_name": "SessionStart",
			"cwd":             repo,
			"session_id":      "sess-e2e",
			"source":          source,
		})
		return string(raw)
	}

	runCmd := func(cmdArgs []string, stdin string) int {
		var out, errb bytes.Buffer
		return run(context.Background(), cmdArgs, strings.NewReader(stdin), &out, &errb)
	}

	if rc := runCmd([]string{"guard-adr-read"}, makeBash("agent-a")); rc != 2 {
		t.Fatalf("agent-a initial hold rc=%d want 2", rc)
	}
	if rc := runCmd([]string{"guard-adr-read"}, makeBash("agent-b")); rc != 2 {
		t.Fatalf("agent-b initial hold rc=%d want 2", rc)
	}

	if rc := runCmd([]string{"preflight", "--hook"}, makeStart("compact")); rc != 0 {
		t.Fatalf("compact SessionStart rc=%d want 0", rc)
	}

	if rc := runCmd([]string{"guard-adr-read"}, makeBash("agent-a")); rc != 0 {
		t.Fatalf("agent-a after compact rc=%d want 0", rc)
	}
	if rc := runCmd([]string{"guard-adr-read"}, makeBash("agent-b")); rc != 0 {
		t.Fatalf("agent-b after compact rc=%d want 0", rc)
	}

	if rc := runCmd([]string{"preflight", "--hook"}, makeStart("startup")); rc != 0 {
		t.Fatalf("startup SessionStart rc=%d want 0", rc)
	}

	if rc := runCmd([]string{"guard-adr-read"}, makeBash("agent-a")); rc != 2 {
		t.Fatalf("agent-a after startup rc=%d want 2", rc)
	}
	if rc := runCmd([]string{"guard-adr-read"}, makeBash("agent-b")); rc != 2 {
		t.Fatalf("agent-b after startup rc=%d want 2", rc)
	}
}
