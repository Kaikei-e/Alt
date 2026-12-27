package meta

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/fsperm"
)

const testJobsStep = "every-test-has-a-job"

// coveredFixture holds one test file for each form in which a job runs tests.
func coveredFixture() map[string]string {
	return map[string]string{
		"scripts/lint/tests-without-a-job.toml": "",

		".github/workflows/go.yaml": `
jobs:
  unit:
    uses: ./.github/workflows/reusable-test-go.yaml
    with:
      working-directory: svc-go/app
  integration:
    runs-on: ubuntu-latest
    defaults:
      run:
        working-directory: svc-go/app
    steps:
      - run: go test -race -count=1 -tags integration ./store/...
  proxies:
    runs-on: ubuntu-latest
    steps:
      - run: |
          for dir in \
            proxies/one \
            proxies/two; do
            (cd "$dir" && go test -race -count=1 ./...)
          done
`,
		"svc-go/app/go.mod":                  "module svc\n",
		"svc-go/app/main_test.go":            "package main\n",
		"svc-go/app/store/pg_test.go":        "//go:build integration\n\npackage store\n",
		"proxies/one/go.mod":                 "module one\n",
		"proxies/one/main_test.go":           "package main\n",
		"proxies/two/go.mod":                 "module two\n",
		"proxies/two/x/x_test.go":            "package x\n",
		".github/workflows/py.yaml":          pyWorkflow("all", "pytest -v --no-cov"),
		"svc-py/pyproject.toml":              "[tool.pytest.ini_options]\ntestpaths = [\"tests\"]\n",
		"svc-py/tests/unit/test_a.py":        "",
		".github/workflows/pyverify.yaml":    pyMatrixWorkflow,
		"svc-m/app/pyproject.toml":           "",
		"svc-m/app/tests/contract/test_c.py": "",
		".github/workflows/deno.yaml": `
jobs:
  test:
    uses: ./.github/workflows/reusable-test-deno.yaml
    with:
      working-directory: perf
      test-command: "deno test --allow-all tests/ scripts/"
`,
		"perf/tests/a_test.ts":   "",
		"perf/scripts/b_test.ts": "",
		".github/workflows/rust.yaml": `
jobs:
  test:
    uses: ./.github/workflows/reusable-test-rust.yaml
    with:
      working-directory: svc-rs/app
`,
		"svc-rs/app/Cargo.toml":  "",
		"svc-rs/app/tests/it.rs": "",

		"scripts/altharness/internal/lang/simple.go": `package lang

var steps = [][]string{
	{"bash", "scripts/tests/test-one.sh"},
	{"python3", "-m", "unittest", "discover", "-s", "tests/scripts", "-p", "test_two.py"},
	{"tests/test-*-helpers.py"},
	{"go", "-C", "scripts/altharness", "test", "-race", "-count=1", "./..."},
}
`,
		"scripts/altharness/go.mod":             "module h\n",
		"scripts/altharness/internal/x_test.go": "package internal\n",
		"scripts/tests/test-one.sh":             "",
		"tests/scripts/test_two.py":             "",
		"scripts/tests/test-three-helpers.py":   "",
		"scripts/validate.sh":                   "if ! python3 \"$ROOT/scripts/tests/test-four.py\"; then exit 1; fi\n",
		"scripts/altharness/internal/lang/observability.go": `package lang

const validate = "scripts/validate.sh"
`,
		"scripts/tests/test-four.py": "",
	}
}

func pyWorkflow(jobType, command string) string {
	return `
jobs:
  test:
    uses: ./.github/workflows/reusable-test-python.yaml
    with:
      working-directory: "svc-py"
      job-type: ` + jobType + `
      test-command: '` + command + `'
`
}

const pyMatrixWorkflow = `
jobs:
  verify:
    runs-on: ubuntu-latest
    strategy:
      matrix:
        include:
          - service: svc-m/app
            python: "3.14"
    steps:
      - working-directory: ${{ matrix.service }}
        run: uv run --python "${{ matrix.python }}" pytest tests/contract/ -v --no-cov
`

func runTestJobsStep(t *testing.T, files map[string]string) (string, int) {
	t.Helper()
	repo := initTestRepo(t)
	for rel, body := range files {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), fsperm.File); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := newGit(repo, "add", "-A").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, out)
	}
	steps, err := repoSteps(repo, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		if step.Name != testJobsStep {
			continue
		}
		out, code, err := step.Run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return out, code
	}
	t.Fatalf("the repo target has no %s step, so a test file that no job runs is not reported", testJobsStep)
	return "", 0
}

func TestEveryTestHasAJobAcceptsTheFormsInUse(t *testing.T) {
	out, code := runTestJobsStep(t, coveredFixture())
	if code != 0 {
		t.Fatalf("every fixture test is run by a job, yet the check failed:\n%s", out)
	}
	if !strings.Contains(out, "OK: 14 test files") {
		t.Fatalf("the check must state how many test files it looked at, got:\n%s", out)
	}
}

func TestEveryTestHasAJobReportsWhatNothingRuns(t *testing.T) {
	cases := []struct {
		name   string
		change map[string]string
		want   string
	}{
		{"self-test that no target registers",
			map[string]string{"scripts/tests/test-orphan.sh": ""}, "scripts/tests/test-orphan.sh"},
		{"self-test named only in a comment",
			map[string]string{
				"scripts/tests/test-orphan.sh":                 "",
				"scripts/altharness/internal/lang/comments.go": "package lang\n\n// \"scripts/tests/test-orphan.sh\"\n",
			}, "scripts/tests/test-orphan.sh"},
		{"self-test with the name of a registered one in another directory",
			map[string]string{"docker/redis/test_two.py": ""}, "docker/redis/test_two.py"},
		{"python suite whose job only lints",
			map[string]string{".github/workflows/py.yaml": pyWorkflow("lint", "pytest -v")}, "svc-py/tests/unit/test_a.py"},
		{"python test outside the paths of the command",
			map[string]string{".github/workflows/py.yaml": pyWorkflow("all", "pytest -v tests/other")}, "svc-py/tests/unit/test_a.py"},
		{"python test outside testpaths",
			map[string]string{"svc-py/bench/test_b.py": ""}, "svc-py/bench/test_b.py"},
		{"go test behind a build tag that no job sets",
			map[string]string{"svc-go/app/store/c_test.go": "//go:build contract\n\npackage store\n"}, "svc-go/app/store/c_test.go"},
		{"tagged go test outside the packages of the tagged job",
			map[string]string{"svc-go/app/rest/pg_test.go": "//go:build integration\n\npackage rest\n"}, "svc-go/app/rest/pg_test.go"},
		{"go module that no job tests",
			map[string]string{"tool/go.mod": "module tool\n", "tool/main_test.go": "package main\n"}, "tool/main_test.go"},
		{"deno test outside the paths of the command",
			map[string]string{"perf/k6/c_test.ts": ""}, "perf/k6/c_test.ts"},
		{"rust integration test outside a crate",
			map[string]string{"svc-rs/tests/golden.rs": ""}, "svc-rs/tests/golden.rs"},
		{"job that never runs",
			map[string]string{".github/workflows/rust.yaml": `
jobs:
  test:
    if: false
    uses: ./.github/workflows/reusable-test-rust.yaml
    with:
      working-directory: svc-rs/app
`}, "svc-rs/app/tests/it.rs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := coveredFixture()
			maps.Copy(files, tc.change)
			out, code := runTestJobsStep(t, files)
			if code == 0 {
				t.Fatalf("no job runs %s, yet the check passed:\n%s", tc.want, out)
			}
			if got := strings.Count(out, "::error"); got != 1 || !strings.Contains(out, "file="+tc.want+"::") {
				t.Fatalf("want exactly one error, for %s, got:\n%s", tc.want, out)
			}
		})
	}
}

func TestEveryTestHasAJobAllowsOnlyExplainedAndLiveExceptions(t *testing.T) {
	const ledger = "scripts/lint/tests-without-a-job.toml"
	entry := func(path, reason string) string {
		return "[[tests]]\npath = \"" + path + "\"\nreason = \"" + reason + "\"\n"
	}
	cases := []struct {
		name   string
		ledger string
		ok     bool
	}{
		{"file with a reason", entry("lab/test_x.py", "needs a device that no runner has"), true},
		{"directory with a reason", entry("lab/", "needs a device that no runner has"), true},
		{"no reason", entry("lab/test_x.py", ""), false},
		{"entry for a file that a job does run",
			entry("lab/", "needs a device that no runner has") + entry("scripts/tests/test-one.sh", "needs a device that no runner has"), false},
		{"entry for a file that is gone",
			entry("lab/", "needs a device that no runner has") + entry("gone/test_y.py", "needs a device that no runner has"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := coveredFixture()
			files["lab/test_x.py"] = ""
			files[ledger] = tc.ledger
			out, code := runTestJobsStep(t, files)
			if (code == 0) != tc.ok {
				t.Fatalf("exit %d, want ok=%v:\n%s", code, tc.ok, out)
			}
		})
	}
}

const liveEnv = "        env:\n          LIVE_CA: \"1\"\n"

func reusableWorkflow(command, env string) string {
	return "\non:\n  workflow_call:\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - run: " + command + "\n" + env
}

func rustWorkflow(with string) string {
	return `
jobs:
  test:
    uses: ./.github/workflows/reusable-test-rust.yaml
    with:
      working-directory: svc-rs/app
` + with
}

func rustDBWorkflow(command string) string {
	return "\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - working-directory: svc-db/app\n        run: " + command + "\n"
}

// gatedFixture adds tests that skip without the job's help; the check reads this file too, so their messages are split.
func gatedFixture() map[string]string {
	files := coveredFixture()
	maps.Copy(files, map[string]string{
		"svc-go/app/live_test.go": `package main

func TestLive(t *testing.T) {
	if os.Getenv("LIVE_CA") != "1" {
		t.Skip("set ` + "LIVE_CA" + `=1 to run a disposable CA")
	}
}
`,
		".github/workflows/reusable-test-go.yaml": reusableWorkflow("go test -count=1 ./...", liveEnv),

		"svc-py/tests/unit/test_db.py": `_DSN = os.getenv("SVC_TEST_DSN", "")
pytestmark = pytest.mark.skipif(
    not _DSN,
    reason="` + "SVC_TEST_DSN" + ` not set (needs a disposable database)",
)
`,
		"svc-py/scripts/with-db.sh": "SVC_TEST_DSN=\"postgresql://127.0.0.1/svc\" \"$@\"\n",
		".github/workflows/py.yaml": pyWorkflow("all", "scripts/with-db.sh pytest -v"),

		"svc-rs/app/src/live.rs": `#[test]
fn live() {
    if std::env::var("LIVE_CA").is_err() {
        eprintln!("skipping: set ` + "LIVE_CA" + `=1 to run a disposable CA");
        return;
    }
}
`,
		".github/workflows/reusable-test-rust.yaml": reusableWorkflow("cargo test --all", liveEnv),

		"svc-db/app/Cargo.toml":       "",
		"svc-db/app/tests/it.rs":      "",
		"svc-db/app/src/store.rs":     "eprintln!(\"skipping: " + "SVC_DB_URL" + " not set\");\n",
		"svc-db/scripts/with-db.sh":   "SVC_DB_URL=\"postgres://127.0.0.1/svc\" \"$@\"\n",
		".github/workflows/db.yaml":   rustDBWorkflow("../scripts/with-db.sh cargo test --all"),
		"svc-rs/Dockerfile":           "RUN cargo build --release --features otlp --bin svc && \\\n    strip svc\n",
		".github/workflows/rust.yaml": rustWorkflow("      features: otlp\n"),
	})
	return files
}

func TestEveryTestHasAJobReportsWhatTheJobSkips(t *testing.T) {
	if out, code := runTestJobsStep(t, gatedFixture()); code != 0 {
		t.Fatalf("each condition of a fixture test is met by its job, yet the check failed:\n%s", out)
	}
	cases := []struct {
		name   string
		change map[string]string
		want   string
	}{
		{"go test whose variable no job sets",
			map[string]string{".github/workflows/reusable-test-go.yaml": reusableWorkflow("go test -count=1 ./...", "")}, "svc-go/app/live_test.go"},
		{"variable named only in a comment",
			map[string]string{".github/workflows/reusable-test-go.yaml": reusableWorkflow("go test -count=1 ./...", "        # LIVE_CA: \"1\"\n")}, "svc-go/app/live_test.go"},
		{"python test whose job does not use the wrapper that sets the variable",
			map[string]string{".github/workflows/py.yaml": pyWorkflow("all", "pytest -v")}, "svc-py/tests/unit/test_db.py"},
		{"go test that skips when a variable is set, next to one that needs it",
			map[string]string{
				"svc-go/app/default_test.go":              "package main\n\nfunc TestDefault(t *testing.T) {\n\tt.Skip(\"SVC_URL is set, so the default does not apply\")\n}\n",
				".github/workflows/reusable-test-go.yaml": reusableWorkflow("go test -count=1 ./...", ""),
			}, "svc-go/app/live_test.go"},
		{"rust unit test whose variable no job sets",
			map[string]string{".github/workflows/reusable-test-rust.yaml": reusableWorkflow("cargo test --all", "")}, "svc-rs/app/src/live.rs"},
		{"rust unit test whose job does not use the wrapper that sets the variable",
			map[string]string{".github/workflows/db.yaml": rustDBWorkflow("cargo test --all")}, "svc-db/app/src/store.rs"},
		{"feature that only the image is built with",
			map[string]string{".github/workflows/rust.yaml": rustWorkflow("")}, "svc-rs/Dockerfile"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := gatedFixture()
			maps.Copy(files, tc.change)
			out, code := runTestJobsStep(t, files)
			if code == 0 {
				t.Fatalf("CI skips %s, yet the check passed:\n%s", tc.want, out)
			}
			if got := strings.Count(out, "::error"); got != 1 || !strings.Contains(out, "file="+tc.want+"::") {
				t.Fatalf("want exactly one error, for %s, got:\n%s", tc.want, out)
			}
		})
	}
}

func TestEveryTestHasAJobAllowsOnlyExplainedAndLiveVariables(t *testing.T) {
	entry := func(name, reason string) string {
		return "[[variables]]\nname = \"" + name + "\"\nreason = \"" + reason + "\"\n"
	}
	cases := []struct {
		name   string
		ledger string
		ok     bool
	}{
		{"variable with a reason", entry("SVC_TEST_DSN", "needs a database that no runner has"), true},
		{"no reason", entry("SVC_TEST_DSN", ""), false},
		{"entry for a variable that a job does set",
			entry("SVC_TEST_DSN", "needs a database that no runner has") + entry("LIVE_CA", "needs a database that no runner has"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := gatedFixture()
			files[".github/workflows/py.yaml"] = pyWorkflow("all", "pytest -v")
			files["scripts/lint/tests-without-a-job.toml"] = tc.ledger
			out, code := runTestJobsStep(t, files)
			if (code == 0) != tc.ok {
				t.Fatalf("exit %d, want ok=%v:\n%s", code, tc.ok, out)
			}
		})
	}
}
