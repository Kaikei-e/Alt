package affected

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// WorkflowSpec captures pull_request path globs and lint targets invoked by one workflow.
type WorkflowSpec struct {
	File    string
	PRPaths []string
	Targets []string
}

var (
	reRunShCall    = regexp.MustCompile(`\./scripts/lint/run\.sh\s+(?:--policy(?:=|\s+)\S+\s+)*([^\s;|&]+)`)
	reInputExpr    = regexp.MustCompile(`\$\{\{\s*inputs\.([A-Za-z0-9_-]+)\s*\}\}`)
	reReusableUses = regexp.MustCompile(`uses:\s*\./\.github/workflows/([^\s#]+)`)
	reForLoopStart = regexp.MustCompile(`\bfor\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\b`)
)

// ParseWorkflowDir reads all workflow YAML files and extracts PR paths and run.sh targets.
func ParseWorkflowDir(workflowsDir string) ([]WorkflowSpec, error) {
	entries, err := os.ReadDir(workflowsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read workflows dir %s: %w", workflowsDir, err)
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") {
			files = append(files, name)
		}
	}
	sort.Strings(files)

	reusableInputs := map[string][]string{}
	fileLines := make(map[string][]string, len(files))
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join(workflowsDir, name))
		if err != nil {
			return nil, fmt.Errorf("read workflow %s: %w", name, err)
		}
		lines := splitLines(string(raw))
		fileLines[name] = lines
		if inputs := extractReusableTargetInputs(lines); len(inputs) > 0 {
			reusableInputs[name] = inputs
		}
	}

	var specs []WorkflowSpec
	for _, name := range files {
		lines := fileLines[name]
		if isWorkflowCallOnly(lines) {
			continue
		}
		targets := extractWorkflowTargets(lines, reusableInputs)
		if len(targets) == 0 {
			continue
		}
		specs = append(specs, WorkflowSpec{
			File:    name,
			PRPaths: extractPullRequestPaths(lines),
			Targets: targets,
		})
	}
	return specs, nil
}

func splitLines(src string) []string {
	src = strings.TrimPrefix(src, "\uFEFF")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = strings.ReplaceAll(src, "\r", "\n")
	return strings.Split(src, "\n")
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func stripYAMLInlineComment(s string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '#':
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return strings.TrimSpace(s[:i])
			}
		}
	}
	return strings.TrimSpace(s)
}

func unquoteYAML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func parseFlowStringList(inner string) []string {
	var out []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		tok := unquoteYAML(cur.String())
		if tok != "" {
			out = append(out, tok)
		}
		cur.Reset()
	}
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			cur.WriteByte(c)
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(inner) {
				cur.WriteByte(c)
				i++
				cur.WriteByte(inner[i])
				continue
			}
			if c == '"' {
				inDouble = false
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '\'':
			inSingle = true
			cur.WriteByte(c)
		case '"':
			inDouble = true
			cur.WriteByte(c)
		case ',':
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return out
}

func extractPullRequestPaths(lines []string) []string {
	inOn := false
	inPR := false
	inPaths := false
	prIndent := -1
	pathsIndent := -1
	var paths []string

	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingSpaces(raw)
		clean := stripYAMLInlineComment(trimmed)

		if indent == 0 {
			if clean == "on:" || strings.HasPrefix(clean, "on:") {
				inOn = clean == "on:"
				inPR = false
				inPaths = false
				continue
			}
			inOn = false
			inPR = false
			inPaths = false
			continue
		}
		if !inOn {
			continue
		}

		if inPaths {
			if indent > pathsIndent && strings.HasPrefix(clean, "- ") {
				item := unquoteYAML(strings.TrimSpace(clean[2:]))
				if item != "" {
					paths = append(paths, item)
				}
				continue
			}
			if indent == pathsIndent && strings.HasPrefix(clean, "- ") {
				item := unquoteYAML(strings.TrimSpace(clean[2:]))
				if item != "" {
					paths = append(paths, item)
				}
				continue
			}
			inPaths = false
		}

		if inPR && indent <= prIndent {
			inPR = false
		}

		if !inPR {
			if clean == "pull_request:" {
				inPR = true
				prIndent = indent
			}
			continue
		}

		if strings.HasPrefix(clean, "paths:") {
			rest := strings.TrimSpace(strings.TrimPrefix(clean, "paths:"))
			if strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
				paths = append(paths, parseFlowStringList(rest[1:len(rest)-1])...)
				inPaths = false
			} else if rest == "" {
				inPaths = true
				pathsIndent = indent
			}
		}
	}
	return paths
}

func isWorkflowCallOnly(lines []string) bool {
	inOn := false
	hasCall := false
	hasOther := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingSpaces(raw)
		clean := stripYAMLInlineComment(trimmed)
		if indent == 0 {
			if clean == "on:" {
				inOn = true
				continue
			}
			if strings.HasPrefix(clean, "on:") {
				return strings.Contains(clean, "workflow_call") && !strings.Contains(clean, "pull_request")
			}
			inOn = false
			continue
		}
		if !inOn {
			continue
		}
		if indent == 2 && strings.HasSuffix(clean, ":") {
			key := strings.TrimSuffix(clean, ":")
			if key == "workflow_call" {
				hasCall = true
			} else {
				hasOther = true
			}
		}
	}
	return hasCall && !hasOther
}

func extractReusableTargetInputs(lines []string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(name string) {
		if name == "" {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}

	for i, raw := range lines {
		clean := stripYAMLInlineComment(strings.TrimSpace(raw))
		if clean == "" || strings.HasPrefix(clean, "#") {
			continue
		}
		m := reRunShCall.FindStringSubmatch(clean)
		if len(m) < 2 {
			continue
		}
		arg := unquoteYAML(m[1])
		if im := reInputExpr.FindStringSubmatch(clean); len(im) >= 2 && strings.Contains(arg, "inputs.") {
			add(im[1])
			continue
		}
		if strings.HasPrefix(arg, "$") {
			varName := strings.Trim(strings.TrimPrefix(arg, "$"), "{}\"'")
			if val := findEnvAssignment(lines, i, varName); val != "" {
				if im := reInputExpr.FindStringSubmatch(val); len(im) >= 2 {
					add(im[1])
				}
			}
		}
	}
	return out
}

func findEnvAssignment(lines []string, runLineIdx int, varName string) string {
	if varName == "" {
		return ""
	}
	prefix := varName + ":"
	limit := runLineIdx - 20
	if limit < 0 {
		limit = 0
	}
	for j := runLineIdx - 1; j >= limit; j-- {
		trimmed := strings.TrimSpace(lines[j])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- name:") || strings.HasPrefix(trimmed, "- uses:") {
			break
		}
		clean := stripYAMLInlineComment(trimmed)
		if strings.HasPrefix(clean, prefix) {
			return unquoteYAML(strings.TrimSpace(strings.TrimPrefix(clean, prefix)))
		}
	}
	return ""
}

func extractForLoopTargets(lines []string, runLineIdx int, varName string) []string {
	limit := runLineIdx - 20
	if limit < 0 {
		limit = 0
	}
	for j := runLineIdx - 1; j >= limit; j-- {
		m := reForLoopStart.FindStringSubmatch(lines[j])
		if len(m) < 2 || m[1] != varName {
			continue
		}
		var parts []string
		for k := j; k < runLineIdx; k++ {
			seg := strings.TrimSpace(lines[k])
			seg = strings.TrimSuffix(seg, `\`)
			parts = append(parts, seg)
			if strings.Contains(lines[k], "; do") || strings.HasSuffix(strings.TrimSpace(lines[k]), "do") {
				break
			}
		}
		joined := strings.Join(parts, " ")
		reList := regexp.MustCompile(`\bfor\s+` + regexp.QuoteMeta(varName) + `\s+in\s+(.*?)(?:;\s*do|\bdo\b)`)
		lm := reList.FindStringSubmatch(joined)
		if len(lm) < 2 {
			return nil
		}
		var out []string
		for _, tok := range strings.Fields(lm[1]) {
			tok = unquoteYAML(tok)
			if tok != "" && !strings.HasPrefix(tok, "$") && !strings.HasPrefix(tok, "-") {
				out = append(out, tok)
			}
		}
		return out
	}
	return nil
}

func extractWorkflowTargets(lines []string, reusableInputs map[string][]string) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(t string) {
		t = strings.TrimSpace(t)
		t = strings.TrimPrefix(t, "./")
		t = strings.TrimSuffix(t, "/")
		if t == "" || t == "--list" || t == "all" || strings.HasPrefix(t, "-") || strings.HasPrefix(t, "$") {
			return
		}
		if _, ok := seen[t]; ok {
			return
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}

	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		clean := stripYAMLInlineComment(trimmed)

		if m := reRunShCall.FindStringSubmatch(clean); len(m) >= 2 {
			arg := unquoteYAML(m[1])
			if !strings.HasPrefix(arg, "$") {
				add(arg)
			} else {
				varName := strings.Trim(strings.TrimPrefix(arg, "$"), "{}\"'")
				if val := findEnvAssignment(lines, i, varName); val != "" && !strings.Contains(val, "${{") {
					add(val)
				} else {
					for _, loopTarget := range extractForLoopTargets(lines, i, varName) {
						add(loopTarget)
					}
				}
			}
		}

		if um := reReusableUses.FindStringSubmatch(clean); len(um) >= 2 {
			wfName := um[1]
			inputNames := reusableInputs[wfName]
			if len(inputNames) == 0 {
				continue
			}
			wantInput := make(map[string]struct{}, len(inputNames))
			for _, in := range inputNames {
				wantInput[in] = struct{}{}
			}
			usesIndent := leadingSpaces(raw)
			inWith := false
			withIndent := -1
			for j := i + 1; j < len(lines); j++ {
				t2 := strings.TrimSpace(lines[j])
				if t2 == "" || strings.HasPrefix(t2, "#") {
					continue
				}
				ind2 := leadingSpaces(lines[j])
				if ind2 < usesIndent {
					break
				}
				c2 := stripYAMLInlineComment(t2)
				if ind2 == usesIndent {
					if c2 == "with:" {
						inWith = true
						withIndent = ind2
						continue
					}
					if inWith {
						break
					}
					continue
				}
				if inWith && ind2 > withIndent {
					if colon := strings.IndexByte(c2, ':'); colon > 0 {
						key := strings.TrimSpace(c2[:colon])
						val := unquoteYAML(strings.TrimSpace(c2[colon+1:]))
						if _, ok := wantInput[key]; ok && !strings.Contains(val, "${{") {
							add(val)
						}
					}
				}
			}
		}
	}
	return out
}
