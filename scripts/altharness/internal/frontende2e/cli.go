package frontende2e

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Run is the CLI entry point for `alt-harness frontend-e2e <doctor|resolve|verify|run>`.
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
	if len(args) == 0 {
		printUsage(stderr)
		return ExitUsage
	}
	switch args[0] {
	case "doctor":
		return runDoctorCLI(ctx, args[1:], stdout, stderr)
	case "resolve":
		return runResolveCLI(ctx, args[1:], stdout, stderr)
	case "verify":
		return runVerifyCLI(ctx, args[1:], stdout, stderr)
	case "run":
		return runExecCLI(ctx, args[1:], stdout, stderr)
	case "-h", "--help", "help":
		printUsage(stdout)
		return ExitOK
	default:
		_, _ = fmt.Fprintf(stderr, "ERROR: unknown frontend-e2e subcommand %q\n", args[0])
		printUsage(stderr)
		return ExitUsage
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: alt-harness frontend-e2e <doctor|resolve|verify|run> [flags]")
	_, _ = fmt.Fprintln(w, "  doctor  [--repo-root DIR] [--format text|json]")
	_, _ = fmt.Fprintln(w, "  resolve [--repo-root DIR] [--staged] [--files p1,p2] [--format text|json]")
	_, _ = fmt.Fprintln(w, "  verify  [--repo-root DIR] [--staged] [--include-unstaged] [--format text|json]")
	_, _ = fmt.Fprintln(w, "  run     [--repo-root DIR] [--staged] [--specs s1,s2] [--dry-run] [--format text|json]")
}

func runDoctorCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("frontend-e2e doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoFlag := fs.String("repo-root", "", "repository root")
	formatFlag := fs.String("format", "text", "text|json")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitUsage
	}
	if *formatFlag != "text" && *formatFlag != "json" {
		_, _ = fmt.Fprintf(stderr, "ERROR: invalid --format %q\n", *formatFlag)
		return ExitUsage
	}
	root, err := resolveRoot(ctx, *repoFlag)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}
	rep := RunDoctor(root)
	if *formatFlag == "json" {
		if err := writeJSON(stdout, rep); err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
	} else {
		status := "OK"
		if !rep.OK {
			status = "FAILED"
		}
		_, _ = fmt.Fprintf(stdout, "frontend-e2e doctor: %s (specs=%d, rules=%d)\n", status, rep.SpecCount, rep.RuleCount)
		for _, c := range rep.Checks {
			mark := "PASS"
			if !c.OK {
				mark = "FAIL"
			}
			_, _ = fmt.Fprintf(stdout, "  [%s] %s: %s\n", mark, c.Name, c.Detail)
		}
	}
	if !rep.OK {
		return ExitFail
	}
	return ExitOK
}

func runResolveCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("frontend-e2e resolve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoFlag := fs.String("repo-root", "", "repository root")
	stagedFlag := fs.Bool("staged", false, "resolve staged files only")
	filesFlag := fs.String("files", "", "comma-separated repo-relative changed files")
	formatFlag := fs.String("format", "text", "text|json")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitUsage
	}
	if *formatFlag != "text" && *formatFlag != "json" {
		_, _ = fmt.Fprintf(stderr, "ERROR: invalid --format %q\n", *formatFlag)
		return ExitUsage
	}
	root, err := resolveRoot(ctx, *repoFlag)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}
	changed := splitCSV(*filesFlag)
	if len(changed) == 0 {
		changed, err = listCurrentFiles(ctx, root, *stagedFlag)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
	}
	res, err := ResolveImpact(root, changed)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}
	if *formatFlag == "json" {
		if err := writeJSON(stdout, res); err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
		return ExitOK
	}
	_, _ = fmt.Fprintf(stdout, "frontend-e2e resolve: relevant=%d specs=%d projects=%s fallback=%v\n",
		len(res.RelevantFiles), len(res.Specs), strings.Join(res.Projects, ","), res.UsedFallback)
	for _, s := range res.Specs {
		_, _ = fmt.Fprintf(stdout, "  - %s\n", s)
	}
	return ExitOK
}

func runVerifyCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("frontend-e2e verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoFlag := fs.String("repo-root", "", "repository root")
	stagedFlag := fs.Bool("staged", false, "verify staged files only")
	includeUnstagedFlag := fs.Bool("include-unstaged", false, "verify staged plus dirty working tree files")
	formatFlag := fs.String("format", "text", "text|json")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitUsage
	}
	if *formatFlag != "text" && *formatFlag != "json" {
		_, _ = fmt.Fprintf(stderr, "ERROR: invalid --format %q\n", *formatFlag)
		return ExitUsage
	}
	root, err := resolveRoot(ctx, *repoFlag)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}
	includeUnstaged := !*stagedFlag || *includeUnstagedFlag
	vr := VerifyGitCommitGate(ctx, root, includeUnstaged)
	if *formatFlag == "json" {
		if err := writeJSON(stdout, vr); err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
	} else if vr.OK {
		_, _ = fmt.Fprintf(stdout, "OK: %s\n", vr.Reason)
	} else {
		_, _ = fmt.Fprint(stderr, FormatGateBlockMessage(vr))
	}
	if !vr.OK {
		return ExitFail
	}
	return ExitOK
}

func runExecCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("frontend-e2e run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoFlag := fs.String("repo-root", "", "repository root")
	stagedFlag := fs.Bool("staged", false, "resolve and hash staged files only")
	specsFlag := fs.String("specs", "", "comma-separated explicit Playwright spec paths")
	dryRunFlag := fs.Bool("dry-run", false, "resolve and print Playwright command without executing")
	formatFlag := fs.String("format", "text", "text|json")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitUsage
	}
	if *formatFlag != "text" && *formatFlag != "json" {
		_, _ = fmt.Fprintf(stderr, "ERROR: invalid --format %q\n", *formatFlag)
		return ExitUsage
	}
	root, err := resolveRoot(ctx, *repoFlag)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}
	res := Execute(ctx, RunOptions{
		RepoRoot:      root,
		StagedOnly:    *stagedFlag,
		ExplicitSpecs: splitCSV(*specsFlag),
		DryRun:        *dryRunFlag,
	})
	if *formatFlag == "json" {
		if err := writeJSON(stdout, res); err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
	} else {
		if res.OK {
			_, _ = fmt.Fprintf(stdout, "frontend-e2e run: OK (%d spec(s), %dms)\n", len(res.Specs), res.DurationMS)
			if res.Command != "" {
				_, _ = fmt.Fprintf(stdout, "  cmd: %s\n", res.Command)
			}
			if res.ReceiptPath != "" {
				_, _ = fmt.Fprintf(stdout, "  receipt: %s\n", res.ReceiptPath)
			}
		} else {
			_, _ = fmt.Fprintf(stderr, "frontend-e2e run: FAILED (%s)\n", res.Error)
			if strings.TrimSpace(res.Output) != "" {
				_, _ = fmt.Fprintln(stderr, res.Output)
			}
		}
	}
	if !res.OK {
		return ExitFail
	}
	return ExitOK
}

func resolveRoot(ctx context.Context, explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	if wd, err := os.Getwd(); err == nil {
		cur := wd
		for {
			if st, serr := os.Stat(filepath.Join(cur, "scripts", "altharness", "go.mod")); serr == nil && !st.IsDir() {
				return cur, nil
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	if gitBin, err := exec.LookPath("git"); err == nil {
		if out, gerr := exec.CommandContext(ctx, gitBin, "rev-parse", "--show-toplevel").Output(); gerr == nil {
			if top := strings.TrimSpace(string(out)); top != "" {
				return top, nil
			}
		}
	}
	return "", fmt.Errorf("could not determine repository root; pass --repo-root")
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
