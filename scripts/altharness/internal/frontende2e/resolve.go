package frontende2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	// Matches static ES import/export-from and dynamic string-literal import("...").
	importFromRE    = regexp.MustCompile(`(?m)(?:^|[\s;])(?:import|export)\s+(?:type\s+)?(?:[^"'` + "`" + `\n]*?\s+from\s+)?["']([^"']+)["']`)
	dynamicImportRE = regexp.MustCompile(`import\(\s*["']([^"']+)["']\s*\)`)
)

// Resolution describes the deterministic impact mapping for a set of changed files.
type Resolution struct {
	ChangedFiles   []string `json:"changed_files"`
	RelevantFiles  []string `json:"relevant_files"`
	AffectedRoutes []string `json:"affected_routes"`
	Specs          []string `json:"specs"`
	Projects       []string `json:"projects"`
	UsedFallback   bool     `json:"used_fallback"`
	FallbackReason string   `json:"fallback_reason,omitempty"`
}

// ResolveImpact computes the affected Playwright E2E specs and projects for
// repo-relative changed file paths using a hybrid of:
//  1. direct rule & E2E spec matches from impact-map.toml,
//  2. static reverse-import BFS across alt-frontend-sv/src/**,
//  3. bounded fallback to smoke specs when unmapped or fan-out exceeds max_fanout_specs.
func ResolveImpact(repoRoot string, changedRepoRelFiles []string) (*Resolution, error) {
	m, err := LoadManifest(repoRoot)
	if err != nil {
		return nil, err
	}
	frontendPrefix := strings.TrimSuffix(normalizeRel(m.Meta.FrontendDir), "/") + "/"
	frontendRoot := filepath.Join(repoRoot, filepath.FromSlash(m.Meta.FrontendDir))

	managedSuiteSet := make(map[string]struct{}, len(m.Meta.ManagedSuites))
	for _, s := range m.Meta.ManagedSuites {
		managedSuiteSet[s] = struct{}{}
	}

	changedNorm := uniqueSorted(changedRepoRelFiles)
	res := &Resolution{
		ChangedFiles: changedNorm,
	}

	var srcChanged []string
	directSpecs := map[string]struct{}{}

	for _, repoRel := range changedNorm {
		if !strings.HasPrefix(repoRel, frontendPrefix) {
			continue
		}
		feRel := strings.TrimPrefix(repoRel, frontendPrefix)
		if isManagedE2ESpec(feRel, managedSuiteSet) {
			res.RelevantFiles = append(res.RelevantFiles, repoRel)
			directSpecs[feRel] = struct{}{}
			continue
		}
		if isProductionFrontendSource(feRel) {
			res.RelevantFiles = append(res.RelevantFiles, repoRel)
			srcChanged = append(srcChanged, feRel)
		}
	}

	if len(res.RelevantFiles) == 0 {
		return res, nil
	}

	// Build static reverse import graph only when src/ production files changed.
	var reverseGraph map[string][]string
	if len(srcChanged) > 0 {
		reverseGraph, err = buildReverseImportGraph(frontendRoot)
		if err != nil {
			return nil, fmt.Errorf("build reverse import graph: %w", err)
		}
	}

	directSet := map[string]struct{}{}
	transitiveSet := map[string]struct{}{}
	affectedRoutes := map[string]struct{}{}

	for spec := range directSpecs {
		directSet[spec] = struct{}{}
	}

	for _, start := range srcChanged {
		if strings.HasPrefix(start, "src/routes/") {
			affectedRoutes[routeDirOf(start)] = struct{}{}
		}
		for _, spec := range matchRulesForFile(m, start) {
			directSet[spec] = struct{}{}
		}
		// BFS upward through reverse imports.
		visited := map[string]bool{start: true}
		queue := []string{start}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, importer := range reverseGraph[cur] {
				if visited[importer] {
					continue
				}
				visited[importer] = true
				queue = append(queue, importer)
				if strings.HasPrefix(importer, "src/routes/") {
					affectedRoutes[routeDirOf(importer)] = struct{}{}
				}
				for _, spec := range matchRulesForFile(m, importer) {
					if _, isDirect := directSet[spec]; !isDirect {
						transitiveSet[spec] = struct{}{}
					}
				}
			}
		}
	}

	combined := map[string]struct{}{}
	for s := range directSet {
		combined[s] = struct{}{}
	}
	for s := range transitiveSet {
		combined[s] = struct{}{}
	}

	finalSpecs := map[string]struct{}{}
	switch {
	case len(combined) == 0:
		res.UsedFallback = true
		res.FallbackReason = "changed frontend source did not match any manifest rule; running fallback smoke suite"
		for _, s := range m.Fallback.Specs {
			finalSpecs[normalizeRel(s)] = struct{}{}
		}
	case len(combined) > m.Meta.MaxFanoutSpecs:
		res.UsedFallback = true
		res.FallbackReason = fmt.Sprintf("resolved %d specs (> max_fanout_specs=%d); keeping direct rule specs plus fallback smoke suite", len(combined), m.Meta.MaxFanoutSpecs)
		for s := range directSet {
			finalSpecs[s] = struct{}{}
		}
		for _, s := range m.Fallback.Specs {
			finalSpecs[normalizeRel(s)] = struct{}{}
		}
	default:
		for s := range combined {
			finalSpecs[s] = struct{}{}
		}
	}

	res.AffectedRoutes = mapKeysSorted(affectedRoutes)
	res.Specs = mapKeysSorted(finalSpecs)
	projSet := map[string]struct{}{}
	for _, spec := range res.Specs {
		if p := ProjectForSpec(spec); p != "" {
			projSet[p] = struct{}{}
		}
	}
	res.Projects = mapKeysSorted(projSet)
	return res, nil
}

func isManagedE2ESpec(feRel string, managedSuites map[string]struct{}) bool {
	if !strings.HasPrefix(feRel, "tests/e2e/") || !strings.HasSuffix(feRel, ".spec.ts") {
		return false
	}
	rest := strings.TrimPrefix(feRel, "tests/e2e/")
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		return false
	}
	suite := rest[:slash]
	_, ok := managedSuites[suite]
	return ok
}

// isProductionFrontendSource returns true for production files under src/
// (excluding unit/component tests, test utilities, and screenshot artifacts).
func isProductionFrontendSource(feRel string) bool {
	if !strings.HasPrefix(feRel, "src/") {
		return false
	}
	if strings.HasPrefix(feRel, "src/test/") ||
		strings.Contains(feRel, "/__screenshots__/") ||
		strings.Contains(feRel, "/test-utils/") {
		return false
	}
	base := filepath.Base(feRel)
	if strings.HasSuffix(base, ".test.ts") ||
		strings.HasSuffix(base, ".test.js") ||
		strings.HasSuffix(base, ".spec.ts") ||
		strings.HasSuffix(base, ".spec.js") ||
		strings.HasSuffix(base, ".svelte.test.ts") ||
		strings.HasSuffix(base, ".svelte.spec.ts") ||
		strings.HasSuffix(base, ".d.ts") ||
		strings.HasSuffix(base, ".md") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".svelte", ".ts", ".js", ".css", ".html", ".json":
		return true
	default:
		return false
	}
}

func matchRulesForFile(m *Manifest, feRel string) []string {
	var out []string
	for _, r := range m.Rules {
		matched := false
		for _, prefix := range r.Routes {
			if pathMatchesPrefix(feRel, normalizeRel(prefix)) {
				matched = true
				break
			}
		}
		if !matched {
			for _, prefix := range r.Paths {
				if pathMatchesPrefix(feRel, normalizeRel(prefix)) {
					matched = true
					break
				}
			}
		}
		if matched {
			for _, s := range r.Specs {
				out = append(out, normalizeRel(s))
			}
		}
	}
	return out
}

func pathMatchesPrefix(feRel, prefix string) bool {
	if prefix == "" {
		return false
	}
	if feRel == prefix {
		return true
	}
	p := strings.TrimSuffix(prefix, "/")
	return strings.HasPrefix(feRel, p+"/")
}

func routeDirOf(feRel string) string {
	dir := filepath.ToSlash(filepath.Dir(feRel))
	if dir == "." {
		return feRel
	}
	return dir
}

func buildReverseImportGraph(frontendRoot string) (map[string][]string, error) {
	srcRoot := filepath.Join(frontendRoot, "src")
	if st, err := os.Stat(srcRoot); err != nil || !st.IsDir() {
		return map[string][]string{}, nil
	}

	known := map[string]struct{}{}
	var sourceFiles []string
	err := filepath.WalkDir(srcRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if name == "__screenshots__" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(frontendRoot, path)
		if relErr != nil {
			return relErr
		}
		feRel := filepath.ToSlash(rel)
		if !isProductionFrontendSource(feRel) {
			return nil
		}
		known[feRel] = struct{}{}
		ext := strings.ToLower(filepath.Ext(feRel))
		if ext == ".svelte" || ext == ".ts" || ext == ".js" {
			sourceFiles = append(sourceFiles, feRel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	revSet := map[string]map[string]struct{}{}
	for _, feRel := range sourceFiles {
		raw, readErr := os.ReadFile(filepath.Join(frontendRoot, filepath.FromSlash(feRel)))
		if readErr != nil {
			continue
		}
		text := string(raw)
		for _, spec := range extractImportSpecifiers(text) {
			resolved := resolveImportTarget(feRel, spec, known)
			if resolved == "" || resolved == feRel {
				continue
			}
			if revSet[resolved] == nil {
				revSet[resolved] = map[string]struct{}{}
			}
			revSet[resolved][feRel] = struct{}{}
		}
	}

	rev := make(map[string][]string, len(revSet))
	for target, importers := range revSet {
		rev[target] = mapKeysSorted(importers)
	}
	return rev, nil
}

func extractImportSpecifiers(source string) []string {
	var specs []string
	for _, m := range importFromRE.FindAllStringSubmatch(source, -1) {
		if len(m) >= 2 {
			specs = append(specs, strings.TrimSpace(m[1]))
		}
	}
	for _, m := range dynamicImportRE.FindAllStringSubmatch(source, -1) {
		if len(m) >= 2 {
			specs = append(specs, strings.TrimSpace(m[1]))
		}
	}
	return specs
}

func resolveImportTarget(importerFeRel, spec string, known map[string]struct{}) string {
	var base string
	switch {
	case strings.HasPrefix(spec, "#lib/"):
		base = "src/lib/" + strings.TrimPrefix(spec, "#lib/")
	case strings.HasPrefix(spec, "$lib/"):
		base = "src/lib/" + strings.TrimPrefix(spec, "$lib/")
	case strings.HasPrefix(spec, "./"), strings.HasPrefix(spec, "../"):
		dir := filepath.ToSlash(filepath.Dir(importerFeRel))
		base = normalizeRel(filepath.Join(dir, spec))
	default:
		return ""
	}
	if base == "" {
		return ""
	}
	if _, ok := known[base]; ok {
		return base
	}
	// TypeScript ESM imports commonly use `.js` pointing to `.ts` (or `.svelte.js` -> `.svelte.ts`).
	if strings.HasSuffix(base, ".js") {
		tsCand := strings.TrimSuffix(base, ".js") + ".ts"
		if _, ok := known[tsCand]; ok {
			return tsCand
		}
	}
	for _, suffix := range []string{".ts", ".js", ".svelte", ".svelte.ts", "/index.ts", "/index.js"} {
		cand := base + suffix
		if _, ok := known[cand]; ok {
			return cand
		}
	}
	return ""
}

func uniqueSorted(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	var out []string
	for _, raw := range items {
		norm := normalizeRel(raw)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	sort.Strings(out)
	return out
}

func mapKeysSorted(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
