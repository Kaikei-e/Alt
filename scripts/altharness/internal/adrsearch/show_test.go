package adrsearch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const wantShowHint = "# For part of this text, pipe adr-show -n (adds the file's line numbers) into grep. To search every ADR, run adr-search '<pattern>' (-l <id> lists the ADRs that mention it).\n"

func (f *searchFixture) show(args []string, cwd string, pathVal string) (int, string, string) {
	f.t.Helper()
	f.t.Setenv("GIT_CEILING_DIRECTORIES", f.tmpRoot)
	if pathVal == "" {
		pathVal = f.binDir + string(os.PathListSeparator) + os.Getenv("PATH")
	}
	f.t.Setenv("PATH", pathVal)
	if cwd == "" {
		cwd = f.repo
	}
	f.t.Chdir(cwd)
	var out, errb bytes.Buffer
	code := RunShow(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func newShowFixture(t *testing.T) (*searchFixture, map[string]string) {
	t.Helper()
	f := newSearchFixture(t)
	bodies := map[string]string{
		"000101": "---\ntitle: Old\n---\n## Decision\n\n| a | b |\n|---|---|\n" + strings.Repeat("長い行", 200) + "\n",
		"000102": "## Decision\nno trailing newline",
		"000103": "## Decision\ndraft\n",
	}
	nodes := []map[string]any{}
	for _, n := range []struct{ id, title, status string }{
		{"000101", "Old", "superseded"},
		{"000102", "New", "accepted"},
		{"000103", "Draft", "proposed"},
	} {
		nodes = append(nodes, map[string]any{
			"id": n.id, "title": n.title, "status": n.status, "path": f.writeADR(n.id, bodies[n.id]),
		})
	}
	f.setExportAndBinding(map[string]any{
		"nodes": nodes,
		"links": []map[string]any{
			{"source": "000102", "target": "000101", "type": "supersedes"},
			{"source": "000103", "target": "000102", "type": "supersedes"},
		},
	}, []string{"000102"})
	return f, bodies
}

func TestShowPrintsStandingThenVerbatimBody(t *testing.T) {
	f, bodies := newShowFixture(t)

	code, out, errb := f.show([]string{"000101"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	want := wantShowHint + "# 000101 [superseded] Old -> current: 000102 (docs/ADR/000101.md)\n\n" + bodies["000101"]
	if out != want {
		t.Fatalf("out:\ngot:  %q\nwant: %q", out, want)
	}
}

func TestShowSeveralIDsKeepsRequestedOrder(t *testing.T) {
	f, bodies := newShowFixture(t)

	code, out, errb := f.show([]string{"000103", "000102"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	want := wantShowHint + "# 000103 [proposed] Draft (docs/ADR/000103.md)\n\n" + bodies["000103"] +
		"\n# 000102 [accepted] New -> pending: 000103 [proposed] (docs/ADR/000102.md)\n\n" + bodies["000102"] + "\n"
	if out != want {
		t.Fatalf("out:\ngot:  %q\nwant: %q", out, want)
	}
}

func TestShowNumbersLinesLikeGrep(t *testing.T) {
	f, _ := newShowFixture(t)

	code, out, errb := f.show([]string{"-n", "000103", "000102"}, "", "")
	if code != 0 || errb != "" {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	want := wantShowHint + "# 000103 [proposed] Draft (docs/ADR/000103.md)\n\n1:## Decision\n2:draft\n" +
		"\n# 000102 [accepted] New -> pending: 000103 [proposed] (docs/ADR/000102.md)\n\n1:## Decision\n2:no trailing newline\n"
	if out != want {
		t.Fatalf("out:\ngot:  %q\nwant: %q", out, want)
	}
}

func TestShowAcceptsEveryWayAnADRIsNamed(t *testing.T) {
	f, bodies := newShowFixture(t)
	for _, ref := range []string{
		"103", "000103", "ADR-103", "ADR-000103", "adr-000103", "[[000103]]", "000103.md",
		"docs/ADR/000103.md", filepath.Join(f.repo, "docs", "ADR", "000103.md"),
	} {
		code, out, errb := f.show([]string{ref}, filepath.Join(f.repo, "sub", "dir"), "")
		if code != 0 || errb != "" || !strings.HasSuffix(out, "\n\n"+bodies["000103"]) {
			t.Errorf("ref %q: code=%d err=%q out=%q", ref, code, errb, out)
		}
	}
}

func TestShowUnknownIDStillPrintsTheOthers(t *testing.T) {
	f, bodies := newShowFixture(t)

	code, out, errb := f.show([]string{"009999", "000103"}, "", "")
	if code != 1 || !strings.Contains(errb, "no ADR 009999 in "+f.repo) {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	if !strings.HasSuffix(out, bodies["000103"]) {
		t.Fatalf("known ADR not printed: %q", out)
	}
}

func TestShowExitCodes(t *testing.T) {
	f, _ := newShowFixture(t)

	if code, out, errb := f.show([]string{"--help"}, "", ""); code != 0 || errb != "" || !strings.Contains(out, "usage: alt-harness adr-show") {
		t.Fatalf("help: code=%d out=%q err=%q", code, out, errb)
	}
	for _, args := range [][]string{nil, {"-n"}, {"--section", "000101"}, {"singleflight"}, {"0001011"}, {"docs/ADR"}} {
		if code, out, errb := f.show(args, "", ""); code != 2 || out != "" || !strings.Contains(errb, "usage: alt-harness adr-show") {
			t.Errorf("args %v: code=%d out=%q err=%q", args, code, out, errb)
		}
	}
	if code, out, errb := f.show([]string{"000101"}, "", f.pathWithoutDocdag()); code != 2 || out != "" || !strings.Contains(errb, "docdag") {
		t.Errorf("no docdag: code=%d out=%q err=%q", code, out, errb)
	}
	if code, _, errb := f.show([]string{"000101"}, f.tmpRoot, ""); code != 2 || !strings.Contains(errb, "not inside a git repository") {
		t.Errorf("outside repo: code=%d err=%q", code, errb)
	}
	if err := os.Remove(filepath.Join(f.repo, "docs", "ADR", "000101.md")); err != nil {
		t.Fatal(err)
	}
	if code, _, errb := f.show([]string{"000101"}, "", ""); code != 2 || !strings.Contains(errb, "cannot read docs/ADR/000101.md") {
		t.Errorf("unreadable file: code=%d err=%q", code, errb)
	}
}
