package affected

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/fsperm"
	"alt/scripts/altharness/internal/lint"
)

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFixtureFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), fsperm.File); err != nil {
		t.Fatal(err)
	}
}

func writeExecFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := fsperm.WriteExecutable(full, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

func initFixtureRepo(t *testing.T, branch string) string {
	t.Helper()
	repo := t.TempDir()
	gitCmd(t, repo, "init", "-b", branch, "-q")
	gitCmd(t, repo, "config", "user.email", "test@example.com")
	gitCmd(t, repo, "config", "user.name", "Test User")

	writeFixtureFile(t, repo, "scripts/lint/repo.sh", "#!/usr/bin/env bash\nexit 0\n")
	writeFixtureFile(t, repo, "scripts/lint/compose.sh", "#!/usr/bin/env bash\nexit 0\n")
	writeFixtureFile(t, repo, "scripts/lint/adr.sh", "#!/usr/bin/env bash\nexit 0\n")
	writeFixtureFile(t, repo, "scripts/lint/pact.sh", "#!/usr/bin/env bash\nexit 0\n")
	writeFixtureFile(t, repo, "scripts/lint/e2e.sh", "#!/usr/bin/env bash\nexit 0\n")
	writeFixtureFile(t, repo, "scripts/lint/harness.sh", "#!/usr/bin/env bash\nexit 0\n")

	writeFixtureFile(t, repo, "svc-a/go.mod", "module svca\n\ngo 1.24\n")
	writeFixtureFile(t, repo, "svc-a/main.go", "package main\n")
	writeFixtureFile(t, repo, "svc-a/sub/go.mod", "module svcasub\n\ngo 1.24\n")
	writeFixtureFile(t, repo, "svc-a/sub/main.go", "package main\n")
	writeFixtureFile(t, repo, "scripts/pyproject.toml", "[project]\nname = \"scripts\"\n")
	writeFixtureFile(t, repo, "scripts/altharness/go.mod", "module harness\n\ngo 1.24\n")
	writeFixtureFile(t, repo, "scripts/altharness/main.go", "package main\n")

	writeFixtureFile(t, repo, "compose/compose.yaml", "services: {}\n")
	writeFixtureFile(t, repo, "deploy/host.yaml", "hosts: []\n")
	writeFixtureFile(t, repo, "docs/ADR/000001.md", "# ADR 1\n")
	writeFixtureFile(t, repo, "docdag.yaml", "preset: adr\n")
	writeFixtureFile(t, repo, "pacts/a-b.json", "{}\n")
	writeFixtureFile(t, repo, "svc-a/pacts/c-d.json", "{}\n")
	writeFixtureFile(t, repo, "e2e/spec.ts", "export {}\n")

	manifest := `[[rules]]
name = "compose"
paths = ["compose/**"]
targets = ["compose", "scripts", "e2e"]

[[rules]]
name = "deploy"
paths = ["deploy/**"]
targets = ["scripts"]

[[rules]]
name = "adr"
paths = ["docs/ADR/**", "docdag.yaml"]
targets = ["adr"]

[[rules]]
name = "pact"
paths = ["pacts/**", "*/pacts/**"]
targets = ["pact"]

[[rules]]
name = "e2e"
paths = ["e2e/**"]
targets = ["e2e"]

[[rules]]
name = "harness"
paths = ["scripts/altharness/**"]
targets = ["harness"]
`
	writeFixtureFile(t, repo, "scripts/lint/affected.toml", manifest)

	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-q", "-m", "initial")
	return repo
}

func TestBaseResolutionPrecedenceAndBlocked(t *testing.T) {
	t.Run("missing all base candidates exits 2 with BLOCKED", func(t *testing.T) {
		repo := initFixtureRepo(t, "feature-only")
		t.Setenv("ALT_HARNESS_BASE", "")
		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"--repo-root", repo}, &out, &errb)
		if code != 2 {
			t.Fatalf("code=%d want 2; out=%q err=%q", code, out.String(), errb.String())
		}
		if !strings.Contains(out.String()+errb.String(), "BLOCKED") {
			t.Fatalf("expected BLOCKED in output, got out=%q err=%q", out.String(), errb.String())
		}
	})

	t.Run("precedence flag > env > origin/main > main", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		baseMain := gitCmd(t, repo, "rev-parse", "HEAD")

		writeFixtureFile(t, repo, "docs/ADR/000002.md", "# ADR 2\n")
		gitCmd(t, repo, "add", "docs/ADR/000002.md")
		gitCmd(t, repo, "commit", "-q", "-m", "c2")
		originMain := gitCmd(t, repo, "rev-parse", "HEAD")
		gitCmd(t, repo, "update-ref", "refs/remotes/origin/main", originMain)

		writeFixtureFile(t, repo, "e2e/spec2.ts", "export {}\n")
		gitCmd(t, repo, "add", "e2e/spec2.ts")
		gitCmd(t, repo, "commit", "-q", "-m", "c3")

		t.Setenv("ALT_HARNESS_BASE", "")
		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"--repo-root", repo}, &out, &errb)
		if code != 0 {
			t.Fatalf("origin/main fallback code=%d err=%s", code, errb.String())
		}
		got := strings.TrimSpace(out.String())
		if got != "e2e\nrepo" {
			t.Fatalf("origin/main targets=%q, want e2e\\nrepo", got)
		}

		t.Setenv("ALT_HARNESS_BASE", baseMain)
		out.Reset()
		errb.Reset()
		code = Run(context.Background(), []string{"--repo-root", repo}, &out, &errb)
		if code != 0 {
			t.Fatalf("env base code=%d err=%s", code, errb.String())
		}
		got = strings.TrimSpace(out.String())
		if got != "adr\ne2e\nrepo" {
			t.Fatalf("env base targets=%q, want adr\\ne2e\\nrepo", got)
		}

		out.Reset()
		errb.Reset()
		code = Run(context.Background(), []string{"--repo-root", repo, "--base", originMain}, &out, &errb)
		if code != 0 {
			t.Fatalf("flag base code=%d err=%s", code, errb.String())
		}
		got = strings.TrimSpace(out.String())
		if got != "e2e\nrepo" {
			t.Fatalf("flag base targets=%q, want e2e\\nrepo", got)
		}
	})
}

func TestResolveLongestPrefixManifestUntrackedAndJSON(t *testing.T) {
	repo := initFixtureRepo(t, "main")
	gitCmd(t, repo, "checkout", "-q", "-b", "feat")

	writeFixtureFile(t, repo, "svc-a/sub/new.go", "package main\n")
	gitCmd(t, repo, "add", "svc-a/sub/new.go")
	gitCmd(t, repo, "commit", "-q", "-m", "sub change")

	writeFixtureFile(t, repo, "compose/extra.yaml", "services: {}\n")
	writeFixtureFile(t, repo, "svc-a/pacts/new-pact.json", "{}\n")

	t.Setenv("ALT_HARNESS_BASE", "")
	var out, errb bytes.Buffer
	code := Run(context.Background(), []string{"--repo-root", repo, "--format", "json"}, &out, &errb)
	if code != 0 {
		t.Fatalf("code=%d err=%s", code, errb.String())
	}

	var res ResolveResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("invalid json: %v\nraw=%s", err, out.String())
	}
	wantTargets := []string{"compose", "e2e", "pact", "repo", "scripts", "svc-a", "svc-a/sub"}
	if strings.Join(res.Targets, ",") != strings.Join(wantTargets, ",") {
		t.Fatalf("targets=%v, want %v (changed=%v)", res.Targets, wantTargets, res.ChangedFiles)
	}
}

func TestDoctorAllFourChecksFailClosedAndPass(t *testing.T) {
	t.Run("healthy repo with CI workflow passes", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		wf := `name: CI
on:
  pull_request:
    paths:
      - 'docs/ADR/**'
      - 'docdag.yaml'
      - '!**/README.md'
jobs:
  lint:
    runs-on: ubuntu-latest
    steps:
      - env:
          TARGET: adr
        run: ./scripts/lint/run.sh "$TARGET"
`
		writeFixtureFile(t, repo, ".github/workflows/adr.yaml", wf)
		gitCmd(t, repo, "add", ".")
		gitCmd(t, repo, "commit", "-q", "-m", "add wf")

		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"doctor", "--repo-root", repo}, &out, &errb)
		if code != 0 {
			t.Fatalf("expected PASS, got code=%d out=%s err=%s", code, out.String(), errb.String())
		}
	})

	t.Run("check 1 unreachable target fails", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		writeFixtureFile(t, repo, "scripts/lint/orphan.sh", "#!/usr/bin/env bash\nexit 0\n")
		gitCmd(t, repo, "add", ".")
		gitCmd(t, repo, "commit", "-q", "-m", "orphan target")

		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"doctor", "--repo-root", repo}, &out, &errb)
		if code != 1 {
			t.Fatalf("expected exit 1, got code=%d out=%s err=%s", code, out.String(), errb.String())
		}
		if !strings.Contains(out.String()+errb.String(), "orphan") {
			t.Fatalf("expected finding mentioning orphan, got out=%s err=%s", out.String(), errb.String())
		}
	})

	t.Run("check 2 unknown manifest target fails", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		raw, err := os.ReadFile(filepath.Join(repo, "scripts/lint/affected.toml"))
		if err != nil {
			t.Fatal(err)
		}
		extra := string(raw) + "\n[[rules]]\nname = \"bad\"\npaths = [\"deploy/**\"]\ntargets = [\"no-such-target\"]\n"
		writeFixtureFile(t, repo, "scripts/lint/affected.toml", extra)
		gitCmd(t, repo, "add", ".")
		gitCmd(t, repo, "commit", "-q", "-m", "bad target")

		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"doctor", "--repo-root", repo}, &out, &errb)
		if code != 1 {
			t.Fatalf("expected exit 1, got code=%d out=%s err=%s", code, out.String(), errb.String())
		}
		if !strings.Contains(out.String()+errb.String(), "no-such-target") {
			t.Fatalf("expected finding mentioning no-such-target, got out=%s err=%s", out.String(), errb.String())
		}
	})

	t.Run("check 3 dead manifest glob fails", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		raw, err := os.ReadFile(filepath.Join(repo, "scripts/lint/affected.toml"))
		if err != nil {
			t.Fatal(err)
		}
		extra := string(raw) + "\n[[rules]]\nname = \"dead\"\npaths = [\"does-not-exist/**\"]\ntargets = [\"adr\"]\n"
		writeFixtureFile(t, repo, "scripts/lint/affected.toml", extra)
		gitCmd(t, repo, "add", ".")
		gitCmd(t, repo, "commit", "-q", "-m", "dead glob")

		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"doctor", "--repo-root", repo}, &out, &errb)
		if code != 1 {
			t.Fatalf("expected exit 1, got code=%d out=%s err=%s", code, out.String(), errb.String())
		}
		if !strings.Contains(out.String()+errb.String(), "does-not-exist/**") {
			t.Fatalf("expected finding mentioning does-not-exist/**, got out=%s err=%s", out.String(), errb.String())
		}
	})

	t.Run("check 4 CI parity detects missing glob and supports reusable workflows", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		reusable := `name: Reusable
on:
  workflow_call:
    inputs:
      working-directory:
        type: string
jobs:
  lint:
    runs-on: ubuntu-latest
    steps:
      - env:
          PROJECT_DIR: ${{ inputs.working-directory }}
        run: ./scripts/lint/run.sh "$PROJECT_DIR"
`
		caller := `name: Caller
on:
  pull_request:
    paths: ['svc-a/**', 'deploy/**', '!**/README.md']
jobs:
  run:
    uses: ./.github/workflows/reusable-lint.yaml
    with:
      working-directory: 'svc-a'
`
		writeFixtureFile(t, repo, ".github/workflows/reusable-lint.yaml", reusable)
		writeFixtureFile(t, repo, ".github/workflows/caller.yaml", caller)
		gitCmd(t, repo, "add", ".")
		gitCmd(t, repo, "commit", "-q", "-m", "add caller wf")

		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"doctor", "--repo-root", repo}, &out, &errb)
		if code != 1 {
			t.Fatalf("expected exit 1 for CI parity gap, got code=%d out=%s err=%s", code, out.String(), errb.String())
		}
		combined := out.String() + errb.String()
		if !strings.Contains(combined, "deploy/**") || !strings.Contains(combined, "svc-a") {
			t.Fatalf("expected CI parity finding for deploy/** -> svc-a, got:\n%s", combined)
		}
	})
}

func TestRunModeTableEvidenceAndFailureStatus(t *testing.T) {
	t.Run("all pass writes evidence JSON and exits 0", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		stub := `#!/usr/bin/env bash
echo "ran target $1"
exit 0
`
		writeExecFile(t, repo, "scripts/lint/run.sh", stub)
		gitCmd(t, repo, "add", "scripts/lint/run.sh")
		gitCmd(t, repo, "commit", "-q", "-m", "add run.sh")

		gitCmd(t, repo, "checkout", "-q", "-b", "feat")
		writeFixtureFile(t, repo, "docs/ADR/000002.md", "# ADR 2\n")
		gitCmd(t, repo, "add", "docs/ADR/000002.md")
		gitCmd(t, repo, "commit", "-q", "-m", "adr change")
		headSHA := gitCmd(t, repo, "rev-parse", "HEAD")

		t.Setenv("ALT_HARNESS_BASE", "")
		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"--repo-root", repo, "--run"}, &out, &errb)
		if code != 0 {
			t.Fatalf("code=%d want 0; out=%s err=%s", code, out.String(), errb.String())
		}
		text := out.String()
		if !strings.Contains(text, "ran target adr") || !strings.Contains(text, "ran target repo") {
			t.Fatalf("expected streamed output, got:\n%s", text)
		}
		if !strings.Contains(text, "PASS") || !strings.Contains(text, "|") {
			t.Fatalf("expected summary table with PASS, got:\n%s", text)
		}

		evPath := filepath.Join(repo, ".harness", "evidence", "affected", headSHA+".json")
		raw, err := os.ReadFile(evPath)
		if err != nil {
			t.Fatalf("missing evidence file %s: %v", evPath, err)
		}
		var ev RunEvidence
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatalf("invalid evidence json: %v\n%s", err, raw)
		}
		if ev.Head != headSHA || ev.Dirty {
			t.Fatalf("ev head=%q dirty=%v, want head=%q dirty=false", ev.Head, ev.Dirty, headSHA)
		}
		if len(ev.Results) != 2 || ev.Results[0].Target != "adr" || ev.Results[1].Target != "repo" {
			t.Fatalf("unexpected results: %+v", ev.Results)
		}
	})

	t.Run("fail and blocked targets exit 1 and mark dirty true", func(t *testing.T) {
		repo := initFixtureRepo(t, "main")
		stub := `#!/usr/bin/env bash
if [ "$1" = "adr" ]; then
  echo "BLOCKED: missing docdag" >&2
  exit 2
fi
echo "lint failed for $1" >&2
exit 1
`
		writeExecFile(t, repo, "scripts/lint/run.sh", stub)
		gitCmd(t, repo, "add", "scripts/lint/run.sh")
		gitCmd(t, repo, "commit", "-q", "-m", "add failing run.sh")

		writeFixtureFile(t, repo, "docs/ADR/000003.md", "# dirty ADR\n")
		headSHA := gitCmd(t, repo, "rev-parse", "HEAD")

		t.Setenv("ALT_HARNESS_BASE", "")
		var out, errb bytes.Buffer
		code := Run(context.Background(), []string{"--repo-root", repo, "--run"}, &out, &errb)
		if code != 1 {
			t.Fatalf("code=%d want 1; out=%s err=%s", code, out.String(), errb.String())
		}
		text := out.String()
		if !strings.Contains(text, "BLOCKED") || !strings.Contains(text, "FAIL") {
			t.Fatalf("expected BLOCKED and FAIL in table, got:\n%s", text)
		}

		evPath := filepath.Join(repo, ".harness", "evidence", "affected", headSHA+".json")
		raw, err := os.ReadFile(evPath)
		if err != nil {
			t.Fatalf("missing evidence file: %v", err)
		}
		var ev RunEvidence
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Fatalf("invalid evidence json: %v", err)
		}
		if !ev.Dirty {
			t.Fatalf("expected dirty=true in evidence")
		}
		if len(ev.Results) != 2 || ev.Results[0].Status != "BLOCKED" || ev.Results[1].Status != "FAIL" {
			t.Fatalf("unexpected statuses: %+v", ev.Results)
		}
	})
}

func TestWorkflowExtractorForLoopAndInlinePaths(t *testing.T) {
	dir := t.TempDir()
	wf := `name: Proxies
on:
  pull_request:
    paths: ['a/**', 'b/**', '!**/CLAUDE.md']
jobs:
  ci:
    runs-on: ubuntu-latest
    steps:
      - run: |
          for dir in \
            a \
            b; do
            ./scripts/lint/run.sh "$dir"
          done
`
	writeFixtureFile(t, dir, ".github/workflows/proxies.yaml", wf)
	specs, err := ParseWorkflowDir(filepath.Join(dir, ".github", "workflows"))
	if err != nil {
		t.Fatalf("ParseWorkflowDir: %v", err)
	}
	if len(specs) != 1 {
		t.Fatalf("specs=%+v, want 1", specs)
	}
	if strings.Join(specs[0].Targets, ",") != "a,b" {
		t.Fatalf("targets=%v, want [a b]", specs[0].Targets)
	}
	if strings.Join(specs[0].PRPaths, ",") != "a/**,b/**,!**/CLAUDE.md" {
		t.Fatalf("paths=%v", specs[0].PRPaths)
	}
}

func TestRealRepoAffectedSelectsScriptsForCiGate(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := ""
	for {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(ManifestRelPath))); err == nil {
			repoRoot = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repo root with scripts/lint/affected.toml not found")
		}
		dir = parent
	}

	m, err := LoadManifest(repoRoot)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	allTargets, err := lint.ListTargets(repoRoot)
	if err != nil {
		t.Fatalf("ListTargets: %v", err)
	}
	changed := ".github/workflows/scripts/ci-gate.py"
	targets, err := ResolvePaths(repoRoot, m, allTargets, []string{changed})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if !slices.Contains(targets, "scripts") {
		t.Fatalf("changing %s selected targets %v, want scripts included", changed, targets)
	}

	specs, err := ParseWorkflowDir(filepath.Join(repoRoot, ".github", "workflows"))
	if err != nil {
		t.Fatalf("ParseWorkflowDir: %v", err)
	}
	foundWorkflow := false
	for _, spec := range specs {
		if spec.File != "scripts-python.yml" {
			continue
		}
		foundWorkflow = true
		pats, err := compilePatterns(spec.PRPaths)
		if err != nil {
			t.Fatalf("compilePatterns(scripts-python.yml): %v", err)
		}
		matched, _ := matchOrderedPatterns(pats, changed)
		if !matched {
			t.Fatalf("scripts-python.yml pull_request paths %v do not match %s", spec.PRPaths, changed)
		}
	}
	if !foundWorkflow {
		t.Fatal("scripts-python.yml not found in ParseWorkflowDir")
	}
}
