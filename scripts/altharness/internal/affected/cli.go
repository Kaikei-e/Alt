package affected

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"alt/scripts/altharness/internal/lint"
)

func init() {
	lint.RegisterAffectedDoctor(runDoctorInProcess)
}

func runDoctorInProcess(ctx context.Context, repo string, stdout, stderr io.Writer) int {
	rep := RunDoctor(ctx, repo)
	_, _ = io.WriteString(stdout, formatDoctorText(rep))
	if !rep.OK {
		return ExitFail
	}
	return ExitOK
}

// Run is the CLI entry point for `alt-harness affected`.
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
	if len(args) > 0 {
		switch args[0] {
		case "doctor":
			return runDoctorCLI(ctx, args[1:], stdout, stderr)
		case "-h", "--help", "help":
			printUsage(stdout)
			return ExitOK
		}
	}
	return runAffectedCLI(ctx, args, stdout, stderr)
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: alt-harness affected [--base REV] [--format text|json] [--run] [--repo-root DIR]")
	_, _ = fmt.Fprintln(w, "       alt-harness affected doctor [--repo-root DIR] [--format text|json]")
}

func runDoctorCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("affected doctor", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	repoFlag := fs.String("repo-root", "", "repository root")
	formatFlag := fs.String("format", "text", "text|json")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitBlocked
	}
	if *formatFlag != "text" && *formatFlag != "json" {
		_, _ = fmt.Fprintf(stderr, "ERROR: invalid --format %q (expected text or json)\n", *formatFlag)
		return ExitBlocked
	}
	root, err := resolveRepoRoot(ctx, *repoFlag)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}
	rep := RunDoctor(ctx, root)
	if *formatFlag == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
	} else {
		_, _ = io.WriteString(stdout, formatDoctorText(rep))
	}
	if !rep.OK {
		return ExitFail
	}
	return ExitOK
}

func runAffectedCLI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("affected", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	baseFlag := fs.String("base", "", "base git ref")
	formatFlag := fs.String("format", "text", "text|json")
	runFlag := fs.Bool("run", false, "run ./scripts/lint/run.sh for each resolved target")
	repoFlag := fs.String("repo-root", "", "repository root")
	if err := fs.Parse(args); err != nil {
		if strings.Contains(err.Error(), "help requested") {
			printUsage(stdout)
			return ExitOK
		}
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		printUsage(stderr)
		return ExitBlocked
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "ERROR: unexpected argument %q\n", fs.Arg(0))
		printUsage(stderr)
		return ExitBlocked
	}
	if *formatFlag != "text" && *formatFlag != "json" {
		_, _ = fmt.Fprintf(stderr, "ERROR: invalid --format %q (expected text or json)\n", *formatFlag)
		return ExitBlocked
	}

	root, err := resolveRepoRoot(ctx, *repoFlag)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "BLOCKED: %v\n", err)
		return ExitBlocked
	}

	baseRef, mergeBase, err := ResolveBase(ctx, root, *baseFlag)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return ExitBlocked
	}

	changed, err := ChangedFiles(ctx, root, mergeBase)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err.Error())
		return ExitBlocked
	}

	allTargets, err := lint.ListTargets(root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}

	manifest, err := LoadManifest(root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}

	targets, err := ResolvePaths(root, manifest, allTargets, changed)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return ExitFail
	}

	res := ResolveResult{
		Base:         baseRef,
		MergeBase:    mergeBase,
		ChangedFiles: changed,
		Targets:      targets,
	}

	if *runFlag {
		return ExecuteAffected(ctx, root, res, stdout, stderr)
	}

	if *formatFlag == "json" {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res); err != nil {
			_, _ = fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return ExitFail
		}
		return ExitOK
	}

	for _, t := range targets {
		_, _ = fmt.Fprintln(stdout, t)
	}
	return ExitOK
}
