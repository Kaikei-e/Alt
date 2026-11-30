package lang

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/frontende2e"
	"alt/scripts/altharness/internal/fsperm"
)

func TestRunHostFinalFrontendE2EGate(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string, mode os.FileMode) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(body), mode); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	write("scripts/lint/run.sh", "#!/usr/bin/env bash\nexit 0\n", fsperm.Dir)
	pageRel := "alt-frontend-sv/src/routes/(app)/articles/[id]/+page.svelte"
	write(pageRel, "<style>.article-layout { grid-template-columns: minmax(0, 1fr) 22rem; }</style>\n", fsperm.File)
	write("alt-frontend-sv/tests/e2e/desktop/articles/detail.spec.ts", "test('rail', () => {});\n", fsperm.File)
	write(frontende2e.ManifestRelPath, `[meta]
frontend_dir = "alt-frontend-sv"
managed_suites = ["desktop"]
excluded_suites = ["integration", "visual"]
max_fanout_specs = 12

[fallback]
specs = ["tests/e2e/desktop/articles/detail.spec.ts"]

[[rules]]
name = "articles-detail"
routes = ["src/routes/(app)/articles/[id]"]
specs = ["tests/e2e/desktop/articles/detail.spec.ts"]
`, fsperm.File)

	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "initial")

	// Dirty frontend edit without receipt -> host-final with --target alt-frontend-sv MUST FAIL.
	write(pageRel, "<style>.article-layout { grid-template-columns: minmax(0, 1fr) 24rem; }</style>\n", fsperm.File)
	var out, errBuf bytes.Buffer
	rc := RunHostFinal(context.Background(), []string{
		"--repo-root", root,
		"--target", "alt-frontend-sv",
		"--skip-repo-lint",
		"--allow-dirty",
	}, &out, &errBuf)
	if rc == 0 {
		t.Fatalf("expected host-final to block unverified alt-frontend-sv edit; stdout=%s stderr=%s", out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), frontende2e.SignalUnverified) {
		t.Fatalf("expected %s in stderr, got: %s", frontende2e.SignalUnverified, errBuf.String())
	}

	// Write passing receipt via stubbed Execute -> host-final MUST PASS.
	res := frontende2e.Execute(context.Background(), frontende2e.RunOptions{
		RepoRoot: root,
		PlaywrightRunner: func(_ context.Context, _ string, _ []string, _ []string) (int, string, error) {
			return 0, "1 passed\n", nil
		},
	})
	if !res.OK {
		t.Fatalf("stubbed Execute failed: %+v", res)
	}

	out.Reset()
	errBuf.Reset()
	rc = RunHostFinal(context.Background(), []string{
		"--repo-root", root,
		"--target", "alt-frontend-sv",
		"--skip-repo-lint",
		"--allow-dirty",
	}, &out, &errBuf)
	if rc != 0 {
		t.Fatalf("expected host-final to pass after receipt, rc=%d stdout=%s stderr=%s", rc, out.String(), errBuf.String())
	}
}
