package guards

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/fsperm"
	"alt/scripts/altharness/internal/ratchet"
)

func TestRunLintChanged_ProvenToFailOnUnusedTestHelper(t *testing.T) {
	if _, err := exec.LookPath("golangci-lint"); err != nil {
		t.Skip("golangci-lint not on PATH")
	}

	// Locate real repo .golangci.yml so this test proves detection against
	// the exact CI lint configuration.
	realRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	cfgBytes, err := os.ReadFile(filepath.Join(realRoot, ".golangci.yml"))
	if err != nil {
		t.Fatalf("read repo .golangci.yml: %v", err)
	}

	repo := initTestGitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".golangci.yml"), cfgBytes, fsperm.File); err != nil {
		t.Fatal(err)
	}
	svcDir := filepath.Join(repo, "svc", "app")
	pkgDir := filepath.Join(svcDir, "pkg")
	if err := os.MkdirAll(pkgDir, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svcDir, "go.mod"), []byte("module example.com/svc\n\ngo 1.24.0\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "pkg.go"), []byte("package pkg\n\nfunc Hello() string { return \"ok\" }\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".golangci.yml", "svc/app/go.mod", "svc/app/pkg/pkg.go")
	runGitInTest(t, repo, "commit", "-m", "init go module")
	runGitInTest(t, repo, "branch", "main")

	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)
	t.Setenv("ALT_ACTIVE_PACKET", "")

	// 1. Clean repo must pass immediately.
	var stdout, stderr bytes.Buffer
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("clean repo should pass: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	// 2. Proven-to-Fail: reproduce the exact PR #418 failure (unused fakeReadPort in *_test.go).
	badTest := `package pkg

import "testing"

type fakeReadPort struct {
	items []string
}

func (f *fakeReadPort) List() []string {
	return f.items
}

func TestHello(t *testing.T) {
	if Hello() != "ok" {
		t.Fatal("unexpected")
	}
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "pkg_test.go"), []byte(badTest), fsperm.File); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr)
	combined := stdout.String() + stderr.String()
	if rc == 0 || !strings.Contains(combined, "fakeReadPort") || !strings.Contains(combined, "unused") {
		t.Fatalf("expected Proven-to-Fail unused finding, got rc=%d output:\n%s", rc, combined)
	}

	// Verify agy-hook stop blocks completion ("decision":"continue") on the real failure.
	origLayers, origDocdag, origLint := agyRunLayersFn, agyRunDocdagValidateFn, agyRunChangedLintFn
	t.Cleanup(func() {
		agyRunLayersFn = origLayers
		agyRunDocdagValidateFn = origDocdag
		agyRunChangedLintFn = origLint
	})
	agyRunLayersFn = func(_ context.Context, _ string) (int, string) { return 0, "" }
	agyRunDocdagValidateFn = func(_ context.Context, _ string) (int, string) { return 0, "" }
	agyRunChangedLintFn = defaultAgyRunChangedLint

	stopPayload := `{"conversationId":"c-lint","cwd":"` + repo + `","continuationActive":false,"terminationReason":"NO_TOOL_CALL"}`
	stdout.Reset()
	stderr.Reset()
	hookRC := RunAgyHook(context.Background(), []string{"stop"}, strings.NewReader(stopPayload), &stdout, &stderr)
	if hookRC != 0 || !strings.Contains(stdout.String(), `"continue"`) || !strings.Contains(stdout.String(), "fakeReadPort") {
		t.Fatalf("agy-hook stop must block on dirty Go lint violation: rc=%d out=%s", hookRC, stdout.String())
	}

	// 3. Verify Claude/Codex --hook mode returns exit 2 on failure and exit 0 when stop_hook_active=true.
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr); rc != 2 || !strings.Contains(stderr.String(), "fakeReadPort") {
		t.Fatalf("--hook mode should exit 2 with finding: rc=%d err=%q", rc, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":true}`), &stdout, &stderr); rc != 0 {
		t.Fatalf("--hook mode with stop_hook_active=true must allow to avoid infinite loop: rc=%d", rc)
	}

	// 4. Fixed state: exercise fakeReadPort -> both RunLintChanged and agy-hook stop PASS.
	goodTest := `package pkg

import "testing"

type fakeReadPort struct {
	items []string
}

func (f *fakeReadPort) List() []string {
	return f.items
}

func TestHello(t *testing.T) {
	if Hello() != "ok" {
		t.Fatal("unexpected")
	}
	p := &fakeReadPort{items: []string{"a"}}
	if len(p.List()) != 1 {
		t.Fatal("expected 1")
	}
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "pkg_test.go"), []byte(goodTest), fsperm.File); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("fixed Go test should pass lint-changed: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	hookRC = RunAgyHook(context.Background(), []string{"stop"}, strings.NewReader(stopPayload), &stdout, &stderr)
	if hookRC != 0 || !strings.Contains(stdout.String(), `"allow"`) {
		t.Fatalf("fixed state must allow stop: rc=%d out=%s", hookRC, stdout.String())
	}
}

func TestDefaultAgyFormatFile_ResolvesNearestProjectRoot(t *testing.T) {
	repo := t.TempDir()
	pyRoot := filepath.Join(repo, "news-creator", "app")
	pyFile := filepath.Join(pyRoot, "tests", "sample.py")
	tsRoot := filepath.Join(repo, "alt-frontend-sv")
	tsFile := filepath.Join(tsRoot, "src", "sample.ts")
	if err := os.MkdirAll(filepath.Dir(pyFile), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(tsFile), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tsRoot, "node_modules", ".bin"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname='nc'\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pyFile, []byte("x=1\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tsRoot, "package.json"), []byte("{}\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tsFile, []byte("const x=1;\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	uvLog := filepath.Join(binDir, "uv.log")
	biomeLog := filepath.Join(binDir, "biome.log")

	uvStub := "#!/bin/sh\nprintf '%s|%s\\n' \"$(pwd)\" \"$*\" >> \"" + uvLog + "\"\n"
	if err := fsperm.WriteExecutable(filepath.Join(binDir, "uv"), []byte(uvStub)); err != nil {
		t.Fatal(err)
	}
	biomeStub := "#!/bin/sh\nprintf '%s|%s\\n' \"$(pwd)\" \"$*\" >> \"" + biomeLog + "\"\n"
	if err := fsperm.WriteExecutable(filepath.Join(tsRoot, "node_modules", ".bin", "biome"), []byte(biomeStub)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	defaultAgyFormatFile(context.Background(), repo, pyFile)
	defaultAgyFormatFile(context.Background(), repo, tsFile)

	uvGot, err := os.ReadFile(uvLog)
	if err != nil {
		t.Fatalf("expected uv to run: %v", err)
	}
	if !strings.HasPrefix(string(uvGot), pyRoot+"|") {
		t.Fatalf("uv ran in wrong dir: %q, want prefix %q", string(uvGot), pyRoot+"|")
	}

	biomeGot, err := os.ReadFile(biomeLog)
	if err != nil {
		t.Fatalf("expected local biome to run: %v", err)
	}
	if !strings.HasPrefix(string(biomeGot), tsRoot+"|") {
		t.Fatalf("biome ran in wrong dir: %q, want prefix %q", string(biomeGot), tsRoot+"|")
	}
}

func TestRunLintChanged_ProvenToFailOnSuppressionRatchetDrift(t *testing.T) {
	repo := initTestGitRepo(t)
	feDir := filepath.Join(repo, "alt-frontend-sv")
	specDir := filepath.Join(feDir, "tests", "e2e")
	ratchetDir := filepath.Join(repo, "scripts", "lint", "ratchet")
	if err := os.MkdirAll(specDir, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ratchetDir, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(feDir, "package.json"), []byte(`{"name":"alt-frontend-sv"}`+"\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(feDir, "bun.lock"), []byte("# lock\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	legacySpec := filepath.Join(specDir, "legacy.spec.ts")
	specSrc := `// biome-ignore lint/nursery/noPlaywrightWaitForTimeout: legacy test
export const a = 1;
// biome-ignore lint/nursery/noPlaywrightNetworkidle: legacy test
export const b = 2;
`
	if err := os.WriteFile(legacySpec, []byte(specSrc), fsperm.File); err != nil {
		t.Fatal(err)
	}

	var rOut, rErr bytes.Buffer
	if rc := ratchet.Run(context.Background(), []string{"--repo-root", repo, "--update"}, &rOut, &rErr); rc != 0 {
		t.Fatalf("seed ratchet failed: rc=%d out=%q err=%q", rc, rOut.String(), rErr.String())
	}

	runGitInTest(t, repo, "add", "alt-frontend-sv/package.json", "alt-frontend-sv/bun.lock", "alt-frontend-sv/tests/e2e/legacy.spec.ts", "scripts/lint/ratchet/suppressions.toml")
	runGitInTest(t, repo, "commit", "-m", "init frontend with biome-ignore baseline")
	runGitInTest(t, repo, "branch", "main")

	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)
	t.Setenv("ALT_ACTIVE_PACKET", "")

	// 1. Clean baseline passes.
	var stdout, stderr bytes.Buffer
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("clean repo should pass: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	// 2. Proven-to-Fail (exact PR #418 reproduction): deleting a file containing biome-ignore
	// lowers count from 2 to 0 without updating suppressions.toml -> must FAIL.
	if err := os.Remove(legacySpec); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr)
	combined := stdout.String() + stderr.String()
	if rc == 0 || !strings.Contains(combined, "ratchet.decrease-update-required") || !strings.Contains(combined, "ts_biome_ignore") {
		t.Fatalf("deleting suppressed file without ratchet update must fail: rc=%d output:\n%s", rc, combined)
	}

	// 3. Running ratchet --update in the same commit fixes the mismatch -> passes.
	rOut.Reset()
	rErr.Reset()
	if urc := ratchet.Run(context.Background(), []string{"--repo-root", repo, "--update"}, &rOut, &rErr); urc != 0 {
		t.Fatalf("ratchet --update failed: rc=%d out=%q err=%q", urc, rOut.String(), rErr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("after ratchet --update lint-changed must pass: rc=%d out=%q err=%q", rc, stdout.String(), stderr.String())
	}

	// 4. Proven-to-Fail (increase): introducing a new biome-ignore must FAIL with ratchet.increase.
	newSpec := filepath.Join(specDir, "new.spec.ts")
	if err := os.WriteFile(newSpec, []byte("// biome-ignore lint/suspicious/noExplicitAny: test\nexport const c = 3;\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	rc = RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr)
	combined = stdout.String() + stderr.String()
	if rc == 0 || !strings.Contains(combined, "ratchet.increase") {
		t.Fatalf("introducing new biome-ignore must fail ratchet: rc=%d output:\n%s", rc, combined)
	}
}

func TestFilterBuildableGoPackages_DropsPackagesWithOnlyBuildTaggedFiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	mod := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(mod, rel)
		if err := os.MkdirAll(filepath.Dir(p), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), fsperm.File); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("normal/a.go", "package normal\n")
	write("contract/c_test.go", "//go:build contract\n\npackage contract\n")

	kept, skipped := filterBuildableGoPackages(context.Background(), mod, []string{"./contract", "./normal"})
	if strings.Join(kept, ",") != "./normal" {
		t.Fatalf("kept = %v, want [./normal]", kept)
	}
	if strings.Join(skipped, ",") != "./contract" {
		t.Fatalf("skipped = %v, want [./contract]", skipped)
	}
	note := skippedGoPackagesNote("svc", skipped)
	if !strings.Contains(note, "./contract") || strings.Contains(note, "\n") {
		t.Fatalf("note must be a single line naming the package, got %q", note)
	}
}

func TestFilterBuildableGoPackages_FallsBackToAllPackagesWhenGoListFails(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	dir := t.TempDir() // no go.mod: go list errors out
	kept, skipped := filterBuildableGoPackages(context.Background(), dir, []string{"./a", "./b"})
	if len(kept) != 2 || len(skipped) != 0 {
		t.Fatalf("kept=%v skipped=%v, want all kept", kept, skipped)
	}
}

func makeToolBinDir(t *testing.T, tools ...string) string {
	t.Helper()
	binDir := t.TempDir()
	for _, name := range tools {
		p, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("required test tool %q not found: %v", name, err)
		}
		if err := os.Symlink(p, filepath.Join(binDir, name)); err != nil {
			t.Fatalf("symlink %s: %v", name, err)
		}
	}
	return binDir
}

func writeStubBin(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := fsperm.WriteExecutable(p, []byte("#!/bin/sh\n"+body+"\n")); err != nil {
		t.Fatal(err)
	}
	return p
}

func isolateToolEnv(t *testing.T, binDir string) {
	t.Helper()
	emptyHome := t.TempDir()
	t.Setenv("HOME", emptyHome)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(emptyHome, ".cache"))
	t.Setenv("PATH", binDir)
	t.Setenv("ALT_HARNESS_BASE", "")
	t.Setenv("ALT_ACTIVE_PACKET", "")
}

func initRepoWithMain(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGitInTest(t, repo, "init", "-b", "main")
	runGitInTest(t, repo, "config", "user.email", "test@example.com")
	runGitInTest(t, repo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", "README.md")
	runGitInTest(t, repo, "commit", "-m", "initial commit")
	return repo
}

func TestRunLintChanged_ScopeUnionCommittedAndWorkingTree(t *testing.T) {
	repo := initRepoWithMain(t)
	pyRoot := filepath.Join(repo, "svc-py", "app")
	if err := os.MkdirAll(filepath.Join(pyRoot, ".venv"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname='svc'\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pyRoot, "base.py"), []byte("x = 1\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "add python project on main")
	runGitInTest(t, repo, "checkout", "-b", "feat/scope-test")

	if err := os.WriteFile(filepath.Join(pyRoot, "committed.py"), []byte("y = 2\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", "svc-py/app/committed.py")
	runGitInTest(t, repo, "commit", "-m", "commit python file on branch")

	binDir := makeToolBinDir(t, "git")
	uvLog := filepath.Join(t.TempDir(), "uv.log")
	writeStubBin(t, binDir, "uv", `printf '%s\n' "$*" >> "`+uvLog+`"`)
	isolateToolEnv(t, binDir)
	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

	var stdout, stderr bytes.Buffer
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("expected clean stub pass on committed change, rc=%d err=%q", rc, stderr.String())
	}
	logBytes, err := os.ReadFile(uvLog)
	if err != nil {
		t.Fatalf("expected uv to inspect committed branch file: %v", err)
	}
	if !strings.Contains(string(logBytes), "committed.py") {
		t.Fatalf("expected committed.py in uv args, got:\n%s", string(logBytes))
	}

	if err := os.WriteFile(filepath.Join(pyRoot, "untracked.py"), []byte("z = 3\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(uvLog)
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("expected clean stub pass on union, rc=%d err=%q", rc, stderr.String())
	}
	logBytes, err = os.ReadFile(uvLog)
	if err != nil {
		t.Fatalf("expected uv to inspect union files: %v", err)
	}
	logText := string(logBytes)
	if !strings.Contains(logText, "committed.py") || !strings.Contains(logText, "untracked.py") {
		t.Fatalf("expected both committed.py and untracked.py in union, got:\n%s", logText)
	}
}

func TestRunLintChanged_BaseResolutionOrderAndMissingBaseBlocked(t *testing.T) {
	repo := initRepoWithMain(t)
	pyRoot := filepath.Join(repo, "svc", "app")
	if err := os.MkdirAll(filepath.Join(pyRoot, ".venv"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname='svc'\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "base on main")

	runGitInTest(t, repo, "checkout", "-b", "feat/base-order")
	if err := os.WriteFile(filepath.Join(pyRoot, "only_from_main.py"), []byte("a = 1\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "commit 1")
	runGitInTest(t, repo, "update-ref", "refs/remotes/origin/main", "HEAD")
	runGitInTest(t, repo, "branch", "custom-base", "HEAD")

	if err := os.WriteFile(filepath.Join(pyRoot, "after_origin.py"), []byte("b = 2\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "commit 2")
	runGitInTest(t, repo, "branch", "-f", "custom-base", "HEAD")

	if err := os.WriteFile(filepath.Join(pyRoot, "after_custom.py"), []byte("c = 3\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "commit 3")

	binDir := makeToolBinDir(t, "git")
	uvLog := filepath.Join(t.TempDir(), "uv.log")
	writeStubBin(t, binDir, "uv", `printf '%s\n' "$*" >> "`+uvLog+`"`)
	isolateToolEnv(t, binDir)
	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

	// 1. ALT_HARNESS_BASE takes precedence over origin/main and main.
	t.Setenv("ALT_HARNESS_BASE", "custom-base")
	var stdout, stderr bytes.Buffer
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("ALT_HARNESS_BASE run failed: rc=%d err=%q", rc, stderr.String())
	}
	got, _ := os.ReadFile(uvLog)
	if !strings.Contains(string(got), "after_custom.py") || strings.Contains(string(got), "after_origin.py") {
		t.Fatalf("ALT_HARNESS_BASE should only include after_custom.py, got:\n%s", string(got))
	}

	// 2. Without ALT_HARNESS_BASE, origin/main takes precedence over main.
	t.Setenv("ALT_HARNESS_BASE", "")
	_ = os.Remove(uvLog)
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("origin/main run failed: rc=%d err=%q", rc, stderr.String())
	}
	got, _ = os.ReadFile(uvLog)
	if !strings.Contains(string(got), "after_origin.py") || strings.Contains(string(got), "only_from_main.py") {
		t.Fatalf("origin/main should exclude only_from_main.py, got:\n%s", string(got))
	}

	// 3. No ALT_HARNESS_BASE, no origin/main, no main -> BLOCKED.
	noBaseRepo := initTestGitRepo(t)
	if err := os.WriteFile(filepath.Join(noBaseRepo, "README.md"), []byte("x\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, noBaseRepo, "add", "README.md")
	runGitInTest(t, noBaseRepo, "commit", "-m", "only feat branch")
	stdout.Reset()
	stderr.Reset()
	rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", noBaseRepo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") {
		t.Fatalf("unresolvable base must exit 2 with BLOCKED, got rc=%d err=%q", rc, stderr.String())
	}
}

func TestRunLintChanged_ExclusionsPreservedForCommittedAndDirty(t *testing.T) {
	repo := initRepoWithMain(t)
	runGitInTest(t, repo, "checkout", "-b", "feat/exclusions")

	if err := os.MkdirAll(filepath.Join(repo, "stopped-using-k8s"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "svc", "gen"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "svc", "go.mod"), []byte("module example.com/svc\n\ngo 1.24.0\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "stopped-using-k8s", "old.py"), []byte("x=1\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "svc", "gen", "a.pb.go"), []byte("package gen\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "svc", "deleted.go"), []byte("package svc\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "add excluded files")
	if err := os.Remove(filepath.Join(repo, "svc", "deleted.go")); err != nil {
		t.Fatal(err)
	}

	binDir := makeToolBinDir(t, "git")
	isolateToolEnv(t, binDir)
	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

	var stdout, stderr bytes.Buffer
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("excluded-only changes must pass without linters installed, got rc=%d err=%q", rc, stderr.String())
	}
}

func TestRunLintChanged_FailClosedMissingToolsAndLoopGuard(t *testing.T) {
	t.Run("missing git", func(t *testing.T) {
		repo := initRepoWithMain(t)
		isolateToolEnv(t, t.TempDir())
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") || !strings.Contains(stderr.String(), "git") {
			t.Fatalf("missing git must block with exit 2, got rc=%d err=%q", rc, stderr.String())
		}
	})

	t.Run("missing repo root", func(t *testing.T) {
		notRepo := t.TempDir()
		binDir := makeToolBinDir(t, "git")
		isolateToolEnv(t, binDir)
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", notRepo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") {
			t.Fatalf("non-git root must block with exit 2, got rc=%d err=%q", rc, stderr.String())
		}
	})

	t.Run("missing uv", func(t *testing.T) {
		repo := initRepoWithMain(t)
		pyRoot := filepath.Join(repo, "py-svc", "app")
		if err := os.MkdirAll(filepath.Join(pyRoot, ".venv"), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname='p'\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pyRoot, "main.py"), []byte("x = 1\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		binDir := makeToolBinDir(t, "git")
		isolateToolEnv(t, binDir)
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") || !strings.Contains(stderr.String(), "uv") {
			t.Fatalf("missing uv must block with exit 2, got rc=%d err=%q", rc, stderr.String())
		}
	})

	t.Run("missing venv suggests uv sync --frozen", func(t *testing.T) {
		repo := initRepoWithMain(t)
		pyRoot := filepath.Join(repo, "py-svc", "app")
		if err := os.MkdirAll(pyRoot, fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname='p'\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pyRoot, "main.py"), []byte("x = 1\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		binDir := makeToolBinDir(t, "git")
		writeStubBin(t, binDir, "uv", `exit 0`)
		isolateToolEnv(t, binDir)
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		errText := stderr.String()
		if rc != 2 || !strings.Contains(errText, "BLOCKED") || !strings.Contains(errText, ".venv") || !strings.Contains(errText, "uv sync --frozen") || !strings.Contains(errText, "py-svc/app") {
			t.Fatalf("missing .venv must block with uv sync --frozen fix, got rc=%d err=%q", rc, errText)
		}
	})

	t.Run("uv run --no-sync ruff failure suggests uv sync --frozen", func(t *testing.T) {
		repo := initRepoWithMain(t)
		pyRoot := filepath.Join(repo, "py-svc", "app")
		if err := os.MkdirAll(filepath.Join(pyRoot, ".venv"), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pyRoot, "pyproject.toml"), []byte("[project]\nname='p'\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pyRoot, "main.py"), []byte("x = 1\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		binDir := makeToolBinDir(t, "git")
		writeStubBin(t, binDir, "uv", `echo "error: Failed to spawn: ruff" >&2; exit 2`)
		isolateToolEnv(t, binDir)
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		errText := stderr.String()
		if rc != 2 || !strings.Contains(errText, "BLOCKED") || !strings.Contains(errText, "ruff") || !strings.Contains(errText, "uv sync --frozen") || !strings.Contains(errText, "py-svc/app") {
			t.Fatalf("broken uv run --no-sync must block with uv sync --frozen fix, got rc=%d err=%q", rc, errText)
		}
	})

	t.Run("missing golangci-lint in scripts/altharness", func(t *testing.T) {
		repo := initRepoWithMain(t)
		modDir := filepath.Join(repo, "scripts", "altharness")
		if err := os.MkdirAll(modDir, fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/ah\n\ngo 1.24.0\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(modDir, "main.go"), []byte("package main\n\nfunc main() {}\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		binDir := makeToolBinDir(t, "git")
		writeStubBin(t, binDir, "go", `exit 0`)
		isolateToolEnv(t, binDir)
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		errText := stderr.String()
		if rc != 2 || !strings.Contains(errText, "BLOCKED") || !strings.Contains(errText, "golangci-lint") {
			t.Fatalf("missing golangci-lint in scripts/altharness must block, got rc=%d err=%q", rc, errText)
		}
	})

	t.Run("missing biome in biome-configured TS project", func(t *testing.T) {
		repo := initRepoWithMain(t)
		tsRoot := filepath.Join(repo, "alt-frontend-sv")
		if err := os.MkdirAll(filepath.Join(tsRoot, "src"), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tsRoot, "package.json"), []byte("{}\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tsRoot, "biome.json"), []byte("{}\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tsRoot, "src", "app.ts"), []byte("export const x = 1;\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		binDir := makeToolBinDir(t, "git")
		isolateToolEnv(t, binDir)
		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
		errText := stderr.String()
		if rc != 2 || !strings.Contains(errText, "BLOCKED") || !strings.Contains(errText, "biome") {
			t.Fatalf("missing biome must block with exit 2, got rc=%d err=%q", rc, errText)
		}
	})

	t.Run("loop guard allows stop while still reporting BLOCKED list", func(t *testing.T) {
		repo := initRepoWithMain(t)
		tsRoot := filepath.Join(repo, "alt-frontend-sv")
		if err := os.MkdirAll(filepath.Join(tsRoot, "src"), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tsRoot, "package.json"), []byte("{}\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tsRoot, "biome.json"), []byte("{}\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tsRoot, "src", "app.ts"), []byte("export const x = 1;\n"), fsperm.File); err != nil {
			t.Fatal(err)
		}
		binDir := makeToolBinDir(t, "git")
		isolateToolEnv(t, binDir)

		var stdout, stderr bytes.Buffer
		rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":true}`), &stdout, &stderr)
		if rc != 0 {
			t.Fatalf("stop_hook_active=true must allow stop (exit 0), got rc=%d", rc)
		}
		if !strings.Contains(stderr.String(), "BLOCKED") || !strings.Contains(stderr.String(), "biome") {
			t.Fatalf("stop_hook_active=true must still print BLOCKED list to stderr, got %q", stderr.String())
		}

		origLayers, origDocdag, origLint := agyRunLayersFn, agyRunDocdagValidateFn, agyRunChangedLintFn
		t.Cleanup(func() {
			agyRunLayersFn = origLayers
			agyRunDocdagValidateFn = origDocdag
			agyRunChangedLintFn = origLint
		})
		agyRunLayersFn = func(_ context.Context, _ string) (int, string) { return 0, "" }
		agyRunDocdagValidateFn = func(_ context.Context, _ string) (int, string) { return 0, "" }
		agyRunChangedLintFn = defaultAgyRunChangedLint

		stdout.Reset()
		stderr.Reset()
		hookRC := RunAgyHook(context.Background(), []string{"stop"}, strings.NewReader(`{"conversationId":"c-blk","cwd":"`+repo+`","continuationActive":false,"terminationReason":"NO_TOOL_CALL"}`), &stdout, &stderr)
		if hookRC != 0 || !strings.Contains(stdout.String(), `"decision":"continue"`) || !strings.Contains(stdout.String(), "BLOCKED") {
			t.Fatalf("agy stop first pass must continue on BLOCKED, got rc=%d out=%s", hookRC, stdout.String())
		}

		stdout.Reset()
		stderr.Reset()
		hookRC = RunAgyHook(context.Background(), []string{"stop"}, strings.NewReader(`{"conversationId":"c-blk","cwd":"`+repo+`","continuationActive":true,"terminationReason":"NO_TOOL_CALL"}`), &stdout, &stderr)
		if hookRC != 0 || !strings.Contains(stdout.String(), `"decision":"allow"`) || !strings.Contains(stdout.String(), "BLOCKED") {
			t.Fatalf("agy stop continuationActive=true must allow while printing BLOCKED reason, got rc=%d out=%s", hookRC, stdout.String())
		}
	})
}

func TestRunLintChanged_AstGrepChangedFilesOnlyAndMissingBinaryBlocked(t *testing.T) {
	realRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	ruleBytes, err := os.ReadFile(filepath.Join(realRoot, "scripts", "lint", "ast-grep", "rules", "go-no-octal-filemode-literal.yml"))
	if err != nil {
		t.Fatalf("read ast-grep rule: %v", err)
	}
	sgCfgBytes, err := os.ReadFile(filepath.Join(realRoot, "scripts", "lint", "ast-grep", "sgconfig.yml"))
	if err != nil {
		t.Fatalf("read sgconfig.yml: %v", err)
	}

	repo := initRepoWithMain(t)
	if err := os.MkdirAll(filepath.Join(repo, "scripts", "lint", "ast-grep", "rules"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "lint", "ast-grep", "sgconfig.yml"), sgCfgBytes, fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "scripts", "lint", "ast-grep", "rules", "go-no-octal-filemode-literal.yml"), ruleBytes, fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	untouchedBad := "package pkg\n\nimport \"os\"\n\nfunc old() { _ = os.WriteFile(\"a\", nil, 0o644) }\n"
	if err := os.WriteFile(filepath.Join(repo, "pkg", "untouched.go"), []byte(untouchedBad), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", ".")
	runGitInTest(t, repo, "commit", "-m", "seed sgconfig and untouched legacy violation")
	runGitInTest(t, repo, "checkout", "-b", "feat/ast-grep-test")

	// 1. Missing ast-grep binary when changed files exist -> BLOCKED.
	realAstGrep, astErr := defaultResolveAstGrep()
	if err := os.WriteFile(filepath.Join(repo, "pkg", "clean.go"), []byte("package pkg\n\nfunc ok() {}\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	binDir := makeToolBinDir(t, "git")
	isolateToolEnv(t, binDir)
	var stdout, stderr bytes.Buffer
	rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") || !strings.Contains(stderr.String(), "ast-grep") {
		t.Fatalf("missing ast-grep must exit 2 with BLOCKED, got rc=%d err=%q", rc, stderr.String())
	}

	// 2. Real ast-grep passes on clean changed file even though untouched.go violates rule.
	if astErr != nil {
		t.Skip("ast-grep not available on host")
	}
	binDirWithAst := makeToolBinDir(t, "git")
	if err := os.Symlink(realAstGrep, filepath.Join(binDirWithAst, "ast-grep")); err != nil {
		t.Fatal(err)
	}
	isolateToolEnv(t, binDirWithAst)
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("clean changed file should pass ast-grep (untouched.go excluded), rc=%d err=%q", rc, stderr.String())
	}

	// 3. Real ast-grep catches violation in changed file.
	changedBad := "package pkg\n\nimport \"os\"\n\nfunc bad() { _ = os.WriteFile(\"b\", nil, 0o644) }\n"
	if err := os.WriteFile(filepath.Join(repo, "pkg", "clean.go"), []byte(changedBad), fsperm.File); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	rc = RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr)
	if rc == 0 || !strings.Contains(stderr.String(), "go-no-octal-filemode-literal") {
		t.Fatalf("changed violating file must fail ast-grep, got rc=%d err=%q", rc, stderr.String())
	}

	// 4. Missing ast-grep via injectable seam also reports BLOCKED.
	origAst := lintResolveAstGrepFn
	t.Cleanup(func() { lintResolveAstGrepFn = origAst })
	lintResolveAstGrepFn = func() (string, error) { return "", os.ErrNotExist }
	stdout.Reset()
	stderr.Reset()
	rc = RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") || !strings.Contains(stderr.String(), "ast-grep") {
		t.Fatalf("injectable missing ast-grep must exit 2 with BLOCKED, got rc=%d err=%q", rc, stderr.String())
	}
}

func TestRunLintChanged_MissingGolangciLintNormalModuleBlocked(t *testing.T) {
	repo := initRepoWithMain(t)
	modDir := filepath.Join(repo, "svc", "app")
	if err := os.MkdirAll(filepath.Join(modDir, "pkg"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/svc\n\ngo 1.24.0\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "pkg", "a.go"), []byte("package pkg\n\nfunc F() {}\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}

	binDir := makeToolBinDir(t, "git")
	isolateToolEnv(t, binDir)
	var stdout, stderr bytes.Buffer
	rc := RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") || !strings.Contains(stderr.String(), "golangci-lint") {
		t.Fatalf("missing golangci-lint in normal Go module must exit 2 with BLOCKED, got rc=%d err=%q", rc, stderr.String())
	}
}

func TestRunLintChanged_RunsCommentCheckOnSameMergeBase(t *testing.T) {
	repo := initRepoWithMain(t)
	runGitInTest(t, repo, "checkout", "-b", "feat/comment-gate")

	if err := os.MkdirAll(filepath.Join(repo, "scripts"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	committedBad := "#!/bin/sh\n# committed comment one\n# committed comment two\necho hi\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts", "bad.sh"), []byte(committedBad), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, repo, "add", "scripts/bad.sh")
	runGitInTest(t, repo, "commit", "-m", "add script with two comment lines")
	runGitInTest(t, repo, "branch", "after-bad", "HEAD")

	binDir := makeToolBinDir(t, "git")
	isolateToolEnv(t, binDir)
	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

	var stdout, stderr bytes.Buffer
	rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr)
	if rc == 0 || !strings.Contains(stderr.String(), "scripts/bad.sh:2: 2 consecutive comment lines added (max 1)") {
		t.Fatalf("expected comment-check failure on committed diff, got rc=%d err=%q", rc, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	rc = RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "scripts/bad.sh:2:") {
		t.Fatalf("--hook mode should exit 2 on comment-check violation, got rc=%d err=%q", rc, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	rc = RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", repo}, strings.NewReader(`{"stop_hook_active":true}`), &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("--hook mode with stop_hook_active=true should allow stop on comment violation, got rc=%d err=%q", rc, stderr.String())
	}

	t.Setenv("ALT_HARNESS_BASE", "after-bad")
	if err := os.WriteFile(filepath.Join(repo, "scripts", "gen.sh"), []byte("#!/bin/sh\n# Code generated by tool; DO NOT EDIT.\n# one\n# two\necho gen\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if rc := RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr); rc != 0 {
		t.Fatalf("clean diff after ALT_HARNESS_BASE with generated header should pass, got rc=%d err=%q", rc, stderr.String())
	}

	if err := os.WriteFile(filepath.Join(repo, "scripts", "untracked.sh"), []byte("#!/bin/sh\n# u1\n# u2\necho u\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	rc = RunLintChanged(context.Background(), []string{"--root", repo}, &stdout, &stderr)
	if rc == 0 || !strings.Contains(stderr.String(), "scripts/untracked.sh:2: 2 consecutive comment lines added (max 1)") {
		t.Fatalf("expected comment-check failure on untracked file, got rc=%d err=%q", rc, stderr.String())
	}

	noBaseRepo := initTestGitRepo(t)
	if err := os.WriteFile(filepath.Join(noBaseRepo, "a.sh"), []byte("#!/bin/sh\n# a\n# b\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	runGitInTest(t, noBaseRepo, "add", "a.sh")
	runGitInTest(t, noBaseRepo, "commit", "-m", "only non-main branch")
	t.Setenv("ALT_HARNESS_BASE", "")
	stdout.Reset()
	stderr.Reset()
	rc = RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", noBaseRepo}, strings.NewReader(`{"stop_hook_active":false}`), &stdout, &stderr)
	if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") {
		t.Fatalf("unresolvable base must follow BLOCKED handling, got rc=%d err=%q", rc, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	rc = RunLintChangedWithStdin(context.Background(), []string{"--hook", "--root", noBaseRepo}, strings.NewReader(`{"stop_hook_active":true}`), &stdout, &stderr)
	if rc != 0 || !strings.Contains(stderr.String(), "BLOCKED") {
		t.Fatalf("stop_hook_active=true on BLOCKED base must exit 0 and print BLOCKED, got rc=%d err=%q", rc, stderr.String())
	}
}
