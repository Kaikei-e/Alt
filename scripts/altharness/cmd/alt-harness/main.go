package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"alt/scripts/altharness/internal/adrsearch"
	"alt/scripts/altharness/internal/affected"
	"alt/scripts/altharness/internal/canary"
	"alt/scripts/altharness/internal/codegen"
	"alt/scripts/altharness/internal/commentcheck"
	"alt/scripts/altharness/internal/corpus"
	"alt/scripts/altharness/internal/flakyhunt"
	"alt/scripts/altharness/internal/frontende2e"
	"alt/scripts/altharness/internal/generated"
	"alt/scripts/altharness/internal/guards"
	"alt/scripts/altharness/internal/hygiene"
	"alt/scripts/altharness/internal/lang"
	"alt/scripts/altharness/internal/ledgers"
	"alt/scripts/altharness/internal/lint"
	"alt/scripts/altharness/internal/loopcorrect"
	"alt/scripts/altharness/internal/loopeval"
	"alt/scripts/altharness/internal/loopreview"
	"alt/scripts/altharness/internal/meta"
	"alt/scripts/altharness/internal/packet"
	"alt/scripts/altharness/internal/pki"
	"alt/scripts/altharness/internal/preflight"
	"alt/scripts/altharness/internal/pytestrand"
	"alt/scripts/altharness/internal/pyver"
	"alt/scripts/altharness/internal/ratchet"
	"alt/scripts/altharness/internal/screener"
	"alt/scripts/altharness/internal/selfcheck"
	"alt/scripts/altharness/internal/suppress"
	"alt/scripts/altharness/internal/verifyclaims"
	"alt/scripts/altharness/internal/verifydiff"
	"alt/scripts/altharness/internal/verifygolden"
	"alt/scripts/altharness/internal/verifylive"
	"alt/scripts/altharness/internal/workflow"
)

func init() {
	guards.PreflightRunner = preflight.Run
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: alt-harness <command> [args]")
		return 2
	}
	switch args[0] {
	case "lint":
		repo, err := resolveRepoRoot()
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		if err := os.Chdir(repo); err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		return lint.Run(ctx, repo, args[1:], stdout, stderr)
	case "lang":
		return runLang(ctx, args[1:], stdout, stderr)
	case "layers":
		return lang.RunLayersWithStdin(ctx, args[1:], stdin, stdout, stderr)
	case "host-final":
		return lang.RunHostFinal(ctx, args[1:], stdout, stderr)
	case "link-naming":
		return lang.RunLinkNaming(ctx, args[1:], stdout, stderr)
	case "sync-go":
		return codegen.Run(ctx, args[1:], stdout, stderr)
	case "pki":
		return pki.Run(ctx, args[1:], stdout, stderr)
	case "pyver":
		return pyver.Run(ctx, args[1:], stdout, stderr)
	case "workflow":
		return workflow.Run(ctx, args[1:], stdout, stderr)
	case "hygiene":
		return hygiene.Run(ctx, args[1:], stdout, stderr)
	case "ratchet":
		return ratchet.Run(ctx, args[1:], stdout, stderr)
	case "suppressions":
		return suppress.RunCheck(ctx, args[1:], stdout, stderr)
	case "suppression-diff":
		return suppress.RunDiff(ctx, args[1:], stdout, stderr)
	case "generated":
		return generated.Run(ctx, args[1:], stdout, stderr)
	case "screener":
		return screener.Run(ctx, args[1:], stdout, stderr)
	case "packet":
		return packet.Run(ctx, args[1:], stdout, stderr)
	case "corpus":
		return corpus.Run(ctx, args[1:], stdout, stderr)
	case "selfcheck":
		return selfcheck.Run(ctx, args[1:], stdout, stderr)
	case "canary":
		return canary.RunAudit(ctx, args[1:], stdout, stderr)
	case "entrypoint-canary":
		return canary.RunEntrypoint(ctx, args[1:], stdout, stderr)
	case "postmortem":
		return ledgers.RunPostmortem(ctx, args[1:], stdout, stderr)
	case "migration-gate":
		return ledgers.RunMigration(ctx, args[1:], stdout, stderr)
	case "adr-gate":
		return ledgers.RunAdr(ctx, args[1:], stdout, stderr)
	case "guard-exec":
		return guards.RunExec(ctx, args[1:], stdin, stdout, stderr)
	case "guard-scope":
		return guards.RunScope(ctx, args[1:], stdin, stdout, stderr)
	case "guard-ops":
		return guards.RunOps(ctx, args[1:], stdin, stdout, stderr)
	case "guard-protected":
		return guards.RunProtected(ctx, args[1:], stdin, stdout, stderr)
	case "guard-event-time":
		return guards.RunEventTime(ctx, args[1:], stdin, stdout, stderr)
	case "guard-adr-read":
		return guards.RunAdrRead(ctx, args[1:], stdin, stdout, stderr)
	case "harness-run":
		return guards.RunHarness(ctx, args[1:], stdin, stdout, stderr)
	case "agy-hook":
		return guards.RunAgyHook(ctx, args[1:], stdin, stdout, stderr)
	case "lint-changed":
		return guards.RunLintChangedWithStdin(ctx, args[1:], stdin, stdout, stderr)
	case "comment-check":
		return commentcheck.Run(ctx, args[1:], stdout, stderr)
	case "preflight":
		return preflight.Run(ctx, args[1:], stdin, stdout, stderr)
	case "pytest-rand":
		return pytestrand.Run(ctx, args[1:], stdout, stderr)
	case "verify-claims":
		return verifyclaims.Run(ctx, args[1:], stdout, stderr)
	case "verify-diff":
		return verifydiff.Run(ctx, args[1:], stdout, stderr)
	case "verify-golden":
		return verifygolden.Run(ctx, args[1:], stdout, stderr)
	case "verify-live":
		return verifylive.Run(ctx, args[1:], stdout, stderr)
	case "frontend-e2e":
		return frontende2e.Run(ctx, args[1:], stdout, stderr)
	case "flaky-hunt":
		return flakyhunt.Run(ctx, args[1:], stdout, stderr)
	case "loop-review":
		return loopreview.Run(ctx, args[1:], stdout, stderr)
	case "loop-eval":
		return loopeval.Run(ctx, args[1:], stdout, stderr)
	case "loop-correct":
		return loopcorrect.Run(ctx, args[1:], stdout, stderr)
	case "affected":
		return affected.Run(ctx, args[1:], stdout, stderr)
	case "adr-search":
		return adrsearch.Run(ctx, args[1:], stdout, stderr)
	case "adr-show":
		return adrsearch.RunShow(ctx, args[1:], stdout, stderr)
	case "gate":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: alt-harness gate <repo|harness|both>")
			return 2
		}
		repo, err := resolveRepoRoot()
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		if err := os.Chdir(repo); err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		steps, err := meta.Catalog(ctx, repo, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 2
		}
		code, err := meta.Run(ctx, steps, meta.Options{Repo: repo, Stdout: stdout, Stderr: stderr, Timeout: 15 * time.Minute})
		if err != nil {
			fmt.Fprintln(stderr, err.Error())
			return 1
		}
		return code
	case "help", "-h", "--help":
		_, _ = fmt.Fprintln(stdout, "alt-harness commands: lint lang layers host-final link-naming sync-go pki pyver workflow hygiene ratchet suppressions suppression-diff generated screener packet corpus selfcheck canary entrypoint-canary postmortem migration-gate adr-gate guard-exec guard-scope guard-ops guard-protected guard-event-time guard-adr-read harness-run agy-hook lint-changed comment-check preflight pytest-rand verify-claims verify-diff verify-golden verify-live frontend-e2e flaky-hunt loop-review loop-eval loop-correct affected adr-search adr-show gate")
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", args[0])
		return 2
	}
}

func runLang(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: alt-harness lang <go|python|rust|deno|frontend|adr|proto|compose|observability|apparmor|e2e|pact|registry|tauto|tla> [args]")
		return 2
	}
	rest := args[1:]
	switch args[0] {
	case "go":
		return lang.RunGo(ctx, rest, stdout, stderr)
	case "python":
		return lang.RunPython(ctx, rest, stdout, stderr)
	case "rust":
		return lang.RunRust(ctx, rest, stdout, stderr)
	case "deno":
		return lang.RunDeno(ctx, rest, stdout, stderr)
	case "frontend":
		return lang.RunFrontend(ctx, rest, stdout, stderr)
	case "adr":
		return lang.RunAdr(ctx, rest, stdout, stderr)
	case "proto":
		return lang.RunProto(ctx, rest, stdout, stderr)
	case "compose":
		return lang.RunCompose(ctx, rest, stdout, stderr)
	case "observability":
		return lang.RunObservability(ctx, rest, stdout, stderr)
	case "apparmor":
		return lang.RunApparmor(ctx, rest, stdout, stderr)
	case "e2e":
		return lang.RunE2E(ctx, rest, stdout, stderr)
	case "pact":
		return lang.RunPact(ctx, rest, stdout, stderr)
	case "registry":
		return lang.RunRegistry(ctx, rest, stdout, stderr)
	case "tauto":
		return lang.RunTauto(ctx, rest, stdout, stderr)
	case "tla":
		return lang.RunTla(ctx, rest, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown language runner %q\n", args[0])
		return 2
	}
}

func resolveRepoRoot() (string, error) {
	isReg := func(path string) bool {
		st, err := os.Stat(path)
		return err == nil && !st.IsDir()
	}
	hasRepoMarker := func(dir string) bool {
		return isReg(filepath.Join(dir, "scripts", "lint", "run.sh")) ||
			isReg(filepath.Join(dir, "scripts", "altharness", "alt-harness"))
	}
	walkUp := func(start string) string {
		dir := start
		for {
			if hasRepoMarker(dir) {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return ""
			}
			dir = parent
		}
	}
	wd, err := os.Getwd()
	if err == nil {
		if found := walkUp(wd); found != "" {
			return found, nil
		}
		if out, gerr := exec.Command("git", "rev-parse", "--show-toplevel").Output(); gerr == nil {
			top := strings.TrimSpace(string(out))
			if top != "" && hasRepoMarker(top) {
				return top, nil
			}
		}
	}
	if exe, eerr := os.Executable(); eerr == nil {
		if found := walkUp(filepath.Dir(exe)); found != "" {
			return found, nil
		}
		if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
			if found := walkUp(filepath.Dir(resolved)); found != "" {
				return found, nil
			}
		}
	}
	if err != nil {
		return "", err
	}
	return wd, nil
}
