package lang

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/fsperm"
)

func TestQueryDevDepInProcessTOML(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		tomlBody string
		pkg      string
		want     string
		wantRC   int
	}{
		{
			name:     "declared with version specifier",
			tomlBody: "[dependency-groups]\ndev = [\"ruff>=0.15.0\", \"bandit>=1.9.0\", \"pyrefly>=1.1.1\"]\n",
			pkg:      "bandit",
			want:     "declared",
			wantRC:   0,
		},
		{
			name:     "normalized PEP 503 name with extras",
			tomlBody: "[dependency-groups]\ndev = [\"Py_Refly[extra]>=1.0; python_version >= '3.12'\"]\n",
			pkg:      "py-refly",
			want:     "declared",
			wantRC:   0,
		},
		{
			name:     "case-insensitive name with extras",
			tomlBody: "[dependency-groups]\ndev = [\"PyRefly[extra]>=1.0\"]\n",
			pkg:      "pyrefly",
			want:     "declared",
			wantRC:   0,
		},
		{
			name:     "not declared when absent from dev group",
			tomlBody: "[dependency-groups]\ndev = [\"ruff>=0.15.0\"]\n",
			pkg:      "pyrefly",
			want:     "not-declared",
			wantRC:   0,
		},
		{
			name:     "empty pyproject returns not-declared",
			tomlBody: "",
			pkg:      "bandit",
			want:     "not-declared",
			wantRC:   0,
		},
		{
			name:     "non-string include-group entry ignored safely",
			tomlBody: "[dependency-groups]\ndev = [{include-group = \"lint\"}, \"bandit==1.9.0\"]\n",
			pkg:      "bandit",
			want:     "declared",
			wantRC:   0,
		},
		{
			name:     "invalid TOML fails closed",
			tomlBody: "[dependency-groups\ndev = [\n",
			pkg:      "bandit",
			want:     "",
			wantRC:   1,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte(tc.tomlBody), fsperm.File); err != nil {
				t.Fatal(err)
			}
			var errBuf bytes.Buffer
			got, rc := queryDevDep(dir, tc.pkg, &errBuf)
			if rc != tc.wantRC || got != tc.want {
				t.Fatalf("queryDevDep(%q) = (%q, %d), want (%q, %d); stderr=%q", tc.pkg, got, rc, tc.want, tc.wantRC, errBuf.String())
			}
		})
	}
}

func TestQueryDevDepParsesRealRepoPyprojects(t *testing.T) {
	t.Parallel()
	repo := findRepo(t)
	checks := []struct {
		dir     string
		bandit  string
		pyrefly string
	}{
		{"news-creator/app", "declared", "declared"},
		{"scripts", "not-declared", "not-declared"},
		{"dashboard", "not-declared", "declared"},
		{"monitors/utilizer", "not-declared", "not-declared"},
	}
	for _, tc := range checks {
		var errBuf bytes.Buffer
		bState, bRC := queryDevDep(filepath.Join(repo, tc.dir), "bandit", &errBuf)
		if bRC != 0 || bState != tc.bandit {
			t.Errorf("%s bandit: got (%q, %d), want (%q, 0), stderr=%q", tc.dir, bState, bRC, tc.bandit, errBuf.String())
		}
		pState, pRC := queryDevDep(filepath.Join(repo, tc.dir), "pyrefly", &errBuf)
		if pRC != 0 || pState != tc.pyrefly {
			t.Errorf("%s pyrefly: got (%q, %d), want (%q, 0), stderr=%q", tc.dir, pState, pRC, tc.pyrefly, errBuf.String())
		}
	}
}

func TestRunPythonRequiresUvInPath(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts", "lint"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := fsperm.WriteExecutable(filepath.Join(repo, "scripts", "lint", "run.sh"), []byte("#!/usr/bin/env bash\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "svc-py"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "svc-py", "pyproject.toml"), []byte(""), fsperm.File); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	t.Chdir(repo)

	var out, errBuf bytes.Buffer
	rc := RunPython(context.Background(), []string{"svc-py"}, &out, &errBuf)
	if rc != 1 {
		t.Fatalf("rc=%d, want 1 (stdout=%q stderr=%q)", rc, out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "Required command not found in PATH: uv") {
		t.Fatalf("stderr=%q missing required uv message", errBuf.String())
	}
}

func setupPythonRunnerFixture(t *testing.T, pyprojectBody string) (repo string, uvLog string) {
	t.Helper()
	repo = t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "scripts", "lint"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := fsperm.WriteExecutable(filepath.Join(repo, "scripts", "lint", "run.sh"), []byte("#!/usr/bin/env bash\n")); err != nil {
		t.Fatal(err)
	}
	svc := filepath.Join(repo, "svc-py")
	if err := os.MkdirAll(svc, fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc, "pyproject.toml"), []byte(pyprojectBody), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc, "app.py"), []byte("x: int = 1\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}

	stubBin := t.TempDir()
	uvLog = filepath.Join(t.TempDir(), "uv.log")
	uvScript := `#!/usr/bin/env bash
printf '%s\n' "$*" >> "` + uvLog + `"
case "$*" in
  *"ruff check --no-cache"*)
    echo "canary.py:1:8: F401 unused import"
    exit 1
    ;;
  *"bandit -r "*"canary"*)
    echo "Issue: [B602:subprocess_popen_with_shell_equals_true]"
    exit 1
    ;;
  *"pyrefly check --config"*)
    echo "ERROR bad-assignment: str is not assignable to int"
    exit 1
    ;;
  *"bandit -r ."*)
    echo "Total lines of code: 1"
    exit 0
    ;;
esac
exit 0
`
	if err := fsperm.WriteExecutable(filepath.Join(stubBin, "uv"), []byte(uvScript)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(repo)
	return repo, uvLog
}

func TestRunPython_SingleSyncWhenPyreflyDeclared(t *testing.T) {
	pyproject := `[project]
name = "svc-py"
requires-python = ">=3.14"

[dependency-groups]
dev = ["ruff>=0.15.0", "bandit>=1.9.0", "pyrefly>=1.1.1"]
`
	_, uvLog := setupPythonRunnerFixture(t, pyproject)

	var out, errBuf bytes.Buffer
	rc := RunPython(context.Background(), []string{"svc-py"}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("RunPython failed: rc=%d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errBuf.String())
	}
	raw := string(readTestFile(t, uvLog))
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if strings.Contains(raw, "python -c") {
		t.Fatalf("queryDevDep must not spawn uv python -c:\n%s", raw)
	}
	syncIdx := -1
	for i, line := range lines {
		if line == "sync --frozen --all-extras --group dev" {
			syncIdx = i
			break
		}
	}
	if syncIdx < 0 {
		t.Fatalf("expected single 'uv sync --frozen --all-extras --group dev' call:\n%s", raw)
	}
	afterSync := lines[syncIdx+1:]
	for _, want := range []string{
		"run --no-sync ruff check .",
		"run --no-sync ruff format --check .",
		"run --no-sync bandit -r . -ll -ii",
		"run --no-sync pyrefly check",
	} {
		found := false
		for _, line := range afterSync {
			if strings.HasPrefix(line, want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing %q after uv sync in uv log:\n%s", want, raw)
		}
	}
	for _, line := range afterSync {
		if strings.Contains(line, "--only-group dev") {
			t.Errorf("post-sync step must not tear down .venv with --only-group dev: %q", line)
		}
	}
}

func TestRunPython_KeepsOnlyGroupDevWhenPyreflyNotDeclared(t *testing.T) {
	pyproject := `[project]
name = "svc-py"
requires-python = ">=3.14"

[dependency-groups]
dev = ["ruff>=0.15.0"]
`
	_, uvLog := setupPythonRunnerFixture(t, pyproject)

	var out, errBuf bytes.Buffer
	rc := RunPython(context.Background(), []string{"svc-py"}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("RunPython failed: rc=%d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errBuf.String())
	}
	raw := string(readTestFile(t, uvLog))
	if strings.Contains(raw, "python -c") {
		t.Fatalf("queryDevDep must not spawn uv python -c:\n%s", raw)
	}
	if strings.Contains(raw, "--all-extras") {
		t.Fatalf("lint-only project without pyrefly must not install --all-extras:\n%s", raw)
	}
	if !strings.Contains(raw, "run --frozen --only-group dev ruff check .") {
		t.Fatalf("expected --only-group dev for ruff check:\n%s", raw)
	}
	if !strings.Contains(raw, "run --frozen --only-group dev ruff format --check .") {
		t.Fatalf("expected --only-group dev for ruff format:\n%s", raw)
	}
}
