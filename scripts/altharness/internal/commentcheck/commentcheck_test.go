package commentcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/fsperm"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeRepoFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), fsperm.File); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func initGitRepo(t *testing.T, branch string) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", branch, "-q")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test User")
	writeRepoFile(t, dir, "README.md", "init\n")
	runGit(t, dir, "add", "README.md")
	runGit(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

func joinLines(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

func TestBaseResolution_PrecedenceAndBlocked(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")

	repo := initGitRepo(t, "main")
	c1 := runGit(t, repo, "rev-parse", "HEAD")

	// Commit 2 on main introduces a violation so diff from c1 catches it while diff from c2 does not.
	writeRepoFile(t, repo, "a.go", joinLines(
		"package p",
		"// line one",
		"// line two",
		"func f() {}",
	))
	runGit(t, repo, "add", "a.go")
	runGit(t, repo, "commit", "-q", "-m", "c2")
	c2 := runGit(t, repo, "rev-parse", "HEAD")

	// Commit 3 on feature branch is clean.
	runGit(t, repo, "checkout", "-q", "-b", "feat")
	writeRepoFile(t, repo, "b.go", joinLines(
		"package p",
		"// single comment",
		"func g() {}",
	))
	runGit(t, repo, "add", "b.go")
	runGit(t, repo, "commit", "-q", "-m", "c3")

	// Set origin/main to c2: default resolution uses origin/main -> clean.
	runGit(t, repo, "update-ref", "refs/remotes/origin/main", c2)
	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo}, &out, &errb)
	if code != 0 {
		t.Fatalf("origin/main base expected 0, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}

	// ALT_HARNESS_BASE overrides origin/main -> points at c1, so a.go violation is flagged.
	t.Setenv("ALT_HARNESS_BASE", c1)
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", repo}, &out, &errb)
	if code != 1 || !strings.Contains(out.String(), "a.go:2: 2 consecutive comment lines added (max 1)") {
		t.Fatalf("ALT_HARNESS_BASE expected 1 with a.go:2, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}

	// Explicit --base overrides ALT_HARNESS_BASE -> points at c2, clean again.
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", repo, "--base", c2}, &out, &errb)
	if code != 0 {
		t.Fatalf("--base override expected 0, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}

	// Fallback to local main when origin/main is absent and ALT_HARNESS_BASE is unset.
	t.Setenv("ALT_HARNESS_BASE", "")
	runGit(t, repo, "update-ref", "-d", "refs/remotes/origin/main")
	runGit(t, repo, "branch", "-f", "main", c1)
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", repo}, &out, &errb)
	if code != 1 || !strings.Contains(out.String(), "a.go:2: 2 consecutive comment lines added (max 1)") {
		t.Fatalf("local main fallback expected 1, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}

	// No --base, no ALT_HARNESS_BASE, no origin/main, no main -> BLOCKED exit 2.
	noMainRepo := initGitRepo(t, "trunk")
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", noMainRepo}, &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "BLOCKED") {
		t.Fatalf("missing base expected BLOCKED exit 2, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}

	// Unresolvable explicit --base -> BLOCKED exit 2.
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", repo, "--base", "does-not-exist"}, &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "BLOCKED") {
		t.Fatalf("bad --base expected BLOCKED exit 2, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}

	// Non-git directory -> BLOCKED exit 2.
	plainDir := t.TempDir()
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", plainDir}, &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "BLOCKED") {
		t.Fatalf("non-git dir expected BLOCKED exit 2, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
}

func TestDiffScope_CommittedWorkingTreeUntrackedAndPreExisting(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")

	// Pre-existing multi-line comments in base must NOT be flagged.
	writeRepoFile(t, repo, "existing.go", joinLines(
		"package p",
		"// pre-existing 1",
		"// pre-existing 2",
		"// pre-existing 3",
		"func old() {}",
		"func keep() {}",
	))
	writeRepoFile(t, repo, "block_pre.go", joinLines(
		"package p",
		"/*",
		"existing block header",
		"*/",
		"func b() {}",
	))
	runGit(t, repo, "add", "existing.go", "block_pre.go")
	runGit(t, repo, "commit", "-q", "-m", "base with existing comments")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	runGit(t, repo, "checkout", "-q", "-b", "work")

	// 1. Committed violation.
	writeRepoFile(t, repo, "committed.go", joinLines(
		"package p",
		"// committed one",
		"// committed two",
		"func c() {}",
	))
	runGit(t, repo, "add", "committed.go")
	runGit(t, repo, "commit", "-q", "-m", "add committed")

	// 2. Adding a single comment line next to pre-existing comments must NOT be flagged.
	writeRepoFile(t, repo, "existing.go", joinLines(
		"package p",
		"// pre-existing 1",
		"// pre-existing 2",
		"// pre-existing 3",
		"// one new line",
		"func old() {}",
		"// separated single comment",
		"func keep() {}",
	))

	// 3. Staged new file violation.
	writeRepoFile(t, repo, "staged.go", joinLines(
		"package p",
		"// staged one",
		"// staged two",
		"func s() {}",
	))
	runGit(t, repo, "add", "staged.go")

	// 4. Unstaged working-tree edit violation.
	writeRepoFile(t, repo, "committed.go", joinLines(
		"package p",
		"// committed one",
		"// committed two",
		"func c() {}",
		"// unstaged one",
		"// unstaged two",
		"// unstaged three",
		"func u() {}",
	))

	// 5. Untracked file violation.
	writeRepoFile(t, repo, "untracked.py", joinLines(
		"# untracked one",
		"# untracked two",
		"x = 1",
	))

	// 6. Added continuation lines inside a pre-existing block comment must be flagged.
	writeRepoFile(t, repo, "block_pre.go", joinLines(
		"package p",
		"/*",
		"existing block header",
		"added continuation one",
		"added continuation two",
		"*/",
		"func b() {}",
	))

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA}, &out, &errb)
	if code != 1 {
		t.Fatalf("expected exit 1, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	got := out.String()
	wantLines := []string{
		"block_pre.go:4: 2 consecutive comment lines added (max 1)",
		"committed.go:2: 2 consecutive comment lines added (max 1)",
		"committed.go:5: 3 consecutive comment lines added (max 1)",
		"staged.go:2: 2 consecutive comment lines added (max 1)",
		"untracked.py:1: 2 consecutive comment lines added (max 1)",
	}
	for _, want := range wantLines {
		if !strings.Contains(got, want) {
			t.Errorf("missing expected violation %q in output:\n%s", want, got)
		}
	}
	if strings.Contains(got, "existing.go") {
		t.Errorf("pre-existing/single-added comments in existing.go should not be flagged:\n%s", got)
	}
}

func TestLanguages_AllExtensionsAndCommentSyntaxes(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	// Go: block comment continuation lines.
	writeRepoFile(t, repo, "block.go", joinLines(
		"package p",
		"/*",
		" * first detail",
		" * second detail",
		" */",
		"func f() {}",
	))

	// Rust: /// doc comments, //! inner doc comments, and attributes (#[...] must NOT count as comments).
	writeRepoFile(t, repo, "lib.rs", joinLines(
		"//! inner one",
		"//! inner two",
		"#[derive(Debug)]",
		"#[allow(dead_code)]",
		"/// doc one",
		"/// doc two",
		"pub struct S;",
	))

	// TypeScript / TSX / JS: // and /* */ flagged, JS private fields (#a, #b) NOT flagged.
	writeRepoFile(t, repo, "a.ts", joinLines(
		"// ts one",
		"// ts two",
		"class C {",
		"  #fieldOne = 1;",
		"  #fieldTwo = 2;",
		"}",
	))
	writeRepoFile(t, repo, "b.tsx", joinLines(
		"/* tsx one */",
		"/* tsx two */",
		"export const X = 1;",
	))
	writeRepoFile(t, repo, "c.js", joinLines(
		"// js one",
		"// js two",
		"export const y = 2;",
	))

	// Svelte: <!-- --> multi-line and consecutive single-line HTML comments.
	writeRepoFile(t, repo, "comp.svelte", joinLines(
		"<!--",
		"  multi-line html comment",
		"-->",
		"<div>ok</div>",
		"<!-- single a -->",
		"<!-- single b -->",
	))

	// Shell: consecutive # comments.
	writeRepoFile(t, repo, "run.sh", joinLines(
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"# shell one",
		"# shell two",
		"echo hi",
	))

	// Unsupported extensions (YAML, TOML, Markdown) must be ignored.
	writeRepoFile(t, repo, "config.yaml", joinLines("# y1", "# y2", "a: 1"))
	writeRepoFile(t, repo, "config.toml", joinLines("# t1", "# t2", "a = 1"))
	writeRepoFile(t, repo, "notes.md", joinLines("# h1", "# h2"))

	// Code after inline block comment is NOT comment-only.
	writeRepoFile(t, repo, "inline.go", joinLines(
		"package p",
		"/* inline */ var a = 1",
		"/* inline */ var b = 2",
	))

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA}, &out, &errb)
	if code != 1 {
		t.Fatalf("expected exit 1, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	got := out.String()
	want := []string{
		"a.ts:1: 2 consecutive comment lines added (max 1)",
		"b.tsx:1: 2 consecutive comment lines added (max 1)",
		"block.go:2: 4 consecutive comment lines added (max 1)",
		"c.js:1: 2 consecutive comment lines added (max 1)",
		"comp.svelte:1: 3 consecutive comment lines added (max 1)",
		"comp.svelte:5: 2 consecutive comment lines added (max 1)",
		"lib.rs:1: 2 consecutive comment lines added (max 1)",
		"lib.rs:5: 2 consecutive comment lines added (max 1)",
		"run.sh:3: 2 consecutive comment lines added (max 1)",
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing expected violation %q in:\n%s", w, got)
		}
	}
	for _, forbidden := range []string{"config.yaml", "config.toml", "notes.md", "inline.go", "lib.rs:3", "a.ts:4"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("unexpected violation matching %q in:\n%s", forbidden, got)
		}
	}
}

func TestLineBased_PythonHashInStringsAndShellHeredocsFlagged(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	// Line-based check treats trimmed lines starting with # inside Python strings and shell heredocs as comments.
	writeRepoFile(t, repo, "doc.py", joinLines(
		`s = """`,
		"# inside python string 1",
		"# inside python string 2",
		`"""`,
	))
	writeRepoFile(t, repo, "heredoc.sh", joinLines(
		"cat <<'EOF'",
		"# inside heredoc 1",
		"# inside heredoc 2",
		"EOF",
	))

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA}, &out, &errb)
	if code != 1 {
		t.Fatalf("expected exit 1 for line-based # inside string/heredoc, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	got := out.String()
	for _, w := range []string{
		"doc.py:2: 2 consecutive comment lines added (max 1)",
		"heredoc.sh:2: 2 consecutive comment lines added (max 1)",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestExclusions_DirectivesSafetyShebangLicenseAndGeneratedPaths(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	// Go directives + license + single normal comment.
	writeRepoFile(t, repo, "ok.go", joinLines(
		"// SPDX-License-Identifier: Apache-2.0",
		"// Copyright 2026 Alt Contributors",
		"//go:build linux",
		"// +build linux",
		"//nolint:errcheck",
		"// single comment after directives",
		"package p",
	))

	// Python directives.
	writeRepoFile(t, repo, "ok.py", joinLines(
		"#!/usr/bin/env python3",
		"# SPDX-License-Identifier: MIT",
		"# noqa: E501",
		"# type: ignore[arg-type]",
		"# pyright: reportMissingImports=false",
		"# single comment",
		"x = 1",
	))

	// Rust SAFETY comments.
	writeRepoFile(t, repo, "ok.rs", joinLines(
		"// SAFETY: pointer is non-null and aligned.",
		"// SAFETY: lifetime outlives the borrow.",
		"pub unsafe fn f() {}",
	))

	// TS / Svelte directives.
	writeRepoFile(t, repo, "ok.ts", joinLines(
		"// eslint-disable-next-line no-console",
		"// biome-ignore lint/suspicious/noExplicitAny: intentional",
		"// @ts-expect-error testing",
		"// single comment",
		"export const a = 1;",
	))

	// Shell shebang + single comment.
	writeRepoFile(t, repo, "ok.sh", joinLines(
		"#!/usr/bin/env bash",
		"# single script comment",
		"set -euo pipefail",
	))

	// Generated and ignored paths with multi-line comments must be skipped.
	genPaths := []string{
		"gen/a.go",
		"pkg/gen/b.go",
		"api/v1/foo.pb.go",
		"api/v1/foo.connect.go",
		"py/foo_pb2.py",
		"py/foo_pb2_grpc.py",
		"web/foo_pb.ts",
		"web/lib/gen/bar.ts",
		"stopped-using-k8s/old.sh",
		"scripts/harness/corpus/case.go",
	}
	for _, p := range genPaths {
		if strings.HasSuffix(p, ".py") || strings.HasSuffix(p, ".sh") {
			writeRepoFile(t, repo, p, joinLines("# gen 1", "# gen 2", "# gen 3"))
		} else {
			writeRepoFile(t, repo, p, joinLines("// gen 1", "// gen 2", "// gen 3"))
		}
	}

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA}, &out, &errb)
	if code != 0 {
		t.Fatalf("expected clean exit 0 for excluded lines and generated paths, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
}

func TestExcludedLineBreaksRun_AndAdjacentRunStillFlagged(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	// Excluded line breaks a run so single comments on either side remain clean.
	writeRepoFile(t, repo, "broken.go", joinLines(
		"package p",
		"// comment before directive",
		"//nolint:errcheck",
		"// comment after directive",
		"func ok() {}",
	))

	// Excluded line adjacent to 2 normal comment lines MUST still flag the 2 normal comment lines.
	writeRepoFile(t, repo, "adjacent.go", joinLines(
		"package p",
		"//nolint:errcheck",
		"// after one",
		"// after two",
		"func a() {}",
		"// before one",
		"// before two",
		"//nolint:gosec",
		"func b() {}",
	))

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA}, &out, &errb)
	if code != 1 {
		t.Fatalf("expected exit 1, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	got := out.String()
	if strings.Contains(got, "broken.go") {
		t.Errorf("excluded line should break run in broken.go, got:\n%s", got)
	}
	for _, w := range []string{
		"adjacent.go:3: 2 consecutive comment lines added (max 1)",
		"adjacent.go:6: 2 consecutive comment lines added (max 1)",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing expected violation %q in:\n%s", w, got)
		}
	}
}

func TestOutputFormat_JSONAndFlags(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	writeRepoFile(t, repo, "v.go", joinLines(
		"package p",
		"// one",
		"// two",
		"func v() {}",
	))

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA, "--format", "json"}, &out, &errb)
	if code != 1 {
		t.Fatalf("json violation expected exit 1, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	var report struct {
		Status     string `json:"status"`
		MergeBase  string `json:"merge_base"`
		Violations []struct {
			Path    string `json:"path"`
			Line    int    `json:"line"`
			Count   int    `json:"count"`
			Message string `json:"message"`
		} `json:"violations"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid json output: %v\nraw=%s", err, out.String())
	}
	if report.Status != "fail" || report.MergeBase != baseSHA || len(report.Violations) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	v := report.Violations[0]
	if v.Path != "v.go" || v.Line != 2 || v.Count != 2 || v.Message != "v.go:2: 2 consecutive comment lines added (max 1)" {
		t.Fatalf("unexpected violation: %+v", v)
	}

	// Invalid format -> exit 2.
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--repo-root", repo, "--format", "xml"}, &out, &errb)
	if code != 2 {
		t.Fatalf("invalid format expected exit 2, got %d", code)
	}

	// --help -> exit 0.
	out.Reset()
	errb.Reset()
	code = Run(context.Background(), []string{"--help"}, &out, &errb)
	if code != 0 || !strings.Contains(out.String(), "comment-check") {
		t.Fatalf("--help expected 0 with usage, got %d stdout=%q", code, out.String())
	}
}

func TestExclusions_GeneratedFileHeaders(t *testing.T) {
	t.Setenv("ALT_HARNESS_BASE", "")
	repo := initGitRepo(t, "main")

	writeRepoFile(t, repo, "committed_gen.go", joinLines(
		"// Code generated by scripts/codegen/sync_go_canonical.py; DO NOT EDIT.",
		"",
		"package p",
		"func Existing() {}",
	))
	runGit(t, repo, "add", "committed_gen.go")
	runGit(t, repo, "commit", "-q", "-m", "add existing generated file")
	baseSHA := runGit(t, repo, "rev-parse", "HEAD")

	writeRepoFile(t, repo, "committed_gen.go", joinLines(
		"// Code generated by scripts/codegen/sync_go_canonical.py; DO NOT EDIT.",
		"",
		"package p",
		"func Existing() {}",
		"// added comment 1",
		"// added comment 2",
		"func Added() {}",
	))

	writeRepoFile(t, repo, "sync_canonical.go", joinLines(
		"// Code generated by scripts/codegen/sync_go_canonical.py; DO NOT EDIT.",
		"",
		"package p",
		"// canonical doc line 1",
		"// canonical doc line 2",
		"func Synced() {}",
	))

	writeRepoFile(t, repo, "line5_go.go", joinLines(
		"// SPDX-License-Identifier: Apache-2.0",
		"",
		"",
		"",
		"// Code generated by mockgen. DO NOT EDIT.",
		"// comment one",
		"// comment two",
		"package p",
	))

	writeRepoFile(t, repo, "hash_gen.py", joinLines(
		"#!/usr/bin/env python3",
		"# Code generated by schema-gen; DO NOT EDIT.",
		"# comment one",
		"# comment two",
		"x = 1",
	))

	writeRepoFile(t, repo, "hash_gen.sh", joinLines(
		"#!/usr/bin/env sh",
		"# Code generated by gen.sh. DO NOT EDIT.",
		"# shell one",
		"# shell two",
		"echo ok",
	))

	writeRepoFile(t, repo, "at_gen.ts", joinLines(
		"// @generated",
		"// ts one",
		"// ts two",
		"export const a = 1;",
	))

	writeRepoFile(t, repo, "at_gen.rs", joinLines(
		"// @generated by bindgen",
		"// rs one",
		"// rs two",
		"pub const X: i32 = 1;",
	))

	writeRepoFile(t, repo, "at_gen.svelte", joinLines(
		"<!-- @generated -->",
		"<!-- svelte one -->",
		"<!-- svelte two -->",
		"<div>ok</div>",
	))

	writeRepoFile(t, repo, "line6_too_late.go", joinLines(
		"package p",
		"",
		"",
		"",
		"",
		"// Code generated by tool. DO NOT EDIT.",
		"// violation one",
		"// violation two",
		"func Late() {}",
	))

	writeRepoFile(t, repo, "line6_at_gen.ts", joinLines(
		"export const a = 1;",
		"",
		"",
		"",
		"",
		"// @generated",
		"// violation one",
		"// violation two",
	))

	writeRepoFile(t, repo, "not_generated_prefix.go", joinLines(
		"// Code generated without the marker trailer",
		"// second line",
		"package p",
	))

	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--base", baseSHA}, &out, &errb)
	if code != 1 {
		t.Fatalf("expected exit 1 for non-generated violations, got %d stdout=%q stderr=%q", code, out.String(), errb.String())
	}
	got := out.String()
	gotLines := strings.Split(strings.TrimSpace(got), "\n")
	for _, skipped := range []string{
		"committed_gen.go",
		"sync_canonical.go",
		"line5_go.go",
		"hash_gen.py",
		"hash_gen.sh",
		"at_gen.ts",
		"at_gen.rs",
		"at_gen.svelte",
	} {
		for _, line := range gotLines {
			if strings.HasPrefix(line, skipped+":") {
				t.Errorf("generated file %s should be skipped, got:\n%s", skipped, got)
			}
		}
	}
	for _, want := range []string{
		"line6_too_late.go:6: 3 consecutive comment lines added (max 1)",
		"line6_at_gen.ts:6: 3 consecutive comment lines added (max 1)",
		"not_generated_prefix.go:1: 2 consecutive comment lines added (max 1)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing expected violation %q in:\n%s", want, got)
		}
	}
}
