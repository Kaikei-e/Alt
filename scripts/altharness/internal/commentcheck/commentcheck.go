package commentcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

const usageText = "usage: alt-harness comment-check [--base <rev>] [--format text|json] [--repo-root <dir>]"

// Violation represents a run of 2 or more consecutive added comment-only lines.
type Violation struct {
	Path    string `json:"path"`
	Line    int    `json:"line"`
	Count   int    `json:"count"`
	Message string `json:"message"`
}

// Report is the structured JSON output of comment-check.
type Report struct {
	Status     string      `json:"status"`
	Base       string      `json:"base,omitempty"`
	MergeBase  string      `json:"merge_base,omitempty"`
	Violations []Violation `json:"violations"`
	Error      string      `json:"error,omitempty"`
}

type cliOptions struct {
	base     string
	format   string
	repoRoot string
	help     bool
}

// Run executes `alt-harness comment-check`.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if ctx == nil {
		ctx = context.Background()
	}

	opts, errMsg := parseArgs(args)
	if errMsg != "" {
		_, _ = fmt.Fprintf(stderr, "%s\n%s\n", errMsg, usageText)
		return 2
	}
	if opts.help {
		_, _ = fmt.Fprintln(stdout, usageText)
		return 0
	}

	repo, err := resolveRepoRoot(ctx, opts.repoRoot)
	if err != nil {
		return emitBlocked(opts.format, stdout, stderr, err.Error())
	}

	baseLabel, mergeBase, err := resolveBase(ctx, repo, opts.base)
	if err != nil {
		return emitBlocked(opts.format, stdout, stderr, err.Error())
	}

	addedByFile, err := collectAddedLines(ctx, repo, mergeBase)
	if err != nil {
		return emitBlocked(opts.format, stdout, stderr, err.Error())
	}

	violations := checkAddedFiles(repo, addedByFile)
	sort.Slice(violations, func(i, j int) bool {
		if violations[i].Path != violations[j].Path {
			return violations[i].Path < violations[j].Path
		}
		return violations[i].Line < violations[j].Line
	})

	if opts.format == "json" {
		status := "ok"
		if len(violations) > 0 {
			status = "fail"
		}
		rep := Report{
			Status:     status,
			Base:       baseLabel,
			MergeBase:  mergeBase,
			Violations: violations,
		}
		if rep.Violations == nil {
			rep.Violations = []Violation{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		if len(violations) > 0 {
			return 1
		}
		return 0
	}

	if len(violations) > 0 {
		for _, v := range violations {
			_, _ = fmt.Fprintln(stdout, v.Message)
		}
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "OK: comment-check clean (base=%s)\n", shortSHA(mergeBase))
	return 0
}

func emitBlocked(format string, stdout, stderr io.Writer, reason string) int {
	msg := "BLOCKED: " + reason
	_, _ = fmt.Fprintln(stderr, msg)
	if format == "json" {
		rep := Report{
			Status:     "blocked",
			Violations: []Violation{},
			Error:      msg,
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	}
	return 2
}

func parseArgs(args []string) (cliOptions, string) {
	opts := cliOptions{format: "text"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			opts.help = true
		case arg == "--base":
			if i+1 >= len(args) {
				return opts, "error: --base requires a value"
			}
			i++
			opts.base = args[i]
		case strings.HasPrefix(arg, "--base="):
			opts.base = strings.TrimPrefix(arg, "--base=")
		case arg == "--format":
			if i+1 >= len(args) {
				return opts, "error: --format requires a value"
			}
			i++
			opts.format = args[i]
		case strings.HasPrefix(arg, "--format="):
			opts.format = strings.TrimPrefix(arg, "--format=")
		case arg == "--repo-root":
			if i+1 >= len(args) {
				return opts, "error: --repo-root requires a value"
			}
			i++
			opts.repoRoot = args[i]
		case strings.HasPrefix(arg, "--repo-root="):
			opts.repoRoot = strings.TrimPrefix(arg, "--repo-root=")
		default:
			return opts, fmt.Sprintf("error: unrecognized argument %q", arg)
		}
	}
	if !opts.help && opts.format != "text" && opts.format != "json" {
		return opts, fmt.Sprintf("error: invalid --format %q (expected text or json)", opts.format)
	}
	return opts, ""
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
