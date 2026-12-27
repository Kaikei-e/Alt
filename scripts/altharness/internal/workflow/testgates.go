package workflow

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	skipRE    = regexp.MustCompile(`(?m)(?:\.Skipf?\(|pytest\.skip\(|\breason=|"skipping: ).*$`)
	unsetRE   = regexp.MustCompile(`\bset ([A-Z][A-Z0-9_]+)\b|\b([A-Z][A-Z0-9_]+) (?:is )?(?:not set|unset)\b`)
	featureRE = regexp.MustCompile(`\bcargo build\b.*\s--features[ =](\S+)`)
)

// skipVariables returns the variables that a skip message in text asks for.
func skipVariables(text string) []string {
	found := map[string]bool{}
	for _, line := range skipRE.FindAllString(text, -1) {
		for _, m := range unsetRE.FindAllStringSubmatch(line, -1) {
			found[m[1]+m[2]] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// checkSkips reports the tests that every job skips, and marks the ledger entries it needed.
func (t *testTree) checkSkips(explained map[string]string, used map[string]bool) ([]string, error) {
	var errors []string
	for _, f := range slices.Sorted(maps.Keys(t.tracked)) {
		kind := testKind(f)
		if kind == "" && strings.HasSuffix(f, ".rs") {
			kind = "rust-unit"
		}
		if kind == "" {
			continue
		}
		text, err := t.read(f)
		if err != nil {
			return nil, err
		}
		for _, name := range skipVariables(text) {
			set, err := t.setsFor(kind, f, name)
			switch {
			case err != nil:
				return nil, err
			case set:
			case explained[name] != "":
				used[name] = true
			default:
				errors = append(errors, fmt.Sprintf("::error file=%s::the test skips without %s, and no job that runs it sets that variable; set it in the job, or say why it is not set in %s", f, name, testJobsLedger))
			}
		}
	}
	return errors, nil
}

func (t *testTree) setsFor(kind, f, name string) (bool, error) {
	for _, c := range t.commands {
		if !slices.Contains(c.env, name) {
			continue
		}
		if ok, err := t.commandRuns(c, kind, f); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// checkFeatures reports the images built with a cargo feature that no job tests.
func (t *testTree) checkFeatures() ([]string, error) {
	var errors []string
	for _, f := range slices.Sorted(maps.Keys(t.tracked)) {
		if !strings.HasPrefix(path.Base(f), "Dockerfile") {
			continue
		}
		text, err := t.read(f)
		if err != nil {
			return nil, err
		}
		for _, m := range featureRE.FindAllStringSubmatch(text, -1) {
			for feature := range strings.SplitSeq(m[1], ",") {
				if !t.testsFeature(path.Dir(f), feature) {
					errors = append(errors, fmt.Sprintf("::error file=%s::the image is built with the cargo feature %s, and no job runs cargo test with it", f, feature))
				}
			}
		}
	}
	return errors, nil
}

func (t *testTree) testsFeature(dir, feature string) bool {
	return slices.ContainsFunc(t.commands, func(c testCommand) bool {
		args, ok := after(c.words, "cargo", "test")
		if !ok || !within(dir, c.dir) {
			return false
		}
		i := slices.Index(args, "--features")
		return slices.Contains(args, "--all-features") ||
			i >= 0 && i+1 < len(args) && slices.Contains(strings.Split(args[i+1], ","), feature)
	})
}

func assigned(script string) []string {
	var names []string
	for _, m := range inlineEnvRE.FindAllStringSubmatch(script, -1) {
		names = append(names, m[1])
	}
	return names
}

// unwrap returns the command that a repository script such as with-rag-db.sh runs, and the variables the script sets.
func (t *testTree) unwrap(dir string, words []string) ([]string, []string, error) {
	rel := path.Join(dir, words[0])
	if !strings.HasSuffix(rel, ".sh") || !t.tracked[rel] {
		return words, nil, nil
	}
	script, err := t.read(rel)
	if strings.Contains(script, `"$@"`) {
		words = words[1:]
	}
	return words, assigned(script), err
}

// envNames returns the keys of the env block of a workflow, a job or a step.
func envNames(node ymap) []string {
	return slices.Collect(maps.Keys(envMap(mustGet(node, "env"))))
}

func enabledJobs(doc ymap) []ymap {
	var out []ymap
	jobs, _ := asMap(mustGet(doc, "jobs"))
	for _, raw := range jobs.v {
		if job, ok := raw.(ymap); ok && !isDisabled(job) {
			out = append(out, job)
		}
	}
	return out
}

// envOfWorkflow returns every variable that doc sets for itself, a job or a step.
func envOfWorkflow(doc ymap) []string {
	env := envNames(doc)
	for _, job := range enabledJobs(doc) {
		env = append(env, envNames(job)...)
		steps, _ := asSeq(mustGet(job, "steps"))
		for _, raw := range steps {
			if step, ok := raw.(ymap); ok {
				env = append(env, envNames(step)...)
			}
		}
	}
	return env
}
