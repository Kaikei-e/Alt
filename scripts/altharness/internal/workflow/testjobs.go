package workflow

import (
	"context"
	"fmt"
	"go/build/constraint"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"alt/scripts/altharness/internal/tomlx"
)

const testJobsLedger = "scripts/lint/tests-without-a-job.toml"

// Rule 3 of this package and audit-suite-wiring.py check that these are collected.
var notCheckedHere = []string{"alt-frontend-sv/", "e2e/playwright/"}

var (
	denoTestRE    = regexp.MustCompile(`(?:_|\.)test\.ts$`)
	rustTestRE    = regexp.MustCompile(`(?:^|/)tests/[^/]+\.rs$`)
	matrixExprRE  = regexp.MustCompile(`\$\{\{\s*matrix\.([\w-]+)\s*\}\}`)
	shellVarRE    = regexp.MustCompile(`\$\{?(\w+)\}?`)
	quotedRE      = regexp.MustCompile("\"([^\"\n]*)\"|`([^`\n]*)`")
	lintScriptRE  = regexp.MustCompile(`^[\w.-]+/[\w./-]+\.sh$`)
	shellRootRE   = regexp.MustCompile(`\$\{?\w+\}?/`)
	scriptWordRE  = regexp.MustCompile(`[\w.*-][\w./*-]*`)
	pytestValueRE = regexp.MustCompile(`^(?:-[kmpcon]|--ignore|--deselect|--rootdir|--timeout)$`)
	reusableRE    = regexp.MustCompile(`/reusable-test-(go|python|rust|deno)\.yaml$`)
)

// testCommand is one command that a workflow job or a lint target runs.
type testCommand struct {
	dir   string
	words []string
}

// RunTestJobs fails when no workflow and no lint target runs a tracked test file.
func RunTestJobs(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	root := "."
	if len(args) == 2 && args[0] == "--repo-root" {
		root = args[1]
	}
	report, err := checkTestJobs(ctx, root)
	if err != nil {
		fmt.Fprintf(stderr, "::error::every-test-has-a-job: %s\n", err)
		return 1
	}
	for _, line := range report.errors {
		fmt.Fprintln(stderr, line)
	}
	if len(report.errors) > 0 {
		return 1
	}
	fmt.Fprintf(stdout, "OK: %d test files, each run by a job or explained in %s (%d).\n", report.files, testJobsLedger, report.explained)
	return 0
}

type testJobsReport struct {
	files     int
	explained int
	errors    []string
}

func checkTestJobs(ctx context.Context, root string) (testJobsReport, error) {
	var report testJobsReport
	out, err := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		return report, fmt.Errorf("git ls-files: %w", err)
	}
	tree := testTree{root: root, tracked: map[string]bool{}}
	for f := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		tree.tracked[f] = true
	}
	if err := tree.readWorkflows(); err != nil {
		return report, err
	}
	if err := tree.readLintTargets(); err != nil {
		return report, err
	}
	explained, err := tree.readLedger()
	if err != nil {
		return report, err
	}

	used := map[string]bool{}
	for _, f := range slices.Sorted(maps.Keys(tree.tracked)) {
		kind := testKind(f)
		if kind == "" {
			continue
		}
		report.files++
		entry := ""
		for prefix := range explained {
			if f == prefix || strings.HasSuffix(prefix, "/") && strings.HasPrefix(f, prefix) {
				entry = prefix
			}
		}
		runs, err := tree.runs(kind, f)
		if err != nil {
			return report, err
		}
		switch {
		case !runs && entry == "":
			report.errors = append(report.errors, fmt.Sprintf("::error file=%s::no workflow and no ./scripts/lint/run.sh target runs this test, so CI is green when it fails; add it to a job, or say why it has none in %s", f, testJobsLedger))
		case !runs:
			used[entry] = true
			report.explained++
		}
	}
	for _, prefix := range slices.Sorted(maps.Keys(explained)) {
		if !used[prefix] {
			report.errors = append(report.errors, fmt.Sprintf("::error file=%s::the entry for %s matches no test file that lacks a job; remove it", testJobsLedger, prefix))
		}
	}
	return report, nil
}

func testKind(f string) string {
	for _, prefix := range notCheckedHere {
		if strings.HasPrefix(f, prefix) && strings.HasSuffix(f, ".ts") {
			return ""
		}
	}
	switch base := path.Base(f); {
	case strings.HasSuffix(base, "_test.go"):
		return "go"
	case rustTestRE.MatchString(f):
		return "rust"
	case denoTestRE.MatchString(base):
		return "deno"
	case strings.HasSuffix(base, "_test.py") || strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py"):
		return "python"
	case selfTestRE.MatchString(base):
		return "self"
	}
	return ""
}

type testTree struct {
	root     string
	tracked  map[string]bool
	commands []testCommand
	// lintLines holds the string literals of each source line of the lint targets.
	lintLines [][]string
}

func (t *testTree) read(rel string) (string, error) {
	raw, err := os.ReadFile(joinRepo(t.root, rel))
	return string(raw), err
}

func (t *testTree) readWorkflows() error {
	files, err := workflowFilesIn(t.root)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no workflow files found; refusing to pass vacuously")
	}
	for _, rel := range files {
		text, err := t.read(rel)
		if err != nil {
			return err
		}
		doc, err := parseYAML(text)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		m, _ := doc.(ymap)
		jobs, _ := asMap(mustGet(m, "jobs"))
		for _, raw := range jobs.v {
			if job, ok := raw.(ymap); ok && !isDisabled(job) {
				t.readJob(job)
			}
		}
	}
	return nil
}

func (t *testTree) readJob(job ymap) {
	if uses := reusableRE.FindStringSubmatch(pyStr(mustGet(job, "uses"))); uses != nil {
		with := envMap(mustGet(job, "with"))
		if with["job-type"] == "lint" {
			return
		}
		command := with["test-command"]
		if command == "" {
			command = map[string]string{"go": "go test ./...", "python": "pytest", "rust": "cargo test", "deno": "deno test"}[uses[1]]
		}
		t.add(with["working-directory"], command)
		return
	}
	defaults, _ := asMap(mustGet(job, "defaults"))
	defaultRun, _ := asMap(mustGet(defaults, "run"))
	steps, _ := asSeq(mustGet(job, "steps"))
	for _, raw := range steps {
		step, ok := raw.(ymap)
		if !ok || isDisabled(step) {
			continue
		}
		dir := mustGet(step, "working-directory")
		if dir == nil {
			dir = mustGet(defaultRun, "working-directory")
		}
		run, _ := mustGet(step, "run").(string)
		for _, leg := range matrixLegs(job) {
			where := ""
			if dir != nil {
				where = expandMatrix(pyStr(dir), leg)
			}
			t.add(where, expandMatrix(run, leg))
		}
	}
}

func matrixLegs(job ymap) []map[string]string {
	strategy, _ := asMap(mustGet(job, "strategy"))
	matrix, _ := asMap(mustGet(strategy, "matrix"))
	include, _ := asSeq(mustGet(matrix, "include"))
	legs := []map[string]string{}
	for _, leg := range include {
		legs = append(legs, envMap(leg))
	}
	if len(legs) == 0 {
		return []map[string]string{nil}
	}
	return legs
}

func expandMatrix(s string, leg map[string]string) string {
	return matrixExprRE.ReplaceAllStringFunc(s, func(expr string) string {
		return leg[matrixExprRE.FindStringSubmatch(expr)[1]]
	})
}

// add records the commands of a script, each with the directory that `cd` left it in.
func (t *testTree) add(dir, script string) {
	dirs := []string{path.Clean(dir)}
	loops := map[string][]string{}
	for _, seg := range extractShellSegments(script) {
		words := stripShellPrefixes(seg)
		if len(words) > 0 && words[0] == "do" {
			words = words[1:]
		}
		switch {
		case len(words) > 3 && words[0] == "for" && words[2] == "in":
			loops[words[1]] = words[3:]
		case len(words) == 2 && words[0] == "cd":
			targets := []string{words[1]}
			if name := shellVarRE.FindStringSubmatch(words[1]); name != nil {
				targets = loops[name[1]]
			}
			dirs = nil
			for _, target := range targets {
				dirs = append(dirs, path.Join(dir, target))
			}
		case len(words) > 0:
			for _, d := range dirs {
				t.commands = append(t.commands, testCommand{dir: d, words: words})
			}
		}
	}
}

// readLintTargets reads the string literals of the lint targets and the scripts they name.
func (t *testTree) readLintTargets() error {
	for _, dir := range []string{"lang", "meta"} {
		sources, err := filepath.Glob(joinRepo(t.root, "scripts/altharness/internal/"+dir+"/*.go"))
		if err != nil {
			return err
		}
		for _, source := range sources {
			if strings.HasSuffix(source, "_test.go") {
				continue
			}
			raw, err := os.ReadFile(source)
			if err != nil {
				return err
			}
			for line := range strings.Lines(string(raw)) {
				if strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue
				}
				var words []string
				for _, m := range quotedRE.FindAllStringSubmatch(line, -1) {
					words = append(words, m[1]+m[2])
				}
				t.lintLines = append(t.lintLines, words)
				if i := slices.Index(words, "go"); i >= 0 {
					t.commands = append(t.commands, testCommand{dir: ".", words: words[i:]})
				}
				for _, w := range words {
					if !lintScriptRE.MatchString(w) || !t.tracked[w] || isSelfTestFile(w) {
						continue
					}
					script, err := t.read(w)
					if err != nil {
						return err
					}
					for line := range strings.Lines(script) {
						if !strings.HasPrefix(strings.TrimSpace(line), "#") {
							t.lintLines = append(t.lintLines, scriptWordRE.FindAllString(shellRootRE.ReplaceAllString(line, ""), -1))
						}
					}
				}
			}
		}
	}
	return nil
}

func (t *testTree) readLedger() (map[string]string, error) {
	text, err := t.read(testJobsLedger)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Tests []struct {
			Path   string `toml:"path"`
			Reason string `toml:"reason"`
		} `toml:"tests"`
	}
	if err := tomlx.Unmarshal([]byte(text), &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", testJobsLedger, err)
	}
	entries := map[string]string{}
	for _, e := range doc.Tests {
		if len(strings.TrimSpace(e.Reason)) < 20 {
			return nil, fmt.Errorf("%s: %q needs a reason of at least 20 characters", testJobsLedger, e.Path)
		}
		entries[e.Path] = e.Reason
	}
	return entries, nil
}

func (t *testTree) runs(kind, f string) (bool, error) {
	if (kind == "python" || kind == "self") && t.namedByLint(f) {
		return true, nil
	}
	for _, c := range t.commands {
		var ok bool
		var err error
		switch kind {
		case "go":
			ok, err = t.goTestRuns(c, f)
		case "python":
			ok, err = t.pytestRuns(c, f)
		case "deno":
			args, isDeno := after(c.words, "deno", "test")
			ok = isDeno && inPaths(c.dir, args, f, nil)
		case "rust":
			args, isCargo := after(c.words, "cargo", "test")
			crate := path.Dir(path.Dir(f))
			ok = isCargo && c.dir == crate && t.tracked[path.Join(crate, "Cargo.toml")] && !slices.Contains(args, "--lib")
			if i := slices.Index(args, "--test"); i >= 0 && i+1 < len(args) {
				ok = ok && args[i+1] == strings.TrimSuffix(path.Base(f), ".rs")
			}
		}
		if ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// namedByLint reports whether a lint target names f by path, glob or unittest discovery.
func (t *testTree) namedByLint(f string) bool {
	for _, words := range t.lintLines {
		if slices.Contains(words, "discover") && !slices.Contains(words, "-p") && slices.Contains(words, path.Dir(f)) {
			return true
		}
		for _, w := range words {
			if w == "" || w == "." {
				continue
			}
			if path.Base(w) == w {
				if w == path.Base(f) && slices.Contains(words, path.Dir(f)) {
					return true
				}
				continue
			}
			// The scripts target runs with scripts/ as its directory.
			for _, candidate := range []string{f, strings.TrimPrefix(f, "scripts/")} {
				if ok, err := path.Match(w, candidate); err == nil && ok {
					return true
				}
			}
		}
	}
	return false
}

// after returns the arguments that follow tool and its subcommand.
func after(words []string, tool, sub string) ([]string, bool) {
	if len(words) > 1 && path.Base(words[0]) == tool && words[1] == sub {
		return words[2:], true
	}
	return nil, false
}

func (t *testTree) goTestRuns(c testCommand, f string) (bool, error) {
	words, dir := c.words, c.dir
	// A wrapper such as with-rag-db.sh may come before the command.
	if i := slices.Index(words, "go"); i > 0 {
		words = words[i:]
	}
	if len(words) > 3 && words[1] == "-C" {
		dir = path.Join(dir, words[2])
		words = append([]string{words[0]}, words[3:]...)
	}
	args, ok := after(words, "go", "test")
	if !ok || t.nearest(path.Dir(f), "go.mod") != t.nearest(dir, "go.mod") {
		return false, nil
	}
	covered := false
	var tags string
	for i, arg := range args {
		switch {
		case strings.HasPrefix(arg, "-tags="):
			tags = strings.TrimPrefix(arg, "-tags=")
		case arg == "-tags" && i+1 < len(args):
			tags = args[i+1]
		case strings.HasSuffix(arg, "/..."):
			covered = covered || within(path.Join(dir, strings.TrimSuffix(arg, "/...")), f)
		case strings.HasPrefix(arg, "./"):
			covered = covered || path.Join(dir, arg) == path.Dir(f)
		}
	}
	if !covered {
		return false, nil
	}
	return t.buildTagsSet(f, strings.Split(tags, ","))
}

// buildTagsSet reports whether f is compiled on a Linux runner with tags.
func (t *testTree) buildTagsSet(f string, tags []string) (bool, error) {
	text, err := t.read(f)
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return false, fmt.Errorf("%s: %w", f, err)
		}
		tags = append(tags, "linux", "unix", "amd64", "cgo", "race")
		return expr.Eval(func(tag string) bool { return slices.Contains(tags, tag) }), nil
	}
	return true, nil
}

func (t *testTree) pytestRuns(c testCommand, f string) (bool, error) {
	i := slices.IndexFunc(c.words, func(w string) bool { return path.Base(w) == "pytest" })
	if i < 0 {
		return false, nil
	}
	var defaults []string
	if t.tracked[path.Join(c.dir, "pyproject.toml")] {
		text, err := t.read(path.Join(c.dir, "pyproject.toml"))
		if err != nil {
			return false, err
		}
		var project struct {
			Tool struct {
				Pytest struct {
					Ini struct {
						Testpaths []string `toml:"testpaths"`
					} `toml:"ini_options"`
				} `toml:"pytest"`
			} `toml:"tool"`
		}
		if err := tomlx.Unmarshal([]byte(text), &project); err != nil {
			return false, fmt.Errorf("%s/pyproject.toml: %w", c.dir, err)
		}
		defaults = project.Tool.Pytest.Ini.Testpaths
	}
	return inPaths(c.dir, c.words[i+1:], f, defaults), nil
}

// inPaths reports whether f is under a positional argument, or a default when there is none.
func inPaths(dir string, args []string, f string, defaults []string) bool {
	var paths []string
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") && (i == 0 || !pytestValueRE.MatchString(args[i-1])) {
			paths = append(paths, arg)
		}
	}
	if len(paths) == 0 {
		paths = defaults
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	return slices.ContainsFunc(paths, func(p string) bool { return within(path.Join(dir, p), f) })
}

func within(dir, f string) bool {
	return dir == "." || f == dir || strings.HasPrefix(f, dir+"/")
}

// nearest returns the closest directory at or above dir that tracks name.
func (t *testTree) nearest(dir, name string) string {
	for {
		if t.tracked[path.Join(dir, name)] {
			return dir
		}
		if dir == "." || dir == "/" {
			return ""
		}
		dir = path.Dir(dir)
	}
}
