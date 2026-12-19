package commentcheck

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const generatedHeaderScanLines = 5

var (
	goGeneratedHeaderRE   = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)
	hashGeneratedHeaderRE = regexp.MustCompile(`^# Code generated (?:.* )?DO NOT EDIT\.$`)
)

type langKind int

const (
	langUnsupported langKind = iota
	langCStyle
	langHash
	langSvelte
)

func langForPath(norm string) langKind {
	switch strings.ToLower(filepath.Ext(norm)) {
	case ".go", ".rs", ".ts", ".tsx", ".js":
		return langCStyle
	case ".py", ".sh":
		return langHash
	case ".svelte":
		return langSvelte
	default:
		return langUnsupported
	}
}

func isSkippedPath(norm string) bool {
	return isIgnoredPath(norm) || isGeneratedPath(norm)
}

func isIgnoredPath(norm string) bool {
	return norm == "stopped-using-k8s" ||
		strings.HasPrefix(norm, "stopped-using-k8s/") ||
		strings.HasPrefix(norm, "scripts/harness/corpus/")
}

func isGeneratedPath(norm string) bool {
	return strings.HasPrefix(norm, "gen/") ||
		strings.Contains(norm, "/gen/") ||
		strings.HasSuffix(norm, ".pb.go") ||
		strings.HasSuffix(norm, ".connect.go") ||
		strings.HasSuffix(norm, "_pb2.py") ||
		strings.HasSuffix(norm, "_pb2_grpc.py") ||
		strings.HasSuffix(norm, "_pb.ts") ||
		strings.Contains(norm, "/lib/gen/")
}

func checkAddedFiles(repo string, addedByFile map[string]map[int]string) []Violation {
	paths := make([]string, 0, len(addedByFile))
	for p := range addedByFile {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var violations []Violation
	for _, rel := range paths {
		norm := filepath.ToSlash(rel)
		lang := langForPath(norm)
		if lang == langUnsupported || isSkippedPath(norm) {
			continue
		}
		added := addedByFile[rel]
		if len(added) == 0 {
			continue
		}
		violations = append(violations, checkSingleFile(repo, norm, lang, added)...)
	}
	return violations
}

func isGeneratedHeaderLine(line string) bool {
	return goGeneratedHeaderRE.MatchString(line) ||
		hashGeneratedHeaderRE.MatchString(line) ||
		strings.Contains(line, "@generated")
}

func hasGeneratedHeaderLines(lines []string) bool {
	limit := generatedHeaderScanLines
	if len(lines) < limit {
		limit = len(lines)
	}
	for i := 0; i < limit; i++ {
		if isGeneratedHeaderLine(lines[i]) {
			return true
		}
	}
	return false
}

func checkSingleFile(repo, rel string, lang langKind, added map[int]string) []Violation {
	fullPath := filepath.Join(repo, filepath.FromSlash(rel))
	diskLines, hasDisk := readTextLines(fullPath)
	if hasDisk {
		if hasGeneratedHeaderLines(diskLines) {
			return nil
		}
	} else {
		for lineNo := 1; lineNo <= generatedHeaderScanLines; lineNo++ {
			if line, ok := added[lineNo]; ok && isGeneratedHeaderLine(line) {
				return nil
			}
		}
	}

	var violations []Violation
	runStart := 0
	runLen := 0
	prevLine := 0
	flush := func() {
		if runLen >= 2 {
			violations = append(violations, Violation{
				Path:    rel,
				Line:    runStart,
				Count:   runLen,
				Message: fmt.Sprintf("%s:%d: %d consecutive comment lines added (max 1)", rel, runStart, runLen),
			})
		}
		runStart = 0
		runLen = 0
	}

	inBlock := false
	inHTML := false

	processLine := func(lineNo int, text string, isAdded bool) {
		var isComment bool
		isComment, inBlock, inHTML = classifyLine(lang, text, inBlock, inHTML)
		if !isAdded || !isComment || isExcludedCommentLine(text, lineNo) {
			flush()
			return
		}
		if runLen > 0 && lineNo == prevLine+1 {
			runLen++
		} else {
			flush()
			runStart = lineNo
			runLen = 1
		}
		prevLine = lineNo
	}

	if hasDisk {
		for idx, text := range diskLines {
			lineNo := idx + 1
			_, isAdded := added[lineNo]
			processLine(lineNo, text, isAdded)
		}
		flush()
		return violations
	}

	lineNums := make([]int, 0, len(added))
	for n := range added {
		lineNums = append(lineNums, n)
	}
	sort.Ints(lineNums)
	for _, n := range lineNums {
		if runLen > 0 && n != prevLine+1 {
			flush()
			inBlock = false
			inHTML = false
		}
		processLine(n, added[n], true)
	}
	flush()
	return violations
}

func classifyLine(lang langKind, line string, inBlock, inHTML bool) (bool, bool, bool) {
	trimmed := strings.TrimSpace(line)
	if lang == langHash {
		return strings.HasPrefix(trimmed, "#"), false, false
	}
	return scanCommentLine(trimmed, lang == langSvelte, inBlock, inHTML)
}

func scanCommentLine(trimmed string, allowHTML, inBlock, inHTML bool) (bool, bool, bool) {
	if inBlock {
		end := strings.Index(trimmed, "*/")
		if end < 0 {
			return true, true, false
		}
		rest := strings.TrimSpace(trimmed[end+2:])
		if rest == "" {
			return true, false, false
		}
		return scanCommentLine(rest, allowHTML, false, false)
	}
	if inHTML {
		end := strings.Index(trimmed, "-->")
		if end < 0 {
			return true, false, true
		}
		rest := strings.TrimSpace(trimmed[end+3:])
		if rest == "" {
			return true, false, false
		}
		return scanCommentLine(rest, allowHTML, false, false)
	}
	if trimmed == "" {
		return false, false, false
	}
	if strings.HasPrefix(trimmed, "//") {
		return true, false, false
	}
	if strings.HasPrefix(trimmed, "/*") {
		end := strings.Index(trimmed[2:], "*/")
		if end < 0 {
			return true, true, false
		}
		rest := strings.TrimSpace(trimmed[2+end+2:])
		if rest == "" {
			return true, false, false
		}
		return scanCommentLine(rest, allowHTML, false, false)
	}
	if allowHTML && strings.HasPrefix(trimmed, "<!--") {
		end := strings.Index(trimmed[4:], "-->")
		if end < 0 {
			return true, false, true
		}
		rest := strings.TrimSpace(trimmed[4+end+3:])
		if rest == "" {
			return true, false, false
		}
		return scanCommentLine(rest, allowHTML, false, false)
	}
	return false, false, false
}

func isExcludedCommentLine(line string, lineNo int) bool {
	if lineNo == 1 && strings.HasPrefix(line, "#!") {
		return true
	}
	trimmed := strings.TrimSpace(line)
	if strings.Contains(trimmed, "SPDX-License-Identifier") || strings.Contains(trimmed, "Copyright") {
		return true
	}
	if strings.HasPrefix(trimmed, "#") {
		body := strings.TrimSpace(trimmed[1:])
		if hasWordPrefix(body, "noqa") ||
			strings.HasPrefix(body, "type: ignore") ||
			strings.HasPrefix(body, "type:ignore") ||
			strings.HasPrefix(body, "pyright:") {
			return true
		}
	}
	if strings.HasPrefix(trimmed, "//") {
		raw := trimmed[2:]
		if hasWordPrefix(raw, "nolint") || strings.HasPrefix(trimmed, "//go:") || hasBuildTagPrefix(trimmed) {
			return true
		}
		body := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "///") && !strings.HasPrefix(trimmed, "//!") && strings.HasPrefix(body, "SAFETY:") {
			return true
		}
		if strings.HasPrefix(body, "eslint-") ||
			strings.HasPrefix(body, "biome-ignore") ||
			strings.HasPrefix(body, "@ts-") {
			return true
		}
	}
	if strings.HasPrefix(trimmed, "/*") {
		body := strings.TrimSpace(trimmed[2:])
		if strings.HasPrefix(body, "eslint-") || strings.HasPrefix(body, "biome-ignore") {
			return true
		}
	}
	if strings.HasPrefix(trimmed, "<!--") {
		body := strings.TrimSpace(trimmed[4:])
		if strings.HasPrefix(body, "biome-ignore") {
			return true
		}
	}
	return false
}

func hasWordPrefix(s, word string) bool {
	if !strings.HasPrefix(s, word) {
		return false
	}
	if len(s) == len(word) {
		return true
	}
	next := s[len(word)]
	return next == ':' || next == ' ' || next == '\t'
}

func hasBuildTagPrefix(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "// +build") {
		return false
	}
	if len(trimmed) == len("// +build") {
		return true
	}
	next := trimmed[len("// +build")]
	return next == ' ' || next == '\t'
}
