package frontende2e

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
)

func writeFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), fsperm.Dir); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), fsperm.File); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func makeSyntheticFrontendRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	writeFixtureFile(t, root, "alt-frontend-sv/src/app.css", ":root { --rail: 24rem; }\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/lib/reader/ArticleEditorialRail.svelte", "<aside data-testid=\"article-rail\"></aside>\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/lib/reader/ArticleReaderOverlaySession.svelte",
		"<script lang=\"ts\">\nimport ArticleEditorialRail from \"./ArticleEditorialRail.svelte\";\n</script>\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/lib/hooks/useTranslate.svelte.ts", "export function useTranslate() { return {}; }\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/lib/hooks/useTranslate.test.ts", "import { useTranslate } from \"./useTranslate.svelte\";\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/lib/reader/createArticleReader.svelte.ts",
		"import { useTranslate } from \"#lib/hooks/useTranslate.svelte.js\";\nexport function createArticleReader() { return useTranslate(); }\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/routes/(app)/articles/[id]/+page.svelte",
		"<script lang=\"ts\">\nimport ArticleEditorialRail from \"#lib/reader/ArticleEditorialRail.svelte\";\nimport { createArticleReader } from \"#lib/reader/createArticleReader.svelte.js\";\n</script>\n<style>.article-layout { grid-template-columns: minmax(0, 1fr) 22rem; }</style>\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/routes/(app)/feeds/+page.svelte",
		"<script lang=\"ts\">\nimport ArticleReaderOverlaySession from \"#lib/reader/ArticleReaderOverlaySession.svelte\";\n</script>\n")
	writeFixtureFile(t, root, "alt-frontend-sv/src/lib/unmapped/helper.ts", "export const x = 1;\n")

	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/desktop/articles/detail.spec.ts", "test('rail', () => {});\n")
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/desktop/articles/detail-toolbar.spec.ts", "test('toolbar', () => {});\n")
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/desktop/feeds/index.spec.ts", "test('feeds', () => {});\n")
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/mobile/articles/masthead-title.spec.ts", "test('masthead', () => {});\n")
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/auth/route-guard.spec.ts", "test('guard', () => {});\n")
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/a11y/desktop.a11y.spec.ts", "test('a11y', () => {});\n")
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/integration/feeds.spec.ts", "test('live', () => {});\n")

	manifest := `
[meta]
frontend_dir = "alt-frontend-sv"
managed_suites = ["auth", "desktop", "mobile", "a11y"]
excluded_suites = ["integration", "visual"]
max_fanout_specs = 12

[fallback]
specs = [
  "tests/e2e/auth/route-guard.spec.ts",
  "tests/e2e/desktop/articles/detail.spec.ts",
]

[[rules]]
name = "articles-detail"
routes = ["src/routes/(app)/articles/[id]"]
specs = [
  "tests/e2e/desktop/articles/detail.spec.ts",
  "tests/e2e/desktop/articles/detail-toolbar.spec.ts",
  "tests/e2e/mobile/articles/masthead-title.spec.ts",
]

[[rules]]
name = "feeds-index"
routes = ["src/routes/(app)/feeds"]
specs = [
  "tests/e2e/desktop/feeds/index.spec.ts",
]

[[rules]]
name = "auth-and-a11y"
paths = ["src/app.css"]
specs = [
  "tests/e2e/auth/route-guard.spec.ts",
  "tests/e2e/a11y/desktop.a11y.spec.ts",
]
`
	writeFixtureFile(t, root, ManifestRelPath, manifest)
	return root
}

func initGitRepo(t *testing.T, root string) {
	t.Helper()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	runGit("config", "user.name", "Test User")
	runGit("config", "user.email", "test@example.com")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "initial")
}

func TestRunDoctorValidAndCatchesOrphanAndBrokenRefs(t *testing.T) {
	root := makeSyntheticFrontendRepo(t)
	rep := RunDoctor(root)
	if !rep.OK {
		t.Fatalf("expected clean doctor report, got %+v", rep)
	}
	if rep.SpecCount != 6 {
		t.Fatalf("expected 6 managed specs (integration excluded), got %d", rep.SpecCount)
	}

	// Add an unregistered orphan spec -> doctor MUST fail.
	writeFixtureFile(t, root, "alt-frontend-sv/tests/e2e/desktop/orphan.spec.ts", "test('orphan', () => {});\n")
	repOrphan := RunDoctor(root)
	if repOrphan.OK {
		t.Fatalf("expected doctor to fail on orphan spec, got OK")
	}
	joined := formatChecks(repOrphan.Checks)
	if !strings.Contains(joined, "tests/e2e/desktop/orphan.spec.ts") {
		t.Fatalf("expected orphan path in doctor checks, got: %s", joined)
	}
}

func TestResolveImpactReverseImportGraphAndFallback(t *testing.T) {
	root := makeSyntheticFrontendRepo(t)

	// 1. Leaf hook imported via #lib alias -> createArticleReader -> articles/[id]/+page.svelte
	res, err := ResolveImpact(root, []string{"alt-frontend-sv/src/lib/hooks/useTranslate.svelte.ts"})
	if err != nil {
		t.Fatalf("ResolveImpact hook: %v", err)
	}
	if !slices.Contains(res.Specs, "tests/e2e/desktop/articles/detail.spec.ts") {
		t.Fatalf("expected reverse import graph to resolve detail.spec.ts, got %v", res.Specs)
	}
	if !slices.Contains(res.Projects, "desktop-chromium") || !slices.Contains(res.Projects, "mobile-chrome") {
		t.Fatalf("expected desktop-chromium and mobile-chrome projects, got %v", res.Projects)
	}

	// 2. Shared component imported by both articles/[id] and feeds/+page.svelte
	resShared, err := ResolveImpact(root, []string{"alt-frontend-sv/src/lib/reader/ArticleEditorialRail.svelte"})
	if err != nil {
		t.Fatalf("ResolveImpact shared: %v", err)
	}
	if !slices.Contains(resShared.Specs, "tests/e2e/desktop/articles/detail.spec.ts") ||
		!slices.Contains(resShared.Specs, "tests/e2e/desktop/feeds/index.spec.ts") {
		t.Fatalf("expected both article detail and feeds specs, got %v", resShared.Specs)
	}

	// 3. Vitest unit test only -> zero E2E specs required
	resTestOnly, err := ResolveImpact(root, []string{"alt-frontend-sv/src/lib/hooks/useTranslate.test.ts"})
	if err != nil {
		t.Fatalf("ResolveImpact unit test: %v", err)
	}
	if len(resTestOnly.Specs) != 0 || len(resTestOnly.RelevantFiles) != 0 {
		t.Fatalf("unit test only edit should not require Playwright E2E, got %+v", resTestOnly)
	}

	// 4. Directly edited Playwright spec -> runs itself
	resSpec, err := ResolveImpact(root, []string{"alt-frontend-sv/tests/e2e/desktop/articles/detail.spec.ts"})
	if err != nil {
		t.Fatalf("ResolveImpact spec: %v", err)
	}
	if !slices.Equal(resSpec.Specs, []string{"tests/e2e/desktop/articles/detail.spec.ts"}) {
		t.Fatalf("expected direct spec only, got %v", resSpec.Specs)
	}

	// 5. Unmapped production file -> fallback smoke specs (never silent 0)
	resUnmapped, err := ResolveImpact(root, []string{"alt-frontend-sv/src/lib/unmapped/helper.ts"})
	if err != nil {
		t.Fatalf("ResolveImpact unmapped: %v", err)
	}
	if !resUnmapped.UsedFallback || len(resUnmapped.Specs) == 0 {
		t.Fatalf("expected fallback specs for unmapped src file, got %+v", resUnmapped)
	}
}

func TestReceiptVerificationAndGitCommitGate(t *testing.T) {
	root := makeSyntheticFrontendRepo(t)
	initGitRepo(t, root)

	// Clean tree -> commit gate allows.
	if vr := VerifyGitCommitGate(context.Background(), root, false); !vr.OK {
		t.Fatalf("expected clean repo to pass commit gate, got %+v", vr)
	}

	// Modify articles/[id]/+page.svelte (22rem -> 24rem) and stage it WITHOUT running E2E.
	pageRel := "alt-frontend-sv/src/routes/(app)/articles/[id]/+page.svelte"
	writeFixtureFile(t, root, pageRel,
		"<script lang=\"ts\">\nimport ArticleEditorialRail from \"#lib/reader/ArticleEditorialRail.svelte\";\n</script>\n<style>.article-layout { grid-template-columns: minmax(0, 1fr) 24rem; }</style>\n")
	if out, err := exec.Command("git", "-C", root, "add", pageRel).CombinedOutput(); err != nil {
		t.Fatalf("git add: %v %s", err, out)
	}

	vrMissing := VerifyGitCommitGate(context.Background(), root, false)
	if vrMissing.OK {
		t.Fatalf("expected commit gate to BLOCK unverified frontend change")
	}
	if vrMissing.Signal != SignalUnverified {
		t.Fatalf("expected signal %q, got %q", SignalUnverified, vrMissing.Signal)
	}
	if !slices.Contains(vrMissing.MissingSpecs, "tests/e2e/desktop/articles/detail.spec.ts") {
		t.Fatalf("expected detail.spec.ts in missing specs, got %v", vrMissing.MissingSpecs)
	}
	if !strings.Contains(vrMissing.SuggestedCommand, "frontend-e2e run") {
		t.Fatalf("expected actionable command in SuggestedCommand, got %q", vrMissing.SuggestedCommand)
	}

	// Execute stubbed Playwright run -> writes receipt -> commit gate MUST PASS.
	var capturedEnv []string
	var capturedArgs []string
	runRes := Execute(context.Background(), RunOptions{
		RepoRoot:   root,
		StagedOnly: true,
		PlaywrightRunner: func(_ context.Context, _ string, env []string, args []string) (int, string, error) {
			capturedEnv = env
			capturedArgs = args
			return 0, "3 passed\n", nil
		},
	})
	if !runRes.OK || runRes.ReceiptPath == "" {
		t.Fatalf("expected stubbed Execute to pass and write receipt, got %+v", runRes)
	}
	if !hasEnv(capturedEnv, "NO_PROXY=127.0.0.1,localhost") || !hasEnv(capturedEnv, "no_proxy=127.0.0.1,localhost") {
		t.Fatalf("expected NO_PROXY and no_proxy in Playwright env, got %v", capturedEnv)
	}
	if !slices.Contains(capturedArgs, "tests/e2e/desktop/articles/detail.spec.ts") {
		t.Fatalf("expected detail.spec.ts in Playwright args, got %v", capturedArgs)
	}

	vrPassed := VerifyGitCommitGate(context.Background(), root, false)
	if !vrPassed.OK {
		t.Fatalf("expected commit gate to PASS with valid receipt, got %+v", vrPassed)
	}

	// Re-edit staged file AFTER receipt -> receipt MUST become stale and BLOCK again.
	writeFixtureFile(t, root, pageRel,
		"<script lang=\"ts\">\nimport ArticleEditorialRail from \"#lib/reader/ArticleEditorialRail.svelte\";\n</script>\n<style>.article-layout { grid-template-columns: minmax(0, 1fr) 26rem; }</style>\n")
	if out, err := exec.Command("git", "-C", root, "add", pageRel).CombinedOutput(); err != nil {
		t.Fatalf("git add 2: %v %s", err, out)
	}
	vrStale := VerifyGitCommitGate(context.Background(), root, false)
	if vrStale.OK {
		t.Fatalf("expected commit gate to BLOCK after file changed post-receipt")
	}
	if !slices.Contains(vrStale.StaleFiles, pageRel) {
		t.Fatalf("expected %s in StaleFiles, got %v", pageRel, vrStale.StaleFiles)
	}

	// Brand-new untracked nested frontend route directory must NOT hide behind
	// collapsed `git status --porcelain` directory output when `includeUnstaged=true`
	// (e.g., `git add . && git commit`).
	newRouteRel := "alt-frontend-sv/src/routes/(app)/new-translate-view/+page.svelte"
	writeFixtureFile(t, root, newRouteRel, "<main>new view</main>\n")
	// Reset staged change so ONLY the untracked nested route triggers the gate.
	if out, err := exec.Command("git", "-C", root, "checkout", "HEAD", "--", pageRel).CombinedOutput(); err != nil {
		t.Fatalf("git checkout HEAD: %v %s", err, out)
	}
	vrUntracked := VerifyGitCommitGate(context.Background(), root, true)
	if vrUntracked.OK {
		t.Fatalf("expected commit gate with includeUnstaged=true to BLOCK untracked nested route %s", newRouteRel)
	}
	if !slices.Contains(vrUntracked.RelevantFiles, newRouteRel) {
		t.Fatalf("expected %s in RelevantFiles, got %v", newRouteRel, vrUntracked.RelevantFiles)
	}
}

func TestRunFailsWhenPlaywrightChangesATrackedFile(t *testing.T) {
	const pageRel = "alt-frontend-sv/src/routes/(app)/feeds/+page.svelte"
	const otherRel = "alt-frontend-sv/src/app.css"
	for _, tc := range []struct {
		name       string
		dirtyFirst bool
		mutate     bool
		wantOK     bool
	}{
		{"clean before, file changed", false, true, false},
		{"dirty before, file changed", true, true, false},
		{"clean before, nothing changed", false, false, true},
		{"dirty before, nothing changed", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := makeSyntheticFrontendRepo(t)
			initGitRepo(t, root)
			if tc.dirtyFirst {
				writeFixtureFile(t, root, otherRel, ":root { --rail: 20rem; }\n")
			}
			res := Execute(context.Background(), RunOptions{
				RepoRoot:      root,
				ExplicitSpecs: []string{"tests/e2e/desktop/feeds/index.spec.ts"},
				PlaywrightRunner: func(context.Context, string, []string, []string) (int, string, error) {
					if tc.mutate {
						writeFixtureFile(t, root, pageRel, "<p>changed by a spec</p>\n")
					}
					return 0, "1 passed\n", nil
				},
			})
			if res.OK != tc.wantOK {
				t.Fatalf("OK = %v, want %v (error %q)", res.OK, tc.wantOK, res.Error)
			}
			if !tc.wantOK && (!strings.Contains(res.Error, "modified tracked repository files") || res.ReceiptPath != "") {
				t.Fatalf("want a tracked-file error and no receipt, got error %q receipt %q", res.Error, res.ReceiptPath)
			}
		})
	}
}

func TestIsolationRejectsProductionProjectAndPort(t *testing.T) {
	if err := CheckIsolation(map[string]string{"COMPOSE_PROJECT_NAME": "alt"}); err == nil {
		t.Fatal("expected COMPOSE_PROJECT_NAME=alt to be rejected")
	}
	if err := CheckIsolation(map[string]string{"ALT_E2E_PORT": "4173"}); err == nil {
		t.Fatal("expected ALT_E2E_PORT=4173 (production port) to be rejected")
	}
	if err := CheckIsolation(map[string]string{"ALT_E2E_PORT": "80"}); err == nil {
		t.Fatal("expected ALT_E2E_PORT=80 to be rejected")
	}
	if err := CheckIsolation(map[string]string{"ALT_E2E_PORT": "19474"}); err != nil {
		t.Fatalf("expected non-production port 19474 to pass, got %v", err)
	}
}

func TestRealRepoImpactMapDoctorAndPR428Resolution(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatalf("abs repo root: %v", err)
	}
	rep := RunDoctor(repoRoot)
	if !rep.OK {
		t.Fatalf("real repo impact-map.toml doctor failed: %s", formatChecks(rep.Checks))
	}
	if rep.SpecCount < 70 {
		t.Fatalf("expected >=70 managed Playwright specs in real repo, got %d", rep.SpecCount)
	}

	// Exact PR #428 changed files must deterministically resolve detail.spec.ts.
	res, err := ResolveImpact(repoRoot, []string{
		"alt-frontend-sv/src/routes/(app)/articles/[id]/+page.svelte",
		"alt-frontend-sv/src/lib/reader/ArticleReaderOverlaySession.svelte",
	})
	if err != nil {
		t.Fatalf("ResolveImpact real repo: %v", err)
	}
	if !slices.Contains(res.Specs, "tests/e2e/desktop/articles/detail.spec.ts") {
		t.Fatalf("PR #428 files must resolve detail.spec.ts, got %v", res.Specs)
	}
}

func TestCLIDoctorAndResolveJSON(t *testing.T) {
	root := makeSyntheticFrontendRepo(t)
	var out, errOut bytes.Buffer
	rc := Run(context.Background(), []string{"doctor", "--repo-root", root, "--format", "json"}, &out, &errOut)
	if rc != ExitOK {
		t.Fatalf("cli doctor rc=%d stderr=%s", rc, errOut.String())
	}
	var rep DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil || !rep.OK {
		t.Fatalf("invalid doctor json: err=%v out=%s", err, out.String())
	}
}

func formatChecks(checks []CheckResult) string {
	var parts []string
	for _, c := range checks {
		parts = append(parts, c.Name+":"+c.Detail)
	}
	return strings.Join(parts, "; ")
}

func hasEnv(env []string, want string) bool {
	return slices.Contains(env, want)
}
