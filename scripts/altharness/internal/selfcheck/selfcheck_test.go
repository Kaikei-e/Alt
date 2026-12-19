package selfcheck

import (
	"alt/scripts/altharness/internal/fsperm"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestRealRepoPasses(t *testing.T) {
	root := findRepo(t)
	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--root", root}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "agent_harness_selfcheck: OK") || !strings.Contains(out, "codex_hooks=10") || !strings.Contains(out, "claude_hooks=15") || !strings.Contains(out, "agy_hooks=6") || !strings.Contains(out, "shared_blocks=2") {
		t.Fatalf("stdout=%s", out)
	}
}

func TestTitleRangeRejectsNumericPrefix(t *testing.T) {
	lines := []string{"# 失敗の型（FP-01 〜 FP-020）", ""}
	sections := []fpSection{{num: 1, nn: "01"}, {num: 2, nn: "02"}}
	var findings []Finding
	checkFPSequence(lines, sections, &findings)
	if len(findings) != 1 || !strings.Contains(findings[0].Message, "first-line title must contain 'FP-01 〜 FP-02'") {
		t.Fatalf("findings=%+v", findings)
	}
	exact := []string{"# 失敗の型（FP-01 〜 FP-02）"}
	findings = nil
	checkFPSequence(exact, sections, &findings)
	if len(findings) != 0 {
		t.Fatalf("exact title findings=%+v", findings)
	}
}

func TestJudgmentRatchetCeiling(t *testing.T) {
	root := findRepo(t)
	text, err := os.ReadFile(filepath.Join(root, ruleLedgerRel))
	if err != nil {
		t.Fatal(err)
	}
	if extractMaxJudgment(string(text)) != 6 {
		t.Fatalf("ledger ceiling=%d", extractMaxJudgment(string(text)))
	}
}

func TestStdlibGovernanceTOMLParser(t *testing.T) {
	val, found, err := parseGovernanceMaxJudgmentTOML("version = 1\n\n[governance]\nmax_judgment_rules = 6 # inline comment\n\n[targets.foo]\npython_noqa = 10\n")
	if err != nil || !found || val != 6 {
		t.Fatalf("got (%d, %v, %v), want (6, true, nil)", val, found, err)
	}
	_, found, err = parseGovernanceMaxJudgmentTOML("version = 1\n[other]\nmax_judgment_rules = 99\n")
	if err != nil || found {
		t.Fatalf("other section should not match: (%v, %v)", found, err)
	}
	_, _, err = parseGovernanceMaxJudgmentTOML("[broken\n")
	if err == nil {
		t.Fatalf("expected parse error for unclosed header")
	}
}

func TestCheckAgyHookFileSchema(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	script := filepath.Join(root, "scripts", "altharness", "alt-harness")
	if err := os.MkdirAll(filepath.Dir(script), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := fsperm.WriteExecutable(script, []byte("#!/usr/bin/env bash\n")); err != nil {
		t.Fatal(err)
	}

	// Reject Claude/Codex "hooks" wrapper.
	var findings []Finding
	checkAgyHookFile(root, ".agents/hooks.json", map[string]any{"hooks": map[string]any{}}, &findings)
	if len(findings) == 0 || !strings.Contains(findings[0].Message, `not a "hooks" wrapper`) {
		t.Fatalf("expected wrapper rejection, got %+v", findings)
	}

	// Reject grouped SessionStart (must be flat).
	findings = nil
	checkAgyHookFile(root, ".agents/hooks.json", map[string]any{
		"alt": map[string]any{
			"SessionStart": []any{
				map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo hi"}}},
			},
		},
	}, &findings)
	foundFlatErr := false
	for _, f := range findings {
		if strings.Contains(f.Message, "flat handler objects") {
			foundFlatErr = true
		}
	}
	if !foundFlatErr {
		t.Fatalf("expected flat SessionStart error, got %+v", findings)
	}
}

func TestCheckHookFileRejectsPreToolUseSwallow(t *testing.T) {
	root := t.TempDir()
	var findings []Finding
	cfg := map[string]any{
		"hooks": map[string]any{
			"PreToolUse": []any{
				map[string]any{
					"matcher": "Edit",
					"hooks": []any{
						map[string]any{
							"type":      "command",
							"onFailure": "block",
							"command":   `[ -f "$s" ] || exit 0; python3 "$s"`,
						},
						map[string]any{
							"type":      "command",
							"onFailure": "block",
							"command":   `python3 "$s" || true`,
						},
					},
				},
			},
		},
	}
	checkHookFile(root, ".claude/settings.json", cfg, true, &findings)
	swallows := 0
	for _, f := range findings {
		if f.ID == "H3" && strings.Contains(f.Message, "swallows failure") {
			swallows++
		}
	}
	if swallows != 2 {
		t.Fatalf("expected 2 H3 swallow findings, got %d (%+v)", swallows, findings)
	}
}

func TestAdrPreflightSkillWiringPassesSelfcheck(t *testing.T) {
	t.Parallel()
	root := findRepo(t)
	raw, err := os.ReadFile(filepath.Join(root, ".claude", "skills", "adr-preflight", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("(?s)```json\\s*(\\{.*?\\})\\s*```")
	m := re.FindSubmatch(raw)
	if len(m) < 2 {
		t.Fatalf("adr-preflight SKILL.md missing JSON wiring snippet")
	}
	var cfg map[string]any
	if err := json.Unmarshal(m[1], &cfg); err != nil {
		t.Fatalf("adr-preflight SKILL.md JSON invalid: %v", err)
	}
	hooksMap, ok := cfg["hooks"].(map[string]any)
	if !ok {
		t.Fatalf("SKILL.md snippet missing hooks object")
	}

	var findings []Finding
	sawPreToolUsePreflight := false
	for event, entries := range hooksMap {
		for _, pair := range iterHooks(entries) {
			cmd, _ := pair.hook["command"].(string)
			checkHookCommandRefs(root, "SKILL.md", cmd, &findings)
			if event == "PreToolUse" {
				if pair.hook["onFailure"] != "block" {
					findings = append(findings, Finding{"H3", "SKILL.md", `PreToolUse command hook lacks "onFailure": "block"`})
				}
				if strings.Contains(cmd, "|| exit 0") || strings.Contains(cmd, "|| true") {
					findings = append(findings, Finding{"H3", "SKILL.md", `PreToolUse command hook swallows failure`})
				}
				if sub, _, ok := extractAltHarnessCall(cmd); ok && sub == "preflight" {
					sawPreToolUsePreflight = true
				}
			}
		}
	}
	if len(findings) != 0 {
		t.Fatalf("SKILL.md wiring snippet produced selfcheck findings: %+v", findings)
	}
	if !sawPreToolUsePreflight {
		t.Fatalf("SKILL.md PreToolUse snippet did not wire alt-harness preflight")
	}
}

func TestExtractAltHarnessCallDirectAndVarIndirection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		cmd     string
		wantSub string
		wantOK  bool
	}{
		{
			name:    "direct quoted invocation",
			cmd:     `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" preflight --hook`,
			wantSub: "preflight",
			wantOK:  true,
		},
		{
			name:    "shell variable indirection",
			cmd:     `s="$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"; [ -x "$s" ] && "$s" preflight --hook`,
			wantSub: "preflight",
			wantOK:  true,
		},
		{
			name:    "bare invocation without subcommand",
			cmd:     `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"`,
			wantSub: "",
			wantOK:  true,
		},
		{
			name:    "unrelated command",
			cmd:     `echo hello`,
			wantSub: "",
			wantOK:  false,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sub, _, ok := extractAltHarnessCall(tc.cmd)
			if ok != tc.wantOK || sub != tc.wantSub {
				t.Fatalf("got (%q, %v), want (%q, %v)", sub, ok, tc.wantSub, tc.wantOK)
			}
		})
	}
}

func TestStopAndSubagentStopFailClosedHooks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bin := filepath.Join(root, "scripts", "altharness", "alt-harness")
	if err := os.MkdirAll(filepath.Dir(bin), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := fsperm.WriteExecutable(bin, []byte("#!/bin/sh\nexit 0\n")); err != nil {
		t.Fatal(err)
	}

	newClaudeStop := `s="$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf 'BLOCKED: alt-harness binary missing at %s\n' "$s" >&2; exit 2; }; "$s" lint-changed --hook`
	newClaudeSub := `s="$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf 'BLOCKED: alt-harness binary missing at %s\n' "$s" >&2; exit 2; }; "$s" harness-run subagent-stop`
	oldClaudeStop := `s="$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"; [ -x "$s" ] || exit 0; "$s" lint-changed --hook`
	oldClaudeSub := `s="$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"; [ -x "$s" ] || exit 0; "$s" harness-run subagent-stop`

	newCodexStop := `r=$(git rev-parse --show-toplevel 2>/dev/null) && [ -n "$r" ] || { printf 'BLOCKED: git rev-parse --show-toplevel failed\n' >&2; exit 2; }; s="$r/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf 'BLOCKED: alt-harness binary missing at %s\n' "$s" >&2; exit 2; }; "$s" lint-changed --hook`
	oldCodexStop := `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" lint-changed --hook`

	newAgyStop := `r=$(git rev-parse --show-toplevel 2>/dev/null) || r=$PWD; [ -n "$r" ] || r=$PWD; s="$r/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf '{"decision":"allow","reason":"BLOCKED: alt-harness binary missing at %s"}\n' "$s"; exit 0; }; "$s" agy-hook stop`
	loopingAgyStop := `r=$(git rev-parse --show-toplevel 2>/dev/null) && [ -n "$r" ] || { printf '{"decision":"continue","reason":"BLOCKED: git rev-parse --show-toplevel failed"}\n'; exit 0; }; s="$r/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf '{"decision":"continue","reason":"BLOCKED: alt-harness binary missing at %s"}\n' "$s"; exit 0; }; "$s" agy-hook stop`
	gitContinueAgyStop := `r=$(git rev-parse --show-toplevel 2>/dev/null) && [ -n "$r" ] || { printf '{"decision":"continue","reason":"BLOCKED: git rev-parse --show-toplevel failed"}\n'; exit 0; }; s="$r/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf '{"decision":"allow","reason":"BLOCKED: alt-harness binary missing at %s"}\n' "$s"; exit 0; }; "$s" agy-hook stop`
	oldAgyStop := `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" agy-hook stop`

	claudeBase := func(stopCmd, subCmd string) map[string]any {
		return map[string]any{
			"hooks": map[string]any{
				"PreToolUse": []any{
					map[string]any{"matcher": "Bash", "hooks": []any{
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" guard-ops`},
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" guard-exec`},
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" guard-adr-read`},
					}},
					map[string]any{"matcher": "Edit|Write", "hooks": []any{
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" guard-protected`},
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" guard-event-time`},
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" guard-scope`},
						map[string]any{"type": "command", "onFailure": "block", "command": `"$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness" preflight --hook`},
					}},
				},
				"Stop":         []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": stopCmd}}}},
				"SubagentStop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": subCmd}}}},
			},
		}
	}

	var findings []Finding
	checkHookFile(root, ".claude/settings.json", claudeBase(newClaudeStop, newClaudeSub), true, &findings)
	if len(findings) != 0 {
		t.Fatalf("new Claude Stop/SubagentStop lines should pass, got %+v", findings)
	}

	findings = nil
	checkHookFile(root, ".claude/settings.json", claudeBase(oldClaudeStop, newClaudeSub), true, &findings)
	if len(findings) == 0 {
		t.Fatalf("old silent Claude Stop line must be rejected")
	}

	findings = nil
	checkHookFile(root, ".claude/settings.json", claudeBase(newClaudeStop, oldClaudeSub), true, &findings)
	if len(findings) == 0 {
		t.Fatalf("old silent Claude SubagentStop line must be rejected")
	}

	codexBase := func(stopCmd string) map[string]any {
		return map[string]any{
			"hooks": map[string]any{
				"PreToolUse": []any{
					map[string]any{"matcher": "Bash", "hooks": []any{
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" guard-ops --on-match deny`},
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" guard-exec`},
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" guard-adr-read`},
					}},
					map[string]any{"matcher": "apply_patch|Edit|Write", "hooks": []any{
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" guard-protected`},
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" guard-event-time`},
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" guard-scope`},
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" preflight --hook`},
					}},
				},
				"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": stopCmd}}}},
			},
		}
	}

	findings = nil
	checkHookFile(root, ".codex/hooks.json", codexBase(newCodexStop), false, &findings)
	if len(findings) != 0 {
		t.Fatalf("new Codex Stop line should pass, got %+v", findings)
	}

	findings = nil
	checkHookFile(root, ".codex/hooks.json", codexBase(oldCodexStop), false, &findings)
	if len(findings) == 0 {
		t.Fatalf("old unguarded Codex Stop line must be rejected")
	}

	agyBase := func(stopCmd string) map[string]any {
		return map[string]any{
			"alt-agent-harness": map[string]any{
				"SessionStart": []any{map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" agy-hook session-start`}},
				"PreToolUse": []any{
					map[string]any{"matcher": "run_command|Bash|shell", "hooks": []any{
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" agy-hook pre-shell`},
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" agy-hook pre-adr-read`},
					}},
					map[string]any{"matcher": "write_file|edit_file", "hooks": []any{
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" agy-hook pre-edit`},
					}},
				},
				"PostToolUse": []any{
					map[string]any{"matcher": "write_file|edit_file", "hooks": []any{
						map[string]any{"type": "command", "command": `"$(git rev-parse --show-toplevel)/scripts/altharness/alt-harness" agy-hook post-edit`},
					}},
				},
				"Stop": []any{map[string]any{"type": "command", "command": stopCmd}},
			},
		}
	}

	findings = nil
	checkAgyHookFile(root, ".agents/hooks.json", agyBase(newAgyStop), &findings)
	if len(findings) != 0 {
		t.Fatalf("new agy Stop line should pass, got %+v", findings)
	}

	findings = nil
	checkAgyHookFile(root, ".agents/hooks.json", agyBase(oldAgyStop), &findings)
	if len(findings) == 0 {
		t.Fatalf("old unguarded agy Stop line must be rejected")
	}

	findings = nil
	checkAgyHookFile(root, ".agents/hooks.json", agyBase(loopingAgyStop), &findings)
	if len(findings) == 0 {
		t.Fatalf("agy Stop line emitting decision continue from shell must be rejected")
	}

	findings = nil
	checkAgyHookFile(root, ".agents/hooks.json", agyBase(gitContinueAgyStop), &findings)
	if len(findings) == 0 {
		t.Fatalf("agy Stop line emitting decision continue on git failure must be rejected")
	}
}

func TestRealAgyHooksConfigPassesCheckAgyHookFile(t *testing.T) {
	t.Parallel()
	root := findRepo(t)
	var findings []Finding
	cfg := loadHookConfig(filepath.Join(root, ".agents", "hooks.json"), ".agents/hooks.json", &findings)
	if cfg == nil {
		t.Fatalf("failed to load .agents/hooks.json: %+v", findings)
	}
	spec, _ := cfg["alt-agent-harness"].(map[string]any)
	stops, _ := spec["Stop"].([]any)
	if len(stops) == 0 {
		t.Fatalf("missing Stop hook in .agents/hooks.json")
	}
	stopEntry, _ := stops[0].(map[string]any)
	stopCmd, _ := stopEntry["command"].(string)
	if strings.Contains(stopCmd, `"decision":"continue"`) {
		t.Fatalf(".agents/hooks.json Stop hook must not emit decision continue from shell: %s", stopCmd)
	}
	checkAgyHookFile(root, ".agents/hooks.json", cfg, &findings)
	if len(findings) != 0 {
		t.Fatalf(".agents/hooks.json failed selfcheck: %+v", findings)
	}
}

func TestStopHookShellCommandsBlockAtRuntime(t *testing.T) {
	t.Parallel()
	missingRoot := t.TempDir()

	claudeCmd := `s="$CLAUDE_PROJECT_DIR/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf 'BLOCKED: alt-harness binary missing at %s\n' "$s" >&2; exit 2; }; "$s" lint-changed --hook`
	cmd := exec.Command("sh", "-c", claudeCmd)
	cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+missingRoot)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(errBuf.String(), "BLOCKED: alt-harness binary missing at "+missingRoot) {
		t.Fatalf("claude missing binary want exit 2 with BLOCKED, got err=%v stderr=%q", err, errBuf.String())
	}

	codexCmd := `r=$(git rev-parse --show-toplevel 2>/dev/null) && [ -n "$r" ] || { printf 'BLOCKED: git rev-parse --show-toplevel failed\n' >&2; exit 2; }; s="$r/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf 'BLOCKED: alt-harness binary missing at %s\n' "$s" >&2; exit 2; }; "$s" lint-changed --hook`
	cmd = exec.Command("sh", "-c", codexCmd)
	cmd.Dir = missingRoot
	out.Reset()
	errBuf.Reset()
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err = cmd.Run()
	if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(errBuf.String(), "BLOCKED:") {
		t.Fatalf("codex outside git repo want exit 2 with BLOCKED, got err=%v stderr=%q", err, errBuf.String())
	}

	agyCmd := `r=$(git rev-parse --show-toplevel 2>/dev/null) || r=$PWD; [ -n "$r" ] || r=$PWD; s="$r/scripts/altharness/alt-harness"; [ -x "$s" ] || { printf '{"decision":"allow","reason":"BLOCKED: alt-harness binary missing at %s"}\n' "$s"; exit 0; }; "$s" agy-hook stop`
	cmd = exec.Command("sh", "-c", agyCmd)
	cmd.Dir = missingRoot
	out.Reset()
	errBuf.Reset()
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("agy outside git repo with missing binary must exit 0, got err=%v", err)
	}
	var dec map[string]string
	if err := json.Unmarshal(out.Bytes(), &dec); err != nil || dec["decision"] == "continue" || !strings.Contains(dec["reason"], "BLOCKED: alt-harness binary missing at "+filepath.Join(missingRoot, "scripts", "altharness", "alt-harness")) {
		t.Fatalf("agy missing binary want non-continuing BLOCKED JSON, got %q (err=%v)", out.String(), err)
	}

	// Verify fallback to $PWD invokes alt-harness when git fails or outputs empty string.
	fallbackRoot := t.TempDir()
	stubBin := filepath.Join(fallbackRoot, "scripts", "altharness", "alt-harness")
	if err := os.MkdirAll(filepath.Dir(stubBin), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := fsperm.WriteExecutable(stubBin, []byte("#!/bin/sh\nprintf '{\"decision\":\"allow\",\"invoked\":\"%s\"}\\n' \"$*\"\n")); err != nil {
		t.Fatal(err)
	}
	emptyGitDir := t.TempDir()
	if err := fsperm.WriteExecutable(filepath.Join(emptyGitDir, "git"), []byte("#!/bin/sh\nexit 0\n")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
	}{
		{"git missing", t.TempDir()},
		{"git empty output", emptyGitDir},
	} {
		cmd = exec.Command("sh", "-c", agyCmd)
		cmd.Dir = fallbackRoot
		cmd.Env = []string{"PATH=" + tc.path + ":/usr/bin:/bin", "PWD=" + fallbackRoot}
		out.Reset()
		errBuf.Reset()
		cmd.Stdout = &out
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			t.Fatalf("%s: agy fallback failed: err=%v stderr=%q", tc.name, err, errBuf.String())
		}
		var got map[string]string
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got["invoked"] != "agy-hook stop" {
			t.Fatalf("%s: expected fallback to invoke agy-hook stop, got %q (err=%v)", tc.name, out.String(), err)
		}
	}
}

func findRepo(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "scripts", "altharness", "alt-harness")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repo not found")
		}
		dir = parent
	}
}
