package affected

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"alt/scripts/altharness/internal/lint"
)

// Finding describes one fail-closed doctor integrity violation.
type Finding struct {
	Check  string `json:"check"`
	Detail string `json:"detail"`
}

// DoctorReport is the structured result of `alt-harness affected doctor`.
type DoctorReport struct {
	OK            bool      `json:"ok"`
	ManifestPath  string    `json:"manifest_path"`
	TargetCount   int       `json:"target_count"`
	RuleCount     int       `json:"rule_count"`
	WorkflowCount int       `json:"workflow_count"`
	Findings      []Finding `json:"findings"`
}

// RunDoctor validates all four fail-closed invariants on repoRoot.
func RunDoctor(ctx context.Context, repoRoot string) DoctorReport {
	rep := DoctorReport{
		OK:           true,
		ManifestPath: filepath.Join(repoRoot, filepath.FromSlash(ManifestRelPath)),
	}
	addFinding := func(check, detail string) {
		rep.OK = false
		rep.Findings = append(rep.Findings, Finding{Check: check, Detail: detail})
	}

	allTargets, err := lint.ListTargets(repoRoot)
	if err != nil {
		addFinding("list-targets", err.Error())
		return rep
	}
	rep.TargetCount = len(allTargets)

	manifest, err := LoadManifest(repoRoot)
	if err != nil {
		addFinding("manifest-load", err.Error())
		return rep
	}
	rep.RuleCount = len(manifest.Rules)

	rules, err := compileRules(manifest)
	if err != nil {
		addFinding("manifest-compile", err.Error())
		return rep
	}

	trackedFiles, err := TrackedFiles(ctx, repoRoot)
	if err != nil {
		addFinding("git-ls-files", err.Error())
		return rep
	}

	targetSet := make(map[string]struct{}, len(allTargets))
	for _, t := range allTargets {
		targetSet[t] = struct{}{}
	}

	// Check 2: manifest targets missing from run.sh --list.
	for _, r := range rules {
		for _, tgt := range r.targets {
			if _, ok := targetSet[tgt]; !ok {
				addFinding("unknown-target", fmt.Sprintf("rule %q references target %q missing from run.sh --list", r.name, tgt))
			}
		}
	}

	// Check 3: manifest globs matching no tracked file.
	for _, r := range rules {
		for _, pat := range r.patterns {
			if pat.negated {
				continue
			}
			matchedAny := false
			for _, f := range trackedFiles {
				if pat.re.MatchString(f) {
					matchedAny = true
					break
				}
			}
			if !matchedAny {
				addFinding("dead-glob", fmt.Sprintf("rule %q glob %q matches no tracked file", r.name, pat.raw))
			}
		}
	}

	dirTargets, _ := ClassifyTargets(repoRoot, allTargets)

	// Check 1: run.sh --list targets that no tracked path resolves to.
	resolvedPerFile := make(map[string]map[string]struct{}, len(trackedFiles))
	reachable := map[string]struct{}{"repo": {}}
	for _, f := range trackedFiles {
		tgts := resolveWithCompiled(dirTargets, rules, []string{f})
		tset := make(map[string]struct{}, len(tgts))
		for _, t := range tgts {
			tset[t] = struct{}{}
			reachable[t] = struct{}{}
		}
		resolvedPerFile[f] = tset
	}
	for _, t := range allTargets {
		if _, ok := reachable[t]; !ok {
			addFinding("unreachable-target", fmt.Sprintf("target %q from run.sh --list cannot be resolved by any tracked path", t))
		}
	}

	// Check 4: CI parity against .github/workflows pull_request paths.
	workflows, err := ParseWorkflowDir(filepath.Join(repoRoot, ".github", "workflows"))
	if err != nil {
		addFinding("workflow-parse", err.Error())
		return rep
	}
	rep.WorkflowCount = len(workflows)

	for _, wf := range workflows {
		if len(wf.PRPaths) == 0 {
			continue
		}
		wfPatterns, perr := compilePatterns(wf.PRPaths)
		if perr != nil {
			addFinding("ci-parity", fmt.Sprintf("workflow %s: %v", wf.File, perr))
			continue
		}
		for _, tgt := range wf.Targets {
			if _, ok := targetSet[tgt]; !ok {
				continue
			}
			missingByGlob := map[string]string{}
			for _, f := range trackedFiles {
				matched, posGlob := matchOrderedPatterns(wfPatterns, f)
				if !matched {
					continue
				}
				if _, ok := resolvedPerFile[f][tgt]; !ok {
					if _, recorded := missingByGlob[posGlob]; !recorded {
						missingByGlob[posGlob] = f
					}
				}
			}
			if len(missingByGlob) > 0 {
				globs := make([]string, 0, len(missingByGlob))
				for g := range missingByGlob {
					globs = append(globs, g)
				}
				sort.Strings(globs)
				for _, g := range globs {
					addFinding("ci-parity", fmt.Sprintf("workflow %s glob %q (e.g. %s) does not resolve to target %q", wf.File, g, missingByGlob[g], tgt))
				}
			}
		}
	}

	return rep
}

func formatDoctorText(rep DoctorReport) string {
	var b strings.Builder
	status := "OK"
	if !rep.OK {
		status = fmt.Sprintf("FAILED (%d finding(s))", len(rep.Findings))
	}
	fmt.Fprintf(&b, "affected doctor: %s (targets=%d, rules=%d, workflows=%d)\n", status, rep.TargetCount, rep.RuleCount, rep.WorkflowCount)
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "  - [%s] %s\n", f.Check, f.Detail)
	}
	return b.String()
}
