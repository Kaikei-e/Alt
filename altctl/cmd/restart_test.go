package cmd

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/health"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/stack"
	"github.com/stretchr/testify/require"
)

func setupRestartTest(t *testing.T) {
	t.Helper()
	cfg = testConfig(t, []string{"db", "auth", "core", "workers"})
	dryRun = true
	quiet = false
	require.NoError(t, restartCmd.Flags().Set("build", "false"))
	require.NoError(t, restartCmd.Flags().Set("timeout", (5*time.Minute).String()))
	restartCmd.Flags().Lookup("timeout").Changed = false
}

func TestRestart_DefaultStacks(t *testing.T) {
	setupRestartTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"restart", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("restart command failed: %v", err)
	}
}

func TestRestart_SpecificStack(t *testing.T) {
	setupRestartTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"restart", "recap", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("restart recap failed: %v", err)
	}
}

func TestRestart_UnknownStack(t *testing.T) {
	setupRestartTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"restart", "nonexistent", "--dry-run"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected error for unknown stack, got nil")
	}
}

// TestRestart_DryRun_SkipsReadyWait guards against restart hanging in
// --dry-run: since dry-run never actually starts containers, waiting for
// `docker compose ps` to report them Ready would either report everything
// as permanently "missing" or (worse) block for the full Ready-wait
// timeout. restart must short-circuit exactly like `up` does.
func TestRestart_DryRun_SkipsReadyWait(t *testing.T) {
	setupRestartTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"restart", "core", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("restart core --dry-run failed: %v", err)
	}
}

func TestRestart_TimeoutBoundsOnlyReadinessWait_NotPullBuildUp(t *testing.T) {
	setupRestartTest(t)
	dryRun = false
	fake := installFakeComposeClient(t)

	var gotWaitTimeout time.Duration
	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		gotWaitTimeout = timeout
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"restart", "core", "--build", "--timeout", "33s"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("restart core --build --timeout 33s failed: %v", err)
	}

	pullArgv, pullCtx, ok := fake.findCall(" pull ", "--ignore-buildable")
	if !ok {
		t.Fatalf("expected a 'pull --ignore-buildable' invocation, got calls: %v", fake.argvs())
	}
	if _, hasDeadline := pullCtx.Deadline(); hasDeadline {
		t.Errorf("pull invocation (%q) must not have a deadline", pullArgv)
	}

	buildArgv, buildCtx, ok := fake.findCall(" build ")
	if !ok {
		t.Fatalf("expected a 'build' invocation, got calls: %v", fake.argvs())
	}
	if _, hasDeadline := buildCtx.Deadline(); hasDeadline {
		t.Errorf("build invocation (%q) must not have a deadline", buildArgv)
	}

	upArgv, upCtx, ok := fake.findCall(" up ", "-d")
	if !ok {
		t.Fatalf("expected an 'up -d' invocation, got calls: %v", fake.argvs())
	}
	if _, hasDeadline := upCtx.Deadline(); hasDeadline {
		t.Errorf("up invocation (%q) must not have a deadline", upArgv)
	}

	if gotWaitTimeout != 33*time.Second {
		t.Errorf("readiness wait timeout = %v, want 33s", gotWaitTimeout)
	}
}

func TestRestart_UnsetTimeoutUsesMaxStartupTimeout(t *testing.T) {
	setupRestartTest(t)
	dryRun = false
	_ = installFakeComposeClient(t)

	var gotWaitTimeout time.Duration
	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		gotWaitTimeout = timeout
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"restart", "ai"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("restart ai failed: %v", err)
	}

	if gotWaitTimeout != 1200*time.Second {
		t.Errorf("readiness wait timeout = %v, want 1200s (ai stack maxStartupTimeout)", gotWaitTimeout)
	}
}

// composeSubcommands returns the docker compose subcommand of every call.
func composeSubcommands(fake *fakeComposeExecutor) []string {
	known := []string{"pull", "build", "stop", "rm", "up"}
	var out []string
	for _, call := range fake.calls {
		if i := slices.IndexFunc(call, func(arg string) bool { return slices.Contains(known, arg) }); i >= 0 {
			out = append(out, call[i])
		}
	}
	return out
}

func TestRestart_StopsServicesOnlyOnceTheirImagesAreReady(t *testing.T) {
	origWaitFn := pullWaitFunc
	pullWaitFunc = func(context.Context, time.Duration) error { return nil }
	origWait := waitForReadyFunc
	waitForReadyFunc = func(context.Context, *output.Printer, *compose.Client, []string, []*stack.Stack, time.Duration) (*health.Result, error) {
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() {
		pullWaitFunc = origWaitFn
		waitForReadyFunc = origWait
	})

	for _, tc := range []struct {
		fails   string
		want    []string
		wantErr bool
	}{
		{fails: "", want: []string{"pull", "build", "stop", "rm", "up"}},
		{fails: "pull", want: []string{"pull"}, wantErr: true},
		{fails: "build", want: []string{"pull", "build"}, wantErr: true},
	} {
		t.Run("fails="+tc.fails, func(t *testing.T) {
			setupRestartTest(t)
			dryRun = false
			fake := installFakeComposeClient(t)
			fake.runFn = func(_ context.Context, _ string, args []string) error {
				if tc.fails != "" && strings.Contains(strings.Join(args, " "), " "+tc.fails+" ") {
					return errors.New("exit status 1")
				}
				return nil
			}

			rootCmd.SetArgs([]string{"restart", "core", "--build"})
			err := rootCmd.Execute()

			require.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			require.Equal(t, tc.want, slices.Compact(composeSubcommands(fake)))
		})
	}
}
