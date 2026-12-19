package affected

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"alt/scripts/altharness/internal/tomlx"
)

const (
	ExitOK      = 0
	ExitFail    = 1
	ExitBlocked = 2

	ManifestRelPath = "scripts/lint/affected.toml"
	EvidenceDirRel  = ".harness/evidence/affected"
)

// Manifest models scripts/lint/affected.toml.
type Manifest struct {
	Rules []Rule `toml:"rules"`
}

// Rule maps ordered path globs (supporting ! negations) to lint targets.
type Rule struct {
	Name    string   `toml:"name"`
	Paths   []string `toml:"paths"`
	Targets []string `toml:"targets"`
}

// ResolveResult is the structured output of `alt-harness affected`.
type ResolveResult struct {
	Base         string   `json:"base"`
	MergeBase    string   `json:"merge_base"`
	ChangedFiles []string `json:"changed_files"`
	Targets      []string `json:"targets"`
}

type compiledPattern struct {
	raw     string
	negated bool
	re      *regexp.Regexp
}

type compiledRule struct {
	name     string
	patterns []compiledPattern
	targets  []string
}

// LoadManifest reads and parses scripts/lint/affected.toml via tomlx.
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
	return &m, nil
}

func compileGlob(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteByte('^')
	n := len(pattern)
	for i := 0; i < n; {
		c := pattern[i]
		if c == '*' {
			if i+1 < n && pattern[i+1] == '*' {
				if i+2 < n && pattern[i+2] == '/' {
					b.WriteString("(?:.+/)?")
					i += 3
					continue
				}
				b.WriteString(".*")
				i += 2
				continue
			}
			b.WriteString("[^/]*")
			i++
			continue
		}
		if c == '?' {
			b.WriteString("[^/]")
			i++
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(c)))
		i++
	}
	b.WriteByte('$')
	return regexp.Compile(b.String())
}

func compilePatterns(raws []string) ([]compiledPattern, error) {
	out := make([]compiledPattern, 0, len(raws))
	for _, raw := range raws {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		neg := strings.HasPrefix(p, "!")
		body := p
		if neg {
			body = strings.TrimPrefix(p, "!")
		}
		re, err := compileGlob(body)
		if err != nil {
			return nil, fmt.Errorf("invalid glob %q: %w", raw, err)
		}
		out = append(out, compiledPattern{raw: p, negated: neg, re: re})
	}
	return out, nil
}

func matchOrderedPatterns(patterns []compiledPattern, file string) (bool, string) {
	matched := false
	lastPos := ""
	for _, pat := range patterns {
		if !pat.re.MatchString(file) {
			continue
		}
		if pat.negated {
			matched = false
		} else {
			matched = true
			lastPos = pat.raw
		}
	}
	return matched, lastPos
}

func compileRules(m *Manifest) ([]compiledRule, error) {
	if m == nil {
		return nil, nil
	}
	out := make([]compiledRule, 0, len(m.Rules))
	for idx, r := range m.Rules {
		name := strings.TrimSpace(r.Name)
		if name == "" {
			name = fmt.Sprintf("rule[%d]", idx)
		}
		pats, err := compilePatterns(r.Paths)
		if err != nil {
			return nil, fmt.Errorf("rule %s: %w", name, err)
		}
		out = append(out, compiledRule{
			name:     name,
			patterns: pats,
			targets:  r.Targets,
		})
	}
	return out, nil
}

// ClassifyTargets splits run.sh --list targets into directory targets and named targets.
func ClassifyTargets(repoRoot string, allTargets []string) (dirTargets []string, namedTargets []string) {
	for _, t := range allTargets {
		isNamedScript := false
		if !strings.Contains(t, "/") {
			if st, err := os.Stat(filepath.Join(repoRoot, "scripts", "lint", t+".sh")); err == nil && !st.IsDir() {
				isNamedScript = true
			}
		}
		if !isNamedScript {
			if st, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(t))); err == nil && st.IsDir() {
				dirTargets = append(dirTargets, t)
				continue
			}
		}
		namedTargets = append(namedTargets, t)
	}
	sort.Slice(dirTargets, func(i, j int) bool {
		if len(dirTargets[i]) != len(dirTargets[j]) {
			return len(dirTargets[i]) > len(dirTargets[j])
		}
		return dirTargets[i] < dirTargets[j]
	})
	sort.Strings(namedTargets)
	return dirTargets, namedTargets
}

// ResolvePaths maps repo-relative changed file paths to sorted lint targets.
func ResolvePaths(repoRoot string, m *Manifest, allTargets []string, changedFiles []string) ([]string, error) {
	dirTargets, _ := ClassifyTargets(repoRoot, allTargets)
	rules, err := compileRules(m)
	if err != nil {
		return nil, err
	}
	return resolveWithCompiled(dirTargets, rules, changedFiles), nil
}

func resolveWithCompiled(dirTargets []string, rules []compiledRule, changedFiles []string) []string {
	seen := map[string]struct{}{
		"repo": {},
	}
	for _, raw := range changedFiles {
		p := normalizeRelPath(raw)
		if p == "" {
			continue
		}
		for _, d := range dirTargets {
			if p == d || strings.HasPrefix(p, d+"/") {
				seen[d] = struct{}{}
				break
			}
		}
		for _, r := range rules {
			if ok, _ := matchOrderedPatterns(r.patterns, p); ok {
				for _, tgt := range r.targets {
					if trimmed := strings.TrimSpace(tgt); trimmed != "" {
						seen[trimmed] = struct{}{}
					}
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func normalizeRelPath(p string) string {
	s := strings.TrimSpace(filepath.ToSlash(p))
	s = strings.TrimPrefix(s, "./")
	if s == "." {
		return ""
	}
	return s
}
