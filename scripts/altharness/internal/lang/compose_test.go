package lang

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestComposeStepsIncludesQuickstartAndClickHouseTests(t *testing.T) {
	t.Parallel()
	repo := findRepo(t)
	steps := composeSteps(repo, filepath.Join(repo, "stage"), filepath.Join(repo, ".env"))

	byName := make(map[string]composeStep, len(steps))
	for _, s := range steps {
		byName[s.name] = s
	}

	want := []struct {
		name   string
		script string
	}{
		{"test-quickstart-entry", "scripts/tests/test-quickstart-entry.py"},
		{"test-seed-reranker-model", "scripts/tests/test-seed-reranker-model.py"},
		{"test-seed-llamacpp-models", "scripts/tests/test-seed-llamacpp-models.py"},
		{"test-clickhouse-entrypoint-wrapper", "scripts/tests/test-clickhouse-entrypoint-wrapper.py"},
		{"test-compose-env-file-audit", "scripts/tests/test-compose-env-file-audit.py"},
		{"compose-env-file-audit", "scripts/compose-env-file-audit.py"},
	}
	for _, tc := range want {
		step, ok := byName[tc.name]
		if !ok {
			t.Errorf("composeSteps missing %q", tc.name)
			continue
		}
		wantArgs := []string{"python3", tc.script}
		if !slices.Equal(step.args, wantArgs) {
			t.Errorf("composeSteps[%q].args = %v, want %v", tc.name, step.args, wantArgs)
		}
	}

	workflow := string(readTestFile(t, filepath.Join(repo, ".github", "workflows", "compose-audit.yaml")))
	pushBlock, rest, ok := strings.Cut(workflow, "\n  pull_request:\n")
	if !ok {
		t.Fatal("compose-audit.yaml missing pull_request trigger block")
	}
	prBlock, _, ok := strings.Cut(rest, "\n  workflow_dispatch:")
	if !ok {
		t.Fatal("compose-audit.yaml missing workflow_dispatch trigger block")
	}

	wantPaths := []string{
		"quickstart.sh",
		"scripts/seed-llamacpp-models.sh",
		"scripts/seed-llamacpp-models-inner.sh",
		"scripts/seed-reranker-model.sh",
		"clickhouse/entrypoint-wrapper.sh",
		"scripts/tests/test-quickstart-entry.py",
		"scripts/tests/test-seed-reranker-model.py",
		"scripts/tests/test-seed-llamacpp-models.py",
		"scripts/tests/test-clickhouse-entrypoint-wrapper.py",
		"scripts/tests/test-compose-env-file-audit.py",
		"scripts/compose-env-file-audit.py",
	}
	for _, p := range wantPaths {
		needle := "      - '" + p + "'"
		if !strings.Contains(pushBlock, needle) {
			t.Errorf("compose-audit.yaml push.paths missing %q", p)
		}
		if !strings.Contains(prBlock, needle) {
			t.Errorf("compose-audit.yaml pull_request.paths missing %q", p)
		}
	}
}
