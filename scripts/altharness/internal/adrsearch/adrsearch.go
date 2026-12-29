// Package adrsearch implements `alt-harness adr-search` and `adr-show` over DocDag ADR bodies.
package adrsearch

import (
	"alt/scripts/altharness/internal/execx"
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxMatchesPerADR = 5
	maxLineRunes     = 200
	usageLine        = "usage: alt-harness adr-search [-i] [-l] [--binding] <pattern>"
	escapedPipeNote  = `note: read "\|" as alternation; use [|] for a literal pipe`
)

type parsedArgs struct {
	ignoreCase  bool
	listOnly    bool
	bindingOnly bool
	help        bool
	pattern     string
}

type graphNode struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Path   string `json:"path"`
}

type graphLink struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type"`
}

type graphExport struct {
	Nodes []graphNode `json:"nodes"`
	Links []graphLink `json:"links"`
}

type lineMatch struct {
	lineNo     int
	text       string
	matchStart int
}

type adrMatch struct {
	node  graphNode
	lines []lineMatch
}

// corpus is the ADR graph of the checkout that contains the working directory.
type corpus struct {
	root               string
	nodes              []graphNode
	nodesByID          map[string]graphNode
	bindingIDs         map[string]bool
	supersedesByTarget map[string][]string
}

func loadCorpus(ctx context.Context) (corpus, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return corpus{}, fmt.Errorf("cannot determine working directory: %w", err)
	}
	root, err := resolveGitRoot(ctx, cwd)
	if err != nil {
		return corpus{}, err
	}
	graph, err := loadGraph(ctx, root)
	if err != nil {
		return corpus{}, err
	}
	bindingIDs, err := loadBindingIDs(ctx, root)
	if err != nil {
		return corpus{}, err
	}

	nodesByID := make(map[string]graphNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodesByID[node.ID] = node
	}
	var missingBinding []string
	for id := range bindingIDs {
		if _, ok := nodesByID[id]; !ok {
			missingBinding = append(missingBinding, id)
		}
	}
	if len(missingBinding) > 0 {
		sort.Strings(missingBinding)
		return corpus{}, fmt.Errorf("binding ADR %s missing from docdag export", strings.Join(missingBinding, ", "))
	}
	return corpus{
		root:               root,
		nodes:              graph.Nodes,
		nodesByID:          nodesByID,
		bindingIDs:         bindingIDs,
		supersedesByTarget: buildSupersedesIndex(graph.Links),
	}, nil
}

func (c corpus) path(node graphNode) string {
	p := filepath.FromSlash(node.Path)
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.root, p)
}

func (c corpus) header(node graphNode) string {
	header := fmt.Sprintf("%s [%s] %s", node.ID, node.Status, node.Title)
	if len(c.supersedesByTarget[node.ID]) == 0 {
		return header
	}
	current, pending := resolveSuccessors(node.ID, c.supersedesByTarget, c.nodesByID, c.bindingIDs)
	if len(current) > 0 {
		header += " -> current: " + strings.Join(current, ", ")
	}
	if len(pending) > 0 {
		header += " -> pending: " + strings.Join(pending, ", ")
	}
	return header
}

// Run executes `alt-harness adr-search` using the process working directory and environment.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	opts, err := parseArgs(args)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "alt-harness adr-search: %v\n%s\n", err, usageLine)
		return 2
	}
	if opts.help {
		_, _ = fmt.Fprintln(stdout, usageLine)
		return 0
	}

	rawPattern := opts.pattern
	rewritten, rewrotePipe := rewriteEscapedPipe(rawPattern)
	compilePattern := rewritten
	if opts.ignoreCase {
		compilePattern = "(?i)" + rewritten
	}
	re, err := regexp.Compile(compilePattern)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "alt-harness adr-search: invalid regexp %q: %v\n", rawPattern, err)
		return 2
	}
	if rewrotePipe {
		_, _ = fmt.Fprintln(stderr, escapedPipeNote)
	}

	c, err := loadCorpus(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "alt-harness adr-search: %v\n", err)
		return 2
	}

	var matches []adrMatch
	searched := 0
	bindingMatches := 0
	for _, node := range c.nodes {
		if opts.bindingOnly && !c.bindingIDs[node.ID] {
			continue
		}
		lineMatches, err := scanADRFile(c.path(node), re, opts.listOnly)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "alt-harness adr-search: cannot read %s: %v\n", node.Path, err)
			return 2
		}
		searched++
		if len(lineMatches) == 0 {
			continue
		}
		if c.bindingIDs[node.ID] {
			bindingMatches++
		}
		matches = append(matches, adrMatch{node: node, lines: lineMatches})
	}

	if searched == 0 {
		if opts.bindingOnly {
			_, _ = fmt.Fprintln(stderr, "alt-harness adr-search: no binding ADRs to search")
		} else {
			_, _ = fmt.Fprintln(stderr, "alt-harness adr-search: no ADRs to search")
		}
		return 2
	}

	if len(matches) == 0 {
		_, _ = fmt.Fprintf(stderr, "no ADR matches %s (%d ADRs searched)\n", rawPattern, searched)
		return 1
	}

	sort.Slice(matches, func(i, j int) bool {
		return matches[i].node.ID > matches[j].node.ID
	})

	scope := "every ADR was searched."
	if opts.bindingOnly {
		scope = "every binding ADR was searched."
	}
	summary := fmt.Sprintf("# %d of %d ADRs match (%d binding); %s", len(matches), searched, bindingMatches, scope)
	if !opts.listOnly {
		summary += " -l prints headers only."
	}
	_, _ = fmt.Fprintln(stdout, summary)

	for _, m := range matches {
		_, _ = fmt.Fprintln(stdout, c.header(m.node))
		if opts.listOnly {
			continue
		}
		shown := len(m.lines)
		if shown > maxMatchesPerADR {
			shown = maxMatchesPerADR
		}
		for _, lm := range m.lines[:shown] {
			_, _ = fmt.Fprintf(stdout, "  %d: %s\n", lm.lineNo, formatMatchWindow(lm.text, lm.matchStart, maxLineRunes))
		}
		if dropped := len(m.lines) - shown; dropped > 0 {
			_, _ = fmt.Fprintf(stdout, "  ... %d more\n", dropped)
		}
	}
	return 0
}

func parseArgs(args []string) (parsedArgs, error) {
	var opts parsedArgs
	var positionals []string
	flagsDone := false
	for _, arg := range args {
		if flagsDone || arg == "-" || !strings.HasPrefix(arg, "-") {
			positionals = append(positionals, arg)
			continue
		}
		if arg == "--" {
			flagsDone = true
			continue
		}
		if arg == "-h" || arg == "--help" {
			opts.help = true
			return opts, nil
		}
		if arg == "--binding" {
			opts.bindingOnly = true
			continue
		}
		if strings.HasPrefix(arg, "--") {
			return opts, fmt.Errorf("unknown flag %q", arg)
		}
		for i := 1; i < len(arg); i++ {
			switch arg[i] {
			case 'i':
				opts.ignoreCase = true
			case 'l':
				opts.listOnly = true
			default:
				return opts, fmt.Errorf("unknown flag %q", arg)
			}
		}
	}
	if len(positionals) != 1 {
		return opts, fmt.Errorf("expected exactly 1 pattern argument, got %d", len(positionals))
	}
	opts.pattern = positionals[0]
	return opts, nil
}

// rewriteEscapedPipe turns grep-style `\|` outside [...] into `|`, leaving `\\|`, \Q...\E, and classes intact.
func rewriteEscapedPipe(pattern string) (string, bool) {
	var b strings.Builder
	b.Grow(len(pattern))
	inClass := false
	classStart := false
	allowNegate := false
	changed := false

	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if inClass {
			if c == '\\' && i+1 < len(pattern) {
				b.WriteByte(c)
				b.WriteByte(pattern[i+1])
				i++
				classStart = false
				allowNegate = false
				continue
			}
			if c == '[' {
				if end := posixClassEnd(pattern[i:]); end > 0 {
					b.WriteString(pattern[i : i+end])
					i += end - 1
					classStart = false
					allowNegate = false
					continue
				}
			}
			if c == '^' && allowNegate {
				b.WriteByte(c)
				allowNegate = false
				continue
			}
			if c == ']' && !classStart {
				inClass = false
				b.WriteByte(c)
				continue
			}
			classStart = false
			allowNegate = false
			b.WriteByte(c)
			continue
		}
		if c == '\\' && i+1 < len(pattern) {
			next := pattern[i+1]
			if next == 'Q' {
				end := strings.Index(pattern[i+2:], `\E`)
				if end < 0 {
					b.WriteString(pattern[i:])
					return b.String(), changed
				}
				b.WriteString(pattern[i : i+2+end+2])
				i = i + 2 + end + 1
				continue
			}
			if next == '|' {
				b.WriteByte('|')
				changed = true
			} else {
				b.WriteByte(c)
				b.WriteByte(next)
			}
			i++
			continue
		}
		if c == '[' {
			inClass = true
			classStart = true
			allowNegate = true
		}
		b.WriteByte(c)
	}
	return b.String(), changed
}

func posixClassEnd(s string) int {
	if !strings.HasPrefix(s, "[:") {
		return -1
	}
	j := 2
	if j < len(s) && s[j] == '^' {
		j++
	}
	nameStart := j
	for j < len(s) && ((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z')) {
		j++
	}
	if j == nameStart || j+1 >= len(s) || s[j] != ':' || s[j+1] != ']' {
		return -1
	}
	return j + 2
}

func resolveRealPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

func resolveGitRoot(ctx context.Context, cwd string) (string, error) {
	resolved := resolveRealPath(cwd)
	stdout, stderr, code, err := execx.Combined(ctx, execx.Cmd{
		Args: []string{"git", "-C", resolved, "rev-parse", "--path-format=absolute", "--show-toplevel"},
	})
	if err != nil {
		return "", err
	}
	if code != 0 {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = fmt.Sprintf("exit %d", code)
		}
		return "", fmt.Errorf("not inside a git repository (%s): %s", cwd, detail)
	}
	root := strings.TrimSpace(stdout)
	if root == "" {
		return "", fmt.Errorf("git returned empty repository root for %s", cwd)
	}
	return resolveRealPath(root), nil
}

func loadGraph(ctx context.Context, root string) (graphExport, error) {
	stdout, stderr, code, err := execx.Combined(ctx, execx.Cmd{
		Args: []string{"docdag", "export", "--format", "json"},
		Dir:  root,
	})
	if err != nil {
		return graphExport{}, err
	}
	if code != 0 {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		if detail == "" {
			detail = fmt.Sprintf("exit %d", code)
		}
		return graphExport{}, fmt.Errorf("docdag export failed: %s", detail)
	}
	var graph graphExport
	if err := json.Unmarshal([]byte(stdout), &graph); err != nil {
		return graphExport{}, fmt.Errorf("docdag export returned invalid JSON: %w", err)
	}
	return graph, nil
}

func loadBindingIDs(ctx context.Context, root string) (map[string]bool, error) {
	stdout, stderr, code, err := execx.Combined(ctx, execx.Cmd{
		Args: []string{"docdag", "query", "--binding", "--format", "json"},
		Dir:  root,
	})
	if err != nil {
		return nil, err
	}
	if code != 0 {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		if detail == "" {
			detail = fmt.Sprintf("exit %d", code)
		}
		return nil, fmt.Errorf("docdag query failed: %s", detail)
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		return nil, fmt.Errorf("docdag query returned invalid JSON: %w", err)
	}
	ids := make(map[string]bool, len(rows))
	for i, row := range rows {
		if row.ID == "" {
			return nil, fmt.Errorf("docdag query row %d is missing id", i)
		}
		ids[row.ID] = true
	}
	return ids, nil
}

func buildSupersedesIndex(links []graphLink) map[string][]string {
	sets := make(map[string]map[string]struct{})
	for _, link := range links {
		if link.Type != "supersedes" || link.Source == "" || link.Target == "" {
			continue
		}
		if sets[link.Target] == nil {
			sets[link.Target] = make(map[string]struct{})
		}
		sets[link.Target][link.Source] = struct{}{}
	}
	out := make(map[string][]string, len(sets))
	for target, srcSet := range sets {
		list := make([]string, 0, len(srcSet))
		for src := range srcSet {
			list = append(list, src)
		}
		out[target] = list
	}
	return out
}

func resolveSuccessors(
	start string,
	supersedesByTarget map[string][]string,
	nodesByID map[string]graphNode,
	bindingIDs map[string]bool,
) ([]string, []string) {
	visited := map[string]bool{start: true}
	queue := append([]string(nil), supersedesByTarget[start]...)
	currentSet := make(map[string]struct{})
	pendingSet := make(map[string]struct{})

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if visited[cur] {
			continue
		}
		visited[cur] = true
		// Stop each branch at the first binding ADR reported by docdag.
		if bindingIDs[cur] {
			currentSet[cur] = struct{}{}
			continue
		}
		next := supersedesByTarget[cur]
		if len(next) == 0 {
			pendingSet[cur] = struct{}{}
			continue
		}
		for _, n := range next {
			if !visited[n] {
				queue = append(queue, n)
			}
		}
	}

	current := make([]string, 0, len(currentSet))
	for id := range currentSet {
		current = append(current, id)
	}
	sort.Strings(current)

	pendingIDs := make([]string, 0, len(pendingSet))
	for id := range pendingSet {
		pendingIDs = append(pendingIDs, id)
	}
	sort.Strings(pendingIDs)
	pending := make([]string, 0, len(pendingIDs))
	for _, id := range pendingIDs {
		status := "missing"
		if n, ok := nodesByID[id]; ok {
			status = n.Status
		}
		pending = append(pending, fmt.Sprintf("%s [%s]", id, status))
	}
	return current, pending
}

func scanADRFile(path string, re *regexp.Regexp, listOnly bool) ([]lineMatch, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	r := bufio.NewReader(f)
	var matches []lineMatch
	for lineNo := 1; ; lineNo++ {
		raw, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if raw == "" && err == io.EOF {
			break
		}
		line := strings.TrimSuffix(raw, "\n")
		line = strings.TrimSuffix(line, "\r")
		if loc := re.FindStringIndex(line); loc != nil {
			matches = append(matches, lineMatch{
				lineNo:     lineNo,
				text:       line,
				matchStart: loc[0],
			})
			if listOnly {
				return matches, nil
			}
		}
		if err == io.EOF {
			break
		}
	}
	return matches, nil
}

func formatMatchWindow(line string, matchByteStart, maxRunes int) string {
	runes := []rune(line)
	if len(runes) <= maxRunes {
		return line
	}
	matchStart := utf8.RuneCountInString(line[:matchByteStart])
	start := matchStart - maxRunes/2
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
		start = end - maxRunes
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}
