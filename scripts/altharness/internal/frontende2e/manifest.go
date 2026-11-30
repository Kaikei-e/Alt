// Package frontende2e implements deterministic frontend Playwright E2E impact
// resolution, manifest hygiene validation, isolated mock-backed Playwright
// execution, and git-commit receipt verification (ADR-001058).
//
// Pure Go standard library only (ADR-001028).
package frontende2e

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"alt/scripts/altharness/internal/tomlx"
)

const (
	ExitOK    = 0
	ExitFail  = 1
	ExitUsage = 2

	SchemaVersion = 1

	// SignalUnverified is emitted when a frontend change lacks a matching passing
	// Playwright E2E receipt covering all resolved affected specs.
	SignalUnverified = "FRONTEND_E2E_UNVERIFIED"

	ManifestRelPath  = "alt-frontend-sv/tests/e2e/impact-map.toml"
	ReceiptDirRel    = ".harness/evidence/frontend-e2e"
	LatestReceiptRel = ".harness/evidence/frontend-e2e/latest.json"

	defaultMaxFanout = 12
)

var forbiddenProductionPorts = map[int]bool{
	80:   true,
	443:  true,
	4173: true,
	4433: true,
	5432: true,
	5434: true,
	7700: true,
	8888: true,
	9000: true,
	9200: true,
	9250: true,
}

// Manifest mirrors alt-frontend-sv/tests/e2e/impact-map.toml.
type Manifest struct {
	Meta     MetaConfig     `toml:"meta"`
	Fallback FallbackConfig `toml:"fallback"`
	Rules    []Rule         `toml:"rules"`
}

// MetaConfig holds global manifest metadata.
type MetaConfig struct {
	FrontendDir    string   `toml:"frontend_dir"`
	ManagedSuites  []string `toml:"managed_suites"`
	ExcludedSuites []string `toml:"excluded_suites"`
	MaxFanoutSpecs int      `toml:"max_fanout_specs"`
}

// FallbackConfig lists smoke specs used for unmapped or high-fanout changes.
type FallbackConfig struct {
	Specs []string `toml:"specs"`
}

// Rule maps frontend route/source prefixes to Playwright spec paths.
type Rule struct {
	Name   string   `toml:"name"`
	Routes []string `toml:"routes"`
	Paths  []string `toml:"paths"`
	Specs  []string `toml:"specs"`
}

// CheckResult is one structured doctor check result.
type CheckResult struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// DoctorReport is the structured result of `frontend-e2e doctor`.
type DoctorReport struct {
	OK           bool          `json:"ok"`
	ManifestPath string        `json:"manifest_path"`
	SpecCount    int           `json:"spec_count"`
	RuleCount    int           `json:"rule_count"`
	Checks       []CheckResult `json:"checks"`
}

// LoadManifest reads and parses alt-frontend-sv/tests/e2e/impact-map.toml.
func LoadManifest(repoRoot string) (*Manifest, error) {
	path := filepath.Join(repoRoot, filepath.FromSlash(ManifestRelPath))
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", ManifestRelPath, err)
	}
	var m Manifest
	if err := tomlx.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ManifestRelPath, err)
	}
	if strings.TrimSpace(m.Meta.FrontendDir) == "" {
		m.Meta.FrontendDir = "alt-frontend-sv"
	}
	if len(m.Meta.ManagedSuites) == 0 {
		m.Meta.ManagedSuites = []string{"auth", "desktop", "mobile", "a11y"}
	}
	if m.Meta.MaxFanoutSpecs <= 0 {
		m.Meta.MaxFanoutSpecs = defaultMaxFanout
	}
	return &m, nil
}

// ProjectForSpec derives the Playwright project name from a spec path relative
// to alt-frontend-sv/ (matching alt-frontend-sv/playwright.config.ts).
func ProjectForSpec(specRel string) string {
	norm := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(specRel)), "./")
	switch {
	case strings.HasPrefix(norm, "tests/e2e/auth/"):
		return "auth"
	case strings.HasPrefix(norm, "tests/e2e/desktop/"):
		return "desktop-chromium"
	case strings.HasPrefix(norm, "tests/e2e/mobile/"):
		return "mobile-chrome"
	case strings.HasPrefix(norm, "tests/e2e/a11y/desktop."):
		return "a11y-desktop"
	case strings.HasPrefix(norm, "tests/e2e/a11y/mobile."):
		return "a11y-mobile"
	default:
		return ""
	}
}

// CheckIsolation rejects production Compose project names and production ports.
func CheckIsolation(envOverrides map[string]string) error {
	lookup := func(key string) string {
		if envOverrides != nil {
			if v, ok := envOverrides[key]; ok {
				return strings.TrimSpace(v)
			}
		}
		return strings.TrimSpace(os.Getenv(key))
	}
	if strings.EqualFold(lookup("COMPOSE_PROJECT_NAME"), "alt") {
		return errors.New("COMPOSE_PROJECT_NAME=alt targets production stack and is forbidden")
	}
	if strings.EqualFold(lookup("ALT_VERIFY_PROJECT"), "alt") {
		return errors.New("ALT_VERIFY_PROJECT=alt targets production stack and is forbidden")
	}
	if rawPort := lookup("ALT_E2E_PORT"); rawPort != "" {
		p, err := strconv.Atoi(rawPort)
		if err != nil || p <= 0 || p > 65535 {
			return fmt.Errorf("invalid ALT_E2E_PORT %q", rawPort)
		}
		if forbiddenProductionPorts[p] {
			return fmt.Errorf("ALT_E2E_PORT=%d targets a reserved production port and is forbidden", p)
		}
	}
	return nil
}

// RunDoctor validates manifest integrity: 100% managed spec coverage (zero
// orphans), zero broken spec references, and zero stale source prefixes.
func RunDoctor(repoRoot string) DoctorReport {
	manifestPath := filepath.Join(repoRoot, filepath.FromSlash(ManifestRelPath))
	rep := DoctorReport{
		OK:           true,
		ManifestPath: manifestPath,
	}
	add := func(res CheckResult) {
		if !res.OK {
			rep.OK = false
		}
		rep.Checks = append(rep.Checks, res)
	}

	m, err := LoadManifest(repoRoot)
	if err != nil {
		add(CheckResult{Name: "manifest-load", OK: false, Detail: err.Error()})
		return rep
	}
	rep.RuleCount = len(m.Rules)
	add(CheckResult{
		Name:   "manifest-load",
		OK:     true,
		Detail: fmt.Sprintf("loaded %d rules from %s", len(m.Rules), ManifestRelPath),
	})

	frontendRoot := filepath.Join(repoRoot, filepath.FromSlash(m.Meta.FrontendDir))
	managedOnDisk, err := discoverManagedSpecs(frontendRoot, m.Meta.ManagedSuites)
	if err != nil {
		add(CheckResult{Name: "spec-discovery", OK: false, Detail: err.Error()})
		return rep
	}
	rep.SpecCount = len(managedOnDisk)
	if len(managedOnDisk) == 0 {
		add(CheckResult{Name: "spec-discovery", OK: false, Detail: "no managed Playwright specs found on disk"})
		return rep
	}

	diskSet := make(map[string]struct{}, len(managedOnDisk))
	for _, s := range managedOnDisk {
		diskSet[s] = struct{}{}
	}

	referenced := map[string]struct{}{}
	var brokenSpecs []string
	var invalidProjects []string
	var emptyRules []string
	var staleSources []string

	checkSpecList := func(owner string, specs []string) {
		for _, raw := range specs {
			spec := normalizeRel(raw)
			if spec == "" || hasParentTraversal(spec) || filepath.IsAbs(spec) {
				brokenSpecs = append(brokenSpecs, fmt.Sprintf("%s:%s (unsafe path)", owner, raw))
				continue
			}
			full := filepath.Join(frontendRoot, filepath.FromSlash(spec))
			st, statErr := os.Stat(full)
			if statErr != nil || st.IsDir() {
				brokenSpecs = append(brokenSpecs, fmt.Sprintf("%s:%s", owner, spec))
				continue
			}
			if ProjectForSpec(spec) == "" {
				invalidProjects = append(invalidProjects, fmt.Sprintf("%s:%s", owner, spec))
			}
			referenced[spec] = struct{}{}
		}
	}

	if len(m.Fallback.Specs) == 0 {
		emptyRules = append(emptyRules, "fallback.specs is empty")
	}
	checkSpecList("fallback", m.Fallback.Specs)

	seenNames := map[string]struct{}{}
	for idx, r := range m.Rules {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = fmt.Sprintf("rule[%d]", idx)
			emptyRules = append(emptyRules, fmt.Sprintf("%s missing name", name))
		} else if _, dup := seenNames[name]; dup {
			emptyRules = append(emptyRules, fmt.Sprintf("duplicate rule name %q", name))
		} else {
			seenNames[name] = struct{}{}
		}
		if len(r.Routes) == 0 && len(r.Paths) == 0 {
			emptyRules = append(emptyRules, fmt.Sprintf("%s has no routes or paths", name))
		}
		if len(r.Specs) == 0 {
			emptyRules = append(emptyRules, fmt.Sprintf("%s has no specs", name))
		}
		checkSpecList(name, r.Specs)
		for _, prefix := range append(append([]string(nil), r.Routes...), r.Paths...) {
			norm := normalizeRel(prefix)
			if norm == "" || !strings.HasPrefix(norm, "src/") || hasParentTraversal(norm) {
				staleSources = append(staleSources, fmt.Sprintf("%s:%s (must start with src/)", name, prefix))
				continue
			}
			full := filepath.Join(frontendRoot, filepath.FromSlash(norm))
			if _, statErr := os.Stat(full); statErr != nil {
				staleSources = append(staleSources, fmt.Sprintf("%s:%s", name, norm))
			}
		}
	}

	var orphans []string
	for _, spec := range managedOnDisk {
		if _, ok := referenced[spec]; !ok {
			orphans = append(orphans, spec)
		}
	}

	sort.Strings(orphans)
	sort.Strings(brokenSpecs)
	sort.Strings(invalidProjects)
	sort.Strings(emptyRules)
	sort.Strings(staleSources)

	if len(orphans) > 0 {
		add(CheckResult{
			Name:   "orphan-specs",
			OK:     false,
			Detail: fmt.Sprintf("%d managed spec(s) missing from %s: %s", len(orphans), ManifestRelPath, strings.Join(orphans, ", ")),
		})
	} else {
		add(CheckResult{
			Name:   "orphan-specs",
			OK:     true,
			Detail: fmt.Sprintf("all %d managed Playwright specs covered (0 orphans)", len(managedOnDisk)),
		})
	}

	if len(brokenSpecs) > 0 || len(invalidProjects) > 0 {
		var parts []string
		if len(brokenSpecs) > 0 {
			parts = append(parts, "missing specs: "+strings.Join(brokenSpecs, ", "))
		}
		if len(invalidProjects) > 0 {
			parts = append(parts, "unmapped projects: "+strings.Join(invalidProjects, ", "))
		}
		add(CheckResult{Name: "spec-refs", OK: false, Detail: strings.Join(parts, "; ")})
	} else {
		add(CheckResult{Name: "spec-refs", OK: true, Detail: "all referenced specs exist and map to valid Playwright projects"})
	}

	if len(staleSources) > 0 || len(emptyRules) > 0 {
		var parts []string
		if len(staleSources) > 0 {
			parts = append(parts, "stale source prefixes: "+strings.Join(staleSources, ", "))
		}
		if len(emptyRules) > 0 {
			parts = append(parts, "rule errors: "+strings.Join(emptyRules, ", "))
		}
		add(CheckResult{Name: "source-refs", OK: false, Detail: strings.Join(parts, "; ")})
	} else {
		add(CheckResult{Name: "source-refs", OK: true, Detail: "all route/path prefixes match existing files under alt-frontend-sv/src/"})
	}

	return rep
}

func discoverManagedSpecs(frontendRoot string, suites []string) ([]string, error) {
	var specs []string
	for _, suite := range suites {
		suiteDir := filepath.Join(frontendRoot, "tests", "e2e", filepath.FromSlash(suite))
		st, err := os.Stat(suiteDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("stat suite %s: %w", suite, err)
		}
		if !st.IsDir() {
			continue
		}
		err = filepath.WalkDir(suiteDir, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".spec.ts") {
				return nil
			}
			rel, relErr := filepath.Rel(frontendRoot, path)
			if relErr != nil {
				return relErr
			}
			specs = append(specs, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk suite %s: %w", suite, err)
		}
	}
	sort.Strings(specs)
	return specs, nil
}

func hasParentTraversal(norm string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(norm), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func normalizeRel(p string) string {
	clean := filepath.ToSlash(filepath.Clean(strings.TrimSpace(p)))
	clean = strings.TrimPrefix(clean, "./")
	if clean == "." {
		return ""
	}
	return clean
}

func ensureNoSymlinkPath(target string) error {
	abs, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", target, err)
	}
	cur := filepath.Clean(abs)
	var stack []string
	for {
		stack = append(stack, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	tmpRoot := filepath.Clean(os.TempDir())
	for i := len(stack) - 1; i >= 0; i-- {
		p := stack[i]
		st, lerr := os.Lstat(p)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("stat %q: %w", p, lerr)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if p == tmpRoot {
				continue
			}
			return fmt.Errorf("refusing symlink component %q", p)
		}
	}
	return nil
}
