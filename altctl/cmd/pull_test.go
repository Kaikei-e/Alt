package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/health"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/stack"
)

func installInstantPullWait(t *testing.T) *[]time.Duration {
	t.Helper()
	var waits []time.Duration
	orig := pullWaitFunc
	pullWaitFunc = func(ctx context.Context, d time.Duration) error {
		waits = append(waits, d)
		return ctx.Err()
	}
	t.Cleanup(func() { pullWaitFunc = orig })
	return &waits
}

func resetColorFlagAfterTest(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		_ = rootCmd.PersistentFlags().Set("color", "auto")
	})
}

func countPullCalls(fake *fakeComposeExecutor) int {
	n := 0
	for _, argv := range fake.argvs() {
		if strings.Contains(argv, " pull ") {
			n++
		}
	}
	return n
}

func TestPullImagesWithRetry_FailsTwiceThenSucceeds(t *testing.T) {
	waits := installInstantPullWait(t)

	pullAttempts := 0
	fake := &fakeComposeExecutor{
		runFn: func(ctx context.Context, cmd string, args []string) error {
			pullAttempts++
			if pullAttempts <= 2 {
				return fmt.Errorf("failed to copy: read: network is unreachable (attempt %d)", pullAttempts)
			}
			return nil
		},
	}
	client := compose.NewClientWithExecutor(fake, t.TempDir(), t.TempDir(), logger)
	opts := compose.PullOptions{
		Files:           []string{"compose.yaml"},
		Services:        []string{"alt-backend"},
		IgnoreBuildable: true,
	}

	var pullErr error
	out := captureStdout(t, func() {
		printer := output.NewPrinter(false)
		pullErr = pullImagesWithRetry(t.Context(), printer, client, opts)
	})

	if pullErr != nil {
		t.Fatalf("expected pullImagesWithRetry to succeed on attempt 3, got: %v", pullErr)
	}
	if pullAttempts != 3 {
		t.Errorf("pull calls = %d, want 3", pullAttempts)
	}
	wantWaits := []time.Duration{10 * time.Second, 30 * time.Second}
	if !slices.Equal(*waits, wantWaits) {
		t.Errorf("waits = %v, want %v", *waits, wantWaits)
	}
	if got := strings.Count(out, "[WARN]"); got != 2 {
		t.Errorf("warning count = %d, want 2; output:\n%s", got, out)
	}
	for _, substr := range []string{"network is unreachable (attempt 1)", "network is unreachable (attempt 2)"} {
		if !strings.Contains(out, substr) {
			t.Errorf("expected warning output to contain %q, got:\n%s", substr, out)
		}
	}
}

func TestPullImagesWithRetry_FailsThreeTimesReturnsLastError(t *testing.T) {
	waits := installInstantPullWait(t)

	pullAttempts := 0
	fake := &fakeComposeExecutor{
		runFn: func(ctx context.Context, cmd string, args []string) error {
			pullAttempts++
			return fmt.Errorf("pull failure %d", pullAttempts)
		},
	}
	client := compose.NewClientWithExecutor(fake, t.TempDir(), t.TempDir(), logger)
	opts := compose.PullOptions{
		Files:           []string{"compose.yaml"},
		Services:        []string{"alt-backend"},
		IgnoreBuildable: true,
	}

	var pullErr error
	out := captureStdout(t, func() {
		printer := output.NewPrinter(false)
		pullErr = pullImagesWithRetry(t.Context(), printer, client, opts)
	})

	if pullErr == nil {
		t.Fatal("expected error after 3 failed pull attempts, got nil")
	}
	if !strings.Contains(pullErr.Error(), "pull failure 3") {
		t.Errorf("error = %q, want last failure 'pull failure 3'", pullErr.Error())
	}
	if pullAttempts != 3 {
		t.Errorf("pull calls = %d, want 3", pullAttempts)
	}
	wantWaits := []time.Duration{10 * time.Second, 30 * time.Second}
	if !slices.Equal(*waits, wantWaits) {
		t.Errorf("waits = %v, want %v", *waits, wantWaits)
	}
	if got := strings.Count(out, "[WARN]"); got != 2 {
		t.Errorf("warning count = %d, want 2; output:\n%s", got, out)
	}
}

func TestPullImagesWithRetry_ContextCancelledDuringWaitReturnsPromptly(t *testing.T) {
	waitEntered := make(chan time.Duration, 1)
	origWait := pullWaitFunc
	pullWaitFunc = func(ctx context.Context, d time.Duration) error {
		select {
		case waitEntered <- d:
		default:
		}
		return origWait(ctx, d)
	}
	t.Cleanup(func() { pullWaitFunc = origWait })

	pullAttempts := 0
	fake := &fakeComposeExecutor{
		runFn: func(ctx context.Context, cmd string, args []string) error {
			pullAttempts++
			return errors.New("transient registry timeout")
		},
	}
	client := compose.NewClientWithExecutor(fake, t.TempDir(), t.TempDir(), logger)
	opts := compose.PullOptions{
		Files:           []string{"compose.yaml"},
		Services:        []string{"alt-backend"},
		IgnoreBuildable: true,
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)
	start := time.Now()
	go func() {
		printer := newTestPrinter()
		done <- pullImagesWithRetry(ctx, printer, client, opts)
	}()

	select {
	case d := <-waitEntered:
		if d != 10*time.Second {
			t.Errorf("first retry wait = %v, want 10s", d)
		}
		cancel()
	case err := <-done:
		t.Fatalf("pullImagesWithRetry returned before entering retry wait: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pullImagesWithRetry to enter retry wait")
	}

	var err error
	select {
	case err = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pullImagesWithRetry did not stop promptly after context cancellation")
	}

	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if elapsed >= 2*time.Second {
		t.Errorf("cancellation took %v, want prompt return (< 2s)", elapsed)
	}
	if pullAttempts != 1 {
		t.Errorf("pull calls = %d, want 1", pullAttempts)
	}
}

func TestUp_PullRetriesAndKeepsTimeoutForReadyWaitOnly(t *testing.T) {
	setupUpTest(t)
	resetColorFlagAfterTest(t)
	dryRun = false
	waits := installInstantPullWait(t)
	fake := installFakeComposeClient(t)

	pullAttempts := 0
	fake.runFn = func(ctx context.Context, cmd string, args []string) error {
		if slices.Contains(args, "pull") {
			pullAttempts++
			if pullAttempts <= 2 {
				return fmt.Errorf("read: network is unreachable (%d)", pullAttempts)
			}
		}
		return nil
	}

	var gotWaitTimeout time.Duration
	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		gotWaitTimeout = timeout
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"up", "core", "--timeout", "42s", "--color=never"})
	var execErr error
	out := captureStdout(t, func() {
		execErr = rootCmd.Execute()
	})

	if execErr != nil {
		t.Fatalf("up core failed after transient pull errors: %v", execErr)
	}
	if got := countPullCalls(fake); got != 3 {
		t.Errorf("pull calls = %d, want 3", got)
	}
	wantWaits := []time.Duration{10 * time.Second, 30 * time.Second}
	if !slices.Equal(*waits, wantWaits) {
		t.Errorf("waits = %v, want %v", *waits, wantWaits)
	}
	if got := strings.Count(out, "[WARN] Image pull attempt"); got != 2 {
		t.Errorf("pull warning count = %d, want 2; output:\n%s", got, out)
	}
	for i, argv := range fake.argvs() {
		if strings.Contains(argv, " pull ") {
			if _, hasDeadline := fake.ctxs[i].Deadline(); hasDeadline {
				t.Errorf("pull call %d (%q) must not have a deadline", i, argv)
			}
		}
	}
	if gotWaitTimeout != 42*time.Second {
		t.Errorf("readiness wait timeout = %v, want 42s", gotWaitTimeout)
	}
}

func TestUp_PullExhaustedReturnsExistingErrorPath(t *testing.T) {
	setupUpTest(t)
	resetColorFlagAfterTest(t)
	dryRun = false
	_ = installInstantPullWait(t)
	fake := installFakeComposeClient(t)

	pullAttempts := 0
	fake.runFn = func(ctx context.Context, cmd string, args []string) error {
		if slices.Contains(args, "pull") {
			pullAttempts++
			return fmt.Errorf("registry unavailable (%d)", pullAttempts)
		}
		return nil
	}

	rootCmd.SetArgs([]string{"up", "core", "--color=never"})
	var execErr error
	out := captureStdout(t, func() {
		execErr = rootCmd.Execute()
	})

	if execErr == nil {
		t.Fatal("expected error after 3 failed pulls, got nil")
	}
	if !strings.Contains(execErr.Error(), "registry unavailable (3)") {
		t.Errorf("err = %q, want 'registry unavailable (3)'", execErr.Error())
	}
	if got := countPullCalls(fake); got != 3 {
		t.Errorf("pull calls = %d, want 3", got)
	}
	if !strings.Contains(out, "Failed to pull images:") {
		t.Errorf("expected existing error message 'Failed to pull images:', got:\n%s", out)
	}
	if _, ok := fake.findArgv(" up ", "-d"); ok {
		t.Errorf("expected up -d not to run after pull exhaustion, got calls: %v", fake.argvs())
	}
}

func TestRestart_PullRetriesAndKeepsTimeoutForReadyWaitOnly(t *testing.T) {
	setupRestartTest(t)
	resetColorFlagAfterTest(t)
	dryRun = false
	waits := installInstantPullWait(t)
	fake := installFakeComposeClient(t)

	pullAttempts := 0
	fake.runFn = func(ctx context.Context, cmd string, args []string) error {
		if slices.Contains(args, "pull") {
			pullAttempts++
			if pullAttempts <= 2 {
				return fmt.Errorf("read: network is unreachable (%d)", pullAttempts)
			}
		}
		return nil
	}

	var gotWaitTimeout time.Duration
	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		gotWaitTimeout = timeout
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"restart", "core", "--timeout", "33s", "--color=never"})
	var execErr error
	out := captureStdout(t, func() {
		execErr = rootCmd.Execute()
	})

	if execErr != nil {
		t.Fatalf("restart core failed after transient pull errors: %v", execErr)
	}
	if got := countPullCalls(fake); got != 3 {
		t.Errorf("pull calls = %d, want 3", got)
	}
	wantWaits := []time.Duration{10 * time.Second, 30 * time.Second}
	if !slices.Equal(*waits, wantWaits) {
		t.Errorf("waits = %v, want %v", *waits, wantWaits)
	}
	if got := strings.Count(out, "[WARN] Image pull attempt"); got != 2 {
		t.Errorf("pull warning count = %d, want 2; output:\n%s", got, out)
	}
	for i, argv := range fake.argvs() {
		if strings.Contains(argv, " pull ") {
			if _, hasDeadline := fake.ctxs[i].Deadline(); hasDeadline {
				t.Errorf("pull call %d (%q) must not have a deadline", i, argv)
			}
		}
	}
	if gotWaitTimeout != 33*time.Second {
		t.Errorf("readiness wait timeout = %v, want 33s", gotWaitTimeout)
	}
}

func TestRestart_PullExhaustedReturnsExistingErrorPath(t *testing.T) {
	setupRestartTest(t)
	resetColorFlagAfterTest(t)
	dryRun = false
	_ = installInstantPullWait(t)
	fake := installFakeComposeClient(t)

	pullAttempts := 0
	fake.runFn = func(ctx context.Context, cmd string, args []string) error {
		if slices.Contains(args, "pull") {
			pullAttempts++
			return fmt.Errorf("registry unavailable (%d)", pullAttempts)
		}
		return nil
	}

	rootCmd.SetArgs([]string{"restart", "core", "--color=never"})
	var execErr error
	out := captureStdout(t, func() {
		execErr = rootCmd.Execute()
	})

	if execErr == nil {
		t.Fatal("expected error after 3 failed pulls, got nil")
	}
	if !strings.Contains(execErr.Error(), "registry unavailable (3)") {
		t.Errorf("err = %q, want 'registry unavailable (3)'", execErr.Error())
	}
	if got := countPullCalls(fake); got != 3 {
		t.Errorf("pull calls = %d, want 3", got)
	}
	if !strings.Contains(out, "Failed to pull images:") {
		t.Errorf("expected existing error message 'Failed to pull images:', got:\n%s", out)
	}
	if _, ok := fake.findArgv(" up ", "-d"); ok {
		t.Errorf("expected up -d not to run after pull exhaustion, got calls: %v", fake.argvs())
	}
}
