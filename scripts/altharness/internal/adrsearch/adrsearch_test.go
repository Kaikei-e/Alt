package adrsearch

import (
	"alt/scripts/altharness/internal/fsperm"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMain(m *testing.M) {
	if os.Getenv("ALT_ADRSEARCH_STUB_MODE") == "1" {
		os.Exit(runDocdagStub(os.Args[1:]))
	}
	os.Exit(m.Run())
}

type stubCfg struct {
	ExitCode      int    `json:"exit_code"`
	Stdout        string `json:"stdout"`
	Stderr        string `json:"stderr"`
	QueryExitCode int    `json:"query_exit_code"`
	QueryStdout   string `json:"query_stdout"`
	QueryStderr   string `json:"query_stderr"`
	LogPath       string `json:"log_path"`
}

func runDocdagStub(args []string) int {
	cfgPath := os.Getenv("ALT_ADRSEARCH_STUB_CFG")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "stub config read error: %v\n", err)
		return 2
	}
	var cfg stubCfg
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "stub config json error: %v\n", err)
		return 2
	}
	if cfg.LogPath != "" {
		cwd, _ := os.Getwd()
		line, _ := json.Marshal(map[string]any{"argv": args, "cwd": cwd})
		if f, err := os.OpenFile(cfg.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	if len(args) == 3 && args[0] == "export" && args[1] == "--format" && args[2] == "json" {
		fmt.Fprint(os.Stdout, cfg.Stdout)
		fmt.Fprint(os.Stderr, cfg.Stderr)
		return cfg.ExitCode
	}
	if len(args) == 4 && args[0] == "query" && args[1] == "--binding" && args[2] == "--format" && args[3] == "json" {
		qout := cfg.QueryStdout
		if qout == "" && cfg.QueryExitCode == 0 {
			qout = "[]"
		}
		fmt.Fprint(os.Stdout, qout)
		fmt.Fprint(os.Stderr, cfg.QueryStderr)
		return cfg.QueryExitCode
	}
	fmt.Fprintf(os.Stderr, "unexpected docdag args: %v\n", args)
	return 2
}

type searchFixture struct {
	t       *testing.T
	tmpRoot string
	repo    string
	binDir  string
	cfgPath string
	logPath string
}

func newSearchFixture(t *testing.T) *searchFixture {
	t.Helper()
	rawTmp := t.TempDir()
	tmpRoot, err := filepath.EvalSymlinks(rawTmp)
	if err != nil {
		tmpRoot = rawTmp
	}
	f := &searchFixture{
		t:       t,
		tmpRoot: tmpRoot,
		repo:    filepath.Join(tmpRoot, "repo"),
		binDir:  filepath.Join(tmpRoot, "bin"),
		cfgPath: filepath.Join(tmpRoot, "stub_cfg.json"),
		logPath: filepath.Join(tmpRoot, "stub_log.jsonl"),
	}
	for _, d := range []string{f.repo, f.binDir, filepath.Join(f.repo, "docs", "ADR"), filepath.Join(f.repo, "sub", "dir")} {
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
		cmd.Dir = f.repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", gargs, err, out)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nALT_ADRSEARCH_STUB_MODE=1 ALT_ADRSEARCH_STUB_CFG=%q exec %q \"$@\"\n", f.cfgPath, exe)
	if err := fsperm.WriteExecutable(filepath.Join(f.binDir, "docdag"), []byte(script)); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *searchFixture) writeADR(id, body string) string {
	f.t.Helper()
	rel := fmt.Sprintf("docs/ADR/%s.md", id)
	full := filepath.Join(f.repo, filepath.FromSlash(rel))
	if err := os.WriteFile(full, []byte(body), fsperm.File); err != nil {
		f.t.Fatal(err)
	}
	return rel
}

func (f *searchFixture) setExport(payload any) {
	f.t.Helper()
	f.setExportAndBinding(payload, nil)
}

func (f *searchFixture) setExportAndBinding(payload any, bindingIDs []string) {
	f.t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	rows := make([]map[string]string, 0, len(bindingIDs))
	for _, id := range bindingIDs {
		rows = append(rows, map[string]string{"id": id})
	}
	qraw, err := json.Marshal(rows)
	if err != nil {
		f.t.Fatal(err)
	}
	f.setStub(stubCfg{Stdout: string(raw), QueryStdout: string(qraw), LogPath: f.logPath})
}

func (f *searchFixture) setStub(cfg stubCfg) {
	f.t.Helper()
	cfg.LogPath = f.logPath
	raw, err := json.Marshal(cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.cfgPath, raw, fsperm.File); err != nil {
		f.t.Fatal(err)
	}
}

func (f *searchFixture) run(args []string, cwd string, pathVal string) (int, string, string) {
	f.t.Helper()
	f.t.Setenv("GIT_CEILING_DIRECTORIES", f.tmpRoot)
	if pathVal != "" {
		f.t.Setenv("PATH", pathVal)
	} else {
		f.t.Setenv("PATH", f.binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	if cwd == "" {
		cwd = f.repo
	}
	f.t.Chdir(cwd)
	var out, errb bytes.Buffer
	code := Run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func (f *searchFixture) pathWithoutDocdag() string {
	f.t.Helper()
	empty := filepath.Join(f.tmpRoot, "no_docdag_bin")
	if err := os.MkdirAll(empty, fsperm.Dir); err != nil {
		f.t.Fatal(err)
	}
	gitBin, err := exec.LookPath("git")
	if err != nil {
		f.t.Fatal(err)
	}
	link := filepath.Join(empty, "git")
	if _, err := os.Lstat(link); os.IsNotExist(err) {
		if err := os.Symlink(gitBin, link); err != nil {
			f.t.Fatal(err)
		}
	}
	return empty
}

func TestSearchBasicOrderAndFormatting(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "line 1\nSingleflight token here\n")
	p2 := f.writeADR("000002", "singleflight line A\nno match\nsingleflight line B\n")
	p3 := f.writeADR("000003", "nothing relevant\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "First", "status": "accepted", "path": p1},
			{"id": "000002", "title": "Second", "status": "accepted", "path": p2},
			{"id": "000003", "title": "Third", "status": "accepted", "path": p3},
		},
		"links": []map[string]any{},
	})

	// Case-sensitive matches only 000002.
	code, out, errb := f.run([]string{"singleflight"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q out=%q", code, errb, out)
	}
	want := "# 1 of 3 ADRs match (0 binding); every ADR was searched. -l prints headers only.\n000002 [accepted] Second\n  1: singleflight line A\n  3: singleflight line B\n"
	if out != want {
		t.Fatalf("out:\ngot:  %q\nwant: %q", out, want)
	}

	// -i matches both, newest id first.
	code, out, errb = f.run([]string{"-i", "singleflight"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("-i code=%d err=%q", code, errb)
	}
	wantI := "# 2 of 3 ADRs match (0 binding); every ADR was searched. -l prints headers only.\n000002 [accepted] Second\n  1: singleflight line A\n  3: singleflight line B\n000001 [accepted] First\n  2: Singleflight token here\n"
	if out != wantI {
		t.Fatalf("-i out:\ngot:  %q\nwant: %q", out, wantI)
	}

	// -l prints headers only and omits the -l hint.
	code, out, errb = f.run([]string{"-l", "-i", "singleflight"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("-l code=%d err=%q", code, errb)
	}
	wantList := "# 2 of 3 ADRs match (0 binding); every ADR was searched.\n000002 [accepted] Second\n000001 [accepted] First\n"
	if out != wantList {
		t.Fatalf("-l out:\ngot:  %q\nwant: %q", out, wantList)
	}
}

func TestSearchEscapedPipeAlternation(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "alpha only\n")
	p2 := f.writeADR("000002", "beta only\n")
	p3 := f.writeADR("000003", "gamma only\n")
	p4 := f.writeADR("000004", `literal \| here`+"\n")
	p5 := f.writeADR("000005", `escaped backslash \ here`+"\n")
	p6 := f.writeADR("000006", "literal | here\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Alpha", "status": "accepted", "path": p1},
			{"id": "000002", "title": "Beta", "status": "accepted", "path": p2},
			{"id": "000003", "title": "Gamma", "status": "accepted", "path": p3},
			{"id": "000004", "title": "LitPipe", "status": "accepted", "path": p4},
			{"id": "000005", "title": "Backslash", "status": "accepted", "path": p5},
			{"id": "000006", "title": "SinglePipe", "status": "accepted", "path": p6},
		},
		"links": []map[string]any{},
	})

	const wantNote = `note: read "\|" as alternation; use [|] for a literal pipe`

	// Multiple \| rewrite to alternation, note printed once.
	code, out, errb := f.run([]string{"-l", `alpha\|beta\|gamma`}, "", "")
	if code != 0 {
		t.Fatalf("code=%d err=%q out=%q", code, errb, out)
	}
	wantOut := "# 3 of 6 ADRs match (0 binding); every ADR was searched.\n000003 [accepted] Gamma\n000002 [accepted] Beta\n000001 [accepted] Alpha\n"
	if out != wantOut {
		t.Fatalf("out:\ngot:  %q\nwant: %q", out, wantOut)
	}
	if strings.Count(errb, wantNote) != 1 {
		t.Fatalf("expected note once on stderr, got %q", errb)
	}

	// No match prints note AND shows the original pattern as typed with searched count.
	code, out, errb = f.run([]string{`missingA\|missingB`}, "", "")
	if code != 1 || out != "" {
		t.Fatalf("no match code=%d out=%q err=%q", code, out, errb)
	}
	if strings.Count(errb, wantNote) != 1 || !strings.Contains(errb, `no ADR matches missingA\|missingB (6 ADRs searched)`) {
		t.Fatalf("no match stderr=%q", errb)
	}

	// Preceding escaped backslash \\| is NOT an escaped pipe (stays literal backslash | alt).
	code, out, errb = f.run([]string{"-l", `\\|alpha`}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf(`\\| code=%d err=%q out=%q`, code, errb, out)
	}
	if !strings.Contains(out, "000005 [accepted] Backslash") || !strings.Contains(out, "000001 [accepted] Alpha") {
		t.Fatalf(`\\| unexpected out=%q`, out)
	}

	// [\|] stays untouched (matches single literal pipe, no note).
	code, out, errb = f.run([]string{"-l", `literal [\|] here`}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf(`[\|] code=%d err=%q out=%q`, code, errb, out)
	}
	if out != "# 1 of 6 ADRs match (0 binding); every ADR was searched.\n000006 [accepted] SinglePipe\n" {
		t.Fatalf(`[\|] got %q, want only 000006`, out)
	}
}

func TestSearchEscapedPipeEdgeCases(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "a[b only\n")
	p2 := f.writeADR("000002", "c-token\n")
	p3 := f.writeADR("000003", `x\ only`+"\n")
	p4 := f.writeADR("000004", "z-token\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Bracket", "status": "accepted", "path": p1},
			{"id": "000002", "title": "CToken", "status": "accepted", "path": p2},
			{"id": "000003", "title": "Slash", "status": "accepted", "path": p3},
			{"id": "000004", "title": "ZToken", "status": "accepted", "path": p4},
		},
		"links": []map[string]any{},
	})

	// Escaped bracket \[ does not start a character class, so \| still rewrites.
	code, out, errb := f.run([]string{"-l", `a\[b\|c-token`}, "", "")
	if code != 0 || !strings.Contains(errb, `note: read "\|" as alternation`) {
		t.Fatalf(`\[ code=%d err=%q out=%q`, code, errb, out)
	}
	if !strings.Contains(out, "000001") || !strings.Contains(out, "000002") {
		t.Fatalf(`\[ out=%q`, out)
	}

	// \\\| (escaped backslash + escaped pipe) rewrites the pipe.
	code, out, errb = f.run([]string{"-l", `x\\\|z-token`}, "", "")
	if code != 0 || !strings.Contains(errb, `note: read "\|" as alternation`) {
		t.Fatalf(`\\\| code=%d err=%q out=%q`, code, errb, out)
	}
	if !strings.Contains(out, "000003") || !strings.Contains(out, "000004") {
		t.Fatalf(`\\\| out=%q`, out)
	}

	// []\|] and [^]\|] treat leading ] as literal inside character class.
	for _, pat := range []string{`[]\|]`, `[^]\|]`} {
		code, _, errb := f.run([]string{"-l", pat}, "", "")
		if strings.Contains(errb, `note: read "\|"`) {
			t.Errorf("pattern %q should stay untouched (no note), code=%d err=%q", pat, code, errb)
		}
		if code != 0 && code != 1 {
			t.Errorf("pattern %q unexpected code=%d err=%q", pat, code, errb)
		}
	}
}

func TestSearchCombinedAndTrailingFlagsAndDoubleDash(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "Alpha line\n-dash-flag\n-l literal\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Flags", "status": "accepted", "path": p1},
		},
		"links": []map[string]any{},
	})

	for _, args := range [][]string{
		{"-il", "alpha"},
		{"-li", "alpha"},
		{"alpha", "-il"},
		{"alpha", "-l", "-i"},
		{"-i", "alpha", "-l"},
	} {
		code, out, errb := f.run(args, "", "")
		if code != 0 || errb != "" || out != "# 1 of 1 ADRs match (0 binding); every ADR was searched.\n000001 [accepted] Flags\n" {
			t.Errorf("args=%v: code=%d out=%q err=%q", args, code, out, errb)
		}
	}

	// -- ends flag parsing so pattern may start with a dash.
	code, out, errb := f.run([]string{"-l", "--", "-dash-flag"}, "", "")
	if code != 0 || errb != "" || out != "# 1 of 1 ADRs match (0 binding); every ADR was searched.\n000001 [accepted] Flags\n" {
		t.Fatalf("-- -dash-flag: code=%d out=%q err=%q", code, out, errb)
	}
	code, out, errb = f.run([]string{"--", "-l"}, "", "")
	if code != 0 || errb != "" || !strings.Contains(out, "  3: -l literal\n") {
		t.Fatalf("-- -l: code=%d out=%q err=%q", code, out, errb)
	}

	// -h and --help print usage with exit 0.
	for _, helpArg := range []string{"-h", "--help"} {
		code, out, errb := f.run([]string{helpArg}, "", "")
		if code != 0 || errb != "" || !strings.Contains(out, "usage: alt-harness adr-search") {
			t.Errorf("%s: code=%d out=%q err=%q", helpArg, code, out, errb)
		}
	}

	// Unknown short/combined/long flags exit 2 with usage.
	for _, badArgs := range [][]string{
		{"-x", "alpha"},
		{"-ix", "alpha"},
		{"alpha", "-x"},
		{"--bogus", "alpha"},
	} {
		code, _, errb := f.run(badArgs, "", "")
		if code != 2 || !strings.Contains(errb, "usage: alt-harness adr-search") {
			t.Errorf("bad args=%v: code=%d err=%q", badArgs, code, errb)
		}
	}
}

func TestRewriteEscapedPipe(t *testing.T) {
	cases := []struct {
		in      string
		wantOut string
		wantChg bool
	}{
		{`a\|b`, `a|b`, true},
		{`a\\|b`, `a\\|b`, false},
		{`a\\\|b`, `a\\|b`, true},
		{`[\|]`, `[\|]`, false},
		{`[]\|]`, `[]\|]`, false},
		{`[^]\|]`, `[^]\|]`, false},
		{`[^^]\|x`, `[^^]|x`, true},
		{`[[:alpha:]\|]`, `[[:alpha:]\|]`, false},
		{`[[:alpha:][]\|x`, `[[:alpha:][]|x`, true},
		{`\Q\|\E`, `\Q\|\E`, false},
		{`\Q[\E\|x`, `\Q[\E|x`, true},
		{`\[a\|b`, `\[a|b`, true},
	}
	for _, tc := range cases {
		gotOut, gotChg := rewriteEscapedPipe(tc.in)
		if gotOut != tc.wantOut || gotChg != tc.wantChg {
			t.Errorf("rewriteEscapedPipe(%q) = (%q, %v), want (%q, %v)", tc.in, gotOut, gotChg, tc.wantOut, tc.wantChg)
		}
	}
}

func TestSearchSupersessionBindingAndCycles(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "needle old\n")
	p2 := f.writeADR("000002", "needle mid\n")
	p3 := f.writeADR("000003", "needle leaf\n")
	p4 := f.writeADR("000004", "needle proposed\n")
	p5 := f.writeADR("000005", "needle forkA\n")
	p6 := f.writeADR("000006", "needle forkB\n")
	p7 := f.writeADR("000007", "needle accepted-but-targeted\n")
	p8 := f.writeADR("000008", "needle cycleA\n")
	p9 := f.writeADR("000009", "needle cycleB\n")
	p10 := f.writeADR("000010", "needle withdrawn-parent\n")
	p11 := f.writeADR("000011", "needle withdrawn-child\n")
	p12 := f.writeADR("000012", "needle missing-parent\n")
	p13 := f.writeADR("000013", "needle mixed-parent\n")
	p14 := f.writeADR("000014", "needle mixed-current\n")
	p15 := f.writeADR("000015", "needle mixed-pending\n")
	p970 := f.writeADR("000970", "needle fsrs-old\n")
	p974 := f.writeADR("000974", "needle fsrs-proposed\n")

	exportPayload := map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Old", "status": "superseded", "path": p1},
			{"id": "000002", "title": "Mid", "status": "superseded", "path": p2},
			{"id": "000003", "title": "Leaf", "status": "accepted", "path": p3},
			{"id": "000004", "title": "Draft", "status": "proposed", "path": p4},
			{"id": "000005", "title": "ForkA", "status": "accepted", "path": p5},
			{"id": "000006", "title": "ForkB", "status": "accepted", "path": p6},
			{"id": "000007", "title": "Target", "status": "accepted", "path": p7},
			{"id": "000008", "title": "CycleA", "status": "superseded", "path": p8},
			{"id": "000009", "title": "CycleB", "status": "superseded", "path": p9},
			{"id": "000010", "title": "WithdrawnParent", "status": "superseded", "path": p10},
			{"id": "000011", "title": "WithdrawnChild", "status": "withdrawn", "path": p11},
			{"id": "000012", "title": "MissingParent", "status": "superseded", "path": p12},
			{"id": "000013", "title": "MixedParent", "status": "superseded", "path": p13},
			{"id": "000014", "title": "MixedCurrent", "status": "accepted", "path": p14},
			{"id": "000015", "title": "MixedPending", "status": "proposed", "path": p15},
			{"id": "000970", "title": "FSRSOld", "status": "superseded", "path": p970},
			{"id": "000974", "title": "FSRSProposed", "status": "proposed", "path": p974},
		},
		"links": []map[string]any{
			{"source": "000002", "target": "000001", "type": "supersedes"},
			{"source": "000003", "target": "000002", "type": "supersedes"},
			{"source": "000005", "target": "000007", "type": "supersedes"},
			{"source": "000006", "target": "000007", "type": "supersedes"},
			{"source": "000008", "target": "000009", "type": "supersedes"},
			{"source": "000009", "target": "000008", "type": "supersedes"},
			{"source": "000011", "target": "000010", "type": "supersedes"},
			{"source": "000099", "target": "000012", "type": "supersedes"},
			{"source": "000014", "target": "000013", "type": "supersedes"},
			{"source": "000015", "target": "000013", "type": "supersedes"},
			{"source": "000974", "target": "000970", "type": "supersedes"},
			{"source": "000004", "target": "000003", "type": "depends-on"},
		},
	}
	f.setExportAndBinding(exportPayload, []string{"000003", "000005", "000006", "000014"})

	code, out, errb := f.run([]string{"-l", "needle"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	wantAll := strings.Join([]string{
		"# 17 of 17 ADRs match (4 binding); every ADR was searched.",
		"000974 [proposed] FSRSProposed",
		"000970 [superseded] FSRSOld -> pending: 000974 [proposed]",
		"000015 [proposed] MixedPending",
		"000014 [accepted] MixedCurrent",
		"000013 [superseded] MixedParent -> current: 000014 -> pending: 000015 [proposed]",
		"000012 [superseded] MissingParent -> pending: 000099 [missing]",
		"000011 [withdrawn] WithdrawnChild",
		"000010 [superseded] WithdrawnParent -> pending: 000011 [withdrawn]",
		"000009 [superseded] CycleB",
		"000008 [superseded] CycleA",
		"000007 [accepted] Target -> current: 000005, 000006",
		"000006 [accepted] ForkB",
		"000005 [accepted] ForkA",
		"000004 [proposed] Draft",
		"000003 [accepted] Leaf",
		"000002 [superseded] Mid -> current: 000003",
		"000001 [superseded] Old -> current: 000003",
	}, "\n") + "\n"
	if out != wantAll {
		t.Fatalf("out:\ngot:\n%s\nwant:\n%s", out, wantAll)
	}

	// --binding uses docdag query --binding ID set directly.
	code, out, errb = f.run([]string{"-l", "--binding", "needle"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("--binding code=%d err=%q", code, errb)
	}
	wantBinding := "# 4 of 4 ADRs match (4 binding); every binding ADR was searched.\n000014 [accepted] MixedCurrent\n000006 [accepted] ForkB\n000005 [accepted] ForkA\n000003 [accepted] Leaf\n"
	if out != wantBinding {
		t.Fatalf("--binding out:\ngot:  %q\nwant: %q", out, wantBinding)
	}

	// --binding without -l includes the -l hint in the summary line.
	code, out, errb = f.run([]string{"--binding", "needle"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("--binding full code=%d err=%q", code, errb)
	}
	wantBindingFull := strings.Join([]string{
		"# 4 of 4 ADRs match (4 binding); every binding ADR was searched. -l prints headers only.",
		"000014 [accepted] MixedCurrent",
		"  1: needle mixed-current",
		"000006 [accepted] ForkB",
		"  1: needle forkB",
		"000005 [accepted] ForkA",
		"  1: needle forkA",
		"000003 [accepted] Leaf",
		"  1: needle leaf",
	}, "\n") + "\n"
	if out != wantBindingFull {
		t.Fatalf("--binding full out:\ngot:  %q\nwant: %q", out, wantBindingFull)
	}

	// Failing docdag query call exits 2.
	exportRaw, err := json.Marshal(exportPayload)
	if err != nil {
		t.Fatal(err)
	}
	f.setStub(stubCfg{Stdout: string(exportRaw), QueryExitCode: 1, QueryStderr: "query boom\n"})
	code, out, errb = f.run([]string{"-l", "needle"}, "", "")
	if code != 2 || out != "" || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("failing query: code=%d out=%q err=%q", code, out, errb)
	}
}

func TestSearchWindowedTruncationAndMoreLine(t *testing.T) {
	f := newSearchFixture(t)
	exact200 := "exact_" + strings.Repeat("あ", 194)
	nearStart := "HEADMATCH" + strings.Repeat("い", 260)
	middle := strings.Repeat("う", 220) + "MIDMATCH" + strings.Repeat("え", 220)
	nearEnd := strings.Repeat("お", 280) + "TAILMATCH"
	lines := []string{
		exact200,
		nearStart,
		middle,
		nearEnd,
		"MATCH extra 5",
		"MATCH extra 6",
		"MATCH extra 7",
	}
	p1 := f.writeADR("000010", strings.Join(lines, "\n")+"\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000010", "title": "Long", "status": "accepted", "path": p1},
		},
		"links": []map[string]any{},
	})

	code, out, errb := f.run([]string{"exact_|MATCH"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	if !utf8.ValidString(out) {
		t.Fatalf("output contains invalid UTF-8: %q", out)
	}
	outLines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(outLines) != 8 {
		t.Fatalf("expected summary + header + 5 matches + more line (8 lines), got %d:\n%s", len(outLines), out)
	}
	if outLines[0] != "# 1 of 1 ADRs match (0 binding); every ADR was searched. -l prints headers only." {
		t.Fatalf("summary line=%q", outLines[0])
	}

	// Line 1: exactly 200 runes, unchanged (no ellipsis).
	got1 := strings.TrimPrefix(outLines[2], "  1: ")
	if got1 != exact200 {
		t.Errorf("200-rune line altered: len=%d", len([]rune(got1)))
	}

	// Line 2: match near start -> no leading ellipsis, trailing ellipsis, 200 inner runes.
	got2 := strings.TrimPrefix(outLines[3], "  2: ")
	if strings.HasPrefix(got2, "…") || !strings.HasSuffix(got2, "…") || !strings.Contains(got2, "HEADMATCH") {
		t.Errorf("near-start window wrong: %q", got2)
	}
	if n := len([]rune(strings.TrimSuffix(got2, "…"))); n != 200 {
		t.Errorf("near-start inner rune count=%d want 200", n)
	}

	// Line 3: match in middle -> both ellipses, match visible, 200 inner runes.
	got3 := strings.TrimPrefix(outLines[4], "  3: ")
	if !strings.HasPrefix(got3, "…") || !strings.HasSuffix(got3, "…") || !strings.Contains(got3, "MIDMATCH") {
		t.Errorf("middle window wrong: %q", got3)
	}
	if n := len([]rune(strings.TrimSuffix(strings.TrimPrefix(got3, "…"), "…"))); n != 200 {
		t.Errorf("middle inner rune count=%d want 200", n)
	}

	// Line 4: match near end -> leading ellipsis, no trailing ellipsis, match visible, 200 inner runes.
	got4 := strings.TrimPrefix(outLines[5], "  4: ")
	if !strings.HasPrefix(got4, "…") || strings.HasSuffix(got4, "…") || !strings.Contains(got4, "TAILMATCH") {
		t.Errorf("near-end window wrong: %q", got4)
	}
	if n := len([]rune(strings.TrimPrefix(got4, "…"))); n != 200 {
		t.Errorf("near-end inner rune count=%d want 200", n)
	}

	if outLines[7] != "  ... 2 more" {
		t.Fatalf("more line=%q want %q", outLines[7], "  ... 2 more")
	}
}

func TestSearchRunsFromSubdirectory(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "submatch\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Sub", "status": "accepted", "path": p1},
		},
		"links": []map[string]any{},
	})

	code, out, errb := f.run([]string{"submatch"}, filepath.Join(f.repo, "sub", "dir"), "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q out=%q", code, errb, out)
	}
	if !strings.Contains(out, "000001 [accepted] Sub") {
		t.Fatalf("unexpected out=%q", out)
	}

	rawLog, err := os.ReadFile(f.logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 docdag invocations (export + query), got %d:\n%s", len(lines), rawLog)
	}
	for i, line := range lines {
		var inv struct {
			Cwd string `json:"cwd"`
		}
		if err := json.Unmarshal([]byte(line), &inv); err != nil {
			t.Fatalf("line %d: %v", i, err)
		}
		if inv.Cwd != f.repo {
			t.Fatalf("docdag call %d cwd=%q want repo root %q", i, inv.Cwd, f.repo)
		}
	}
}

func TestSearchExitCodes(t *testing.T) {
	f := newSearchFixture(t)
	p1 := f.writeADR("000001", "hello\n")
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Hello", "status": "accepted", "path": p1},
		},
		"links": []map[string]any{},
	})

	// Exit 1 on no match.
	code, out, errb := f.run([]string{"nope"}, "", "")
	if code != 1 || out != "" || errb != "no ADR matches nope (1 ADRs searched)\n" {
		t.Fatalf("no match: code=%d out=%q err=%q", code, out, errb)
	}

	// Exit 2 when --binding has zero binding ADRs to search.
	c, out, errb := f.run([]string{"--binding", "hello"}, "", "")
	if c != 2 || out != "" || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("zero binding ADRs: code=%d out=%q err=%q", c, out, errb)
	}

	// Exit 2 when graph has zero nodes.
	f.setExport(map[string]any{"nodes": []map[string]any{}, "links": []map[string]any{}})
	c, out, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || out != "" || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("empty graph: code=%d out=%q err=%q", c, out, errb)
	}

	// Exit 2 on usage errors.
	for _, args := range [][]string{{}, {"a", "b"}, {"--bogus", "a"}} {
		c, _, _ := f.run(args, "", "")
		if c != 2 {
			t.Fatalf("usage args=%v: code=%d want 2", args, c)
		}
	}

	// Exit 2 on invalid regexp.
	c, _, errb = f.run([]string{"[unclosed"}, "", "")
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("invalid regexp: code=%d err=%q", c, errb)
	}

	// Exit 2 outside git repo.
	outside := filepath.Join(f.tmpRoot, "outside")
	if err := os.MkdirAll(outside, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	c, _, errb = f.run([]string{"hello"}, outside, "")
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("outside git: code=%d err=%q", c, errb)
	}

	// Exit 2 when docdag is missing.
	c, _, errb = f.run([]string{"hello"}, "", f.pathWithoutDocdag())
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("missing docdag: code=%d err=%q", c, errb)
	}

	// Exit 2 when docdag fails.
	f.setStub(stubCfg{ExitCode: 1, Stderr: "boom\n"})
	c, _, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("failing docdag: code=%d err=%q", c, errb)
	}

	// Exit 2 on unparsable JSON.
	f.setStub(stubCfg{ExitCode: 0, Stdout: "{not json"})
	c, _, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("bad json: code=%d err=%q", c, errb)
	}

	// Exit 2 on unparsable query JSON.
	f.setStub(stubCfg{ExitCode: 0, Stdout: `{"nodes":[],"links":[]}`, QueryStdout: "{not json"})
	c, _, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("bad query json: code=%d err=%q", c, errb)
	}

	// Exit 2 when a query row omits id.
	exportWithHello, err := json.Marshal(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Hello", "status": "accepted", "path": p1},
		},
		"links": []map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.setStub(stubCfg{ExitCode: 0, Stdout: string(exportWithHello), QueryStdout: `[{}]`})
	c, _, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || !strings.Contains(errb, "docdag query") || strings.Contains(errb, "no ADR matches") {
		t.Errorf("query row missing id: code=%d err=%q", c, errb)
	}

	// Exit 2 when a binding ID is absent from the exported graph nodes.
	f.setExportAndBinding(map[string]any{
		"nodes": []map[string]any{
			{"id": "000001", "title": "Hello", "status": "accepted", "path": p1},
		},
		"links": []map[string]any{},
	}, []string{"000099"})
	c, _, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || !strings.Contains(errb, "000099") || strings.Contains(errb, "no ADR matches") {
		t.Errorf("binding ID missing from graph: code=%d err=%q", c, errb)
	}

	// Exit 2 on unreadable ADR file.
	f.setExport(map[string]any{
		"nodes": []map[string]any{
			{"id": "000099", "title": "Missing", "status": "accepted", "path": "docs/ADR/000099.md"},
		},
		"links": []map[string]any{},
	})
	c, _, errb = f.run([]string{"hello"}, "", "")
	if c != 2 || strings.Contains(errb, "no ADR matches") {
		t.Fatalf("missing file: code=%d err=%q", c, errb)
	}
}

func TestScanADRFile(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name     string
		content  string
		pattern  string
		want     []lineMatch
		wantList []lineMatch
	}{
		{
			name:     "last line without newline",
			content:  "first\nneedle",
			pattern:  "needle",
			want:     []lineMatch{{lineNo: 2, text: "needle", matchStart: 0}},
			wantList: []lineMatch{{lineNo: 2, text: "needle", matchStart: 0}},
		},
		{
			name:     "CRLF with anchored pattern",
			content:  "foo\r\nbar\r\nfoo\r\n",
			pattern:  "^foo$",
			want:     []lineMatch{{lineNo: 1, text: "foo", matchStart: 0}, {lineNo: 3, text: "foo", matchStart: 0}},
			wantList: []lineMatch{{lineNo: 1, text: "foo", matchStart: 0}},
		},
		{
			name:     "empty file",
			content:  "",
			pattern:  ".*",
			want:     nil,
			wantList: nil,
		},
		{
			name:     "match after line longer than 64 KiB",
			content:  strings.Repeat("a", 70*1024) + "\ntarget\n",
			pattern:  "target",
			want:     []lineMatch{{lineNo: 2, text: "target", matchStart: 0}},
			wantList: []lineMatch{{lineNo: 2, text: "target", matchStart: 0}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".md")
			if err := os.WriteFile(path, []byte(tc.content), fsperm.File); err != nil {
				t.Fatal(err)
			}
			re := regexp.MustCompile(tc.pattern)
			for _, listOnly := range []bool{false, true} {
				got, err := scanADRFile(path, re, listOnly)
				if err != nil {
					t.Fatalf("listOnly=%v err=%v", listOnly, err)
				}
				want := tc.want
				if listOnly {
					want = tc.wantList
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("listOnly=%v got=%#v want=%#v", listOnly, got, want)
				}
			}
		})
	}
}
