package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/fsperm"
	"github.com/alt-project/altctl/internal/health"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/stack"
	"github.com/stretchr/testify/require"
)

func setupUpTest(t *testing.T) {
	t.Helper()
	cfg = testConfig(t, []string{"db", "auth", "core", "workers"})
	dryRun = true
	quiet = false
	// Reset flags that persist between test runs
	require.NoError(t, upCmd.Flags().Set("all", "false"))
	require.NoError(t, upCmd.Flags().Set("no-deps", "false"))
	require.NoError(t, upCmd.Flags().Set("build", "false"))
	require.NoError(t, upCmd.Flags().Set("remove-orphans", "false"))
	require.NoError(t, upCmd.Flags().Set("progress", "auto"))
	require.NoError(t, upCmd.Flags().Set("detach", "false"))
	require.NoError(t, upCmd.Flags().Set("timeout", (5*time.Minute).String()))
	upCmd.Flags().Lookup("timeout").Changed = false
	upCmd.Flags().Lookup("progress").Changed = false
}

func TestUp_DefaultStacks(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up command failed: %v", err)
	}
}

func TestUp_SpecificStack(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "recap", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up recap failed: %v", err)
	}
}

func TestUp_UnknownStack(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "nonexistent", "--dry-run"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected error for unknown stack, got nil")
	}
}

func TestUp_NoDeps(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "core", "--no-deps", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up --no-deps failed: %v", err)
	}
}

func TestUp_All(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "--all", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up --all failed: %v", err)
	}
}

func TestUp_UnknownStack_NoDeps(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "nonexistent", "--no-deps", "--dry-run"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected error for unknown stack with --no-deps, got nil")
	}
}

func TestUp_DryRunDoesNotFail(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "ai", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up ai --dry-run failed: %v", err)
	}
}

// --- classifyServices / buildPartialStartupError tests ---

func workersStack() *stack.Stack {
	return &stack.Stack{
		Name:     "workers",
		Services: []string{"auth-token-manager", "search-indexer", "tag-generator"},
	}
}

func TestDiagnosePartialStartup_SomeServicesMissing(t *testing.T) {
	stacks := []*stack.Stack{workersStack()}
	// Realistic `docker compose ps` shape: Name is the container name,
	// Service is the compose service name classifyServices must key on.
	statuses := []compose.ServiceStatus{
		{Name: "alt-tag-generator-1", Service: "tag-generator", State: "running"},
		{Name: "alt-auth-token-manager-1", Service: "auth-token-manager", State: "running"},
	}

	diag := classifyServices(stacks, statuses)

	if !slices.Equal(diag.running, []string{"auth-token-manager", "tag-generator"}) {
		t.Errorf("running: got %v, want [auth-token-manager tag-generator]", diag.running)
	}
	if !slices.Equal(diag.missing, []string{"search-indexer"}) {
		t.Errorf("missing: got %v, want [search-indexer]", diag.missing)
	}
	if len(diag.unhealthy) != 0 {
		t.Errorf("unhealthy: got %v, want []", diag.unhealthy)
	}

	cliErr := buildPartialStartupError(diag, fmt.Errorf("exit status 1"))
	if !strings.Contains(cliErr.Summary, "2 of 3") {
		t.Errorf("summary %q should contain '2 of 3'", cliErr.Summary)
	}
	if cliErr.ExitCode != output.ExitComposeError {
		t.Errorf("exit code: got %d, want %d", cliErr.ExitCode, output.ExitComposeError)
	}
	if !strings.Contains(cliErr.Suggestion, "--build") {
		t.Errorf("suggestion %q should contain '--build'", cliErr.Suggestion)
	}
	if !strings.Contains(cliErr.Suggestion, "workers") {
		t.Errorf("suggestion %q should contain 'workers'", cliErr.Suggestion)
	}
}

func TestDiagnosePartialStartup_AllServicesRunning(t *testing.T) {
	stacks := []*stack.Stack{workersStack()}
	statuses := []compose.ServiceStatus{
		{Name: "alt-auth-token-manager-1", Service: "auth-token-manager", State: "running"},
		{Name: "alt-search-indexer-1", Service: "search-indexer", State: "running"},
		{Name: "alt-tag-generator-1", Service: "tag-generator", State: "running"},
	}

	diag := classifyServices(stacks, statuses)

	if len(diag.running) != 3 {
		t.Errorf("running: got %d, want 3", len(diag.running))
	}
	if len(diag.missing) != 0 {
		t.Errorf("missing: got %v, want []", diag.missing)
	}

	cliErr := buildPartialStartupError(diag, fmt.Errorf("exit status 1"))
	if !strings.Contains(cliErr.Summary, "3 of 3") {
		t.Errorf("summary %q should contain '3 of 3'", cliErr.Summary)
	}
	// No --build suggestion when nothing is missing
	if strings.Contains(cliErr.Suggestion, "--build") {
		t.Errorf("suggestion %q should not contain '--build' when all running", cliErr.Suggestion)
	}
}

func TestDiagnosePartialStartup_NoServicesRunning(t *testing.T) {
	stacks := []*stack.Stack{workersStack()}
	var statuses []compose.ServiceStatus

	diag := classifyServices(stacks, statuses)

	if len(diag.running) != 0 {
		t.Errorf("running: got %d, want 0", len(diag.running))
	}
	if len(diag.missing) != 3 {
		t.Errorf("missing: got %d, want 3", len(diag.missing))
	}

	cliErr := buildPartialStartupError(diag, fmt.Errorf("exit status 1"))
	if !strings.Contains(cliErr.Summary, "0 of 3") {
		t.Errorf("summary %q should contain '0 of 3'", cliErr.Summary)
	}
}

func TestDiagnosePartialStartup_UnhealthyService(t *testing.T) {
	stacks := []*stack.Stack{workersStack()}
	statuses := []compose.ServiceStatus{
		{Name: "alt-auth-token-manager-1", Service: "auth-token-manager", State: "running"},
		{Name: "alt-search-indexer-1", Service: "search-indexer", State: "running", Health: "unhealthy"},
		{Name: "alt-tag-generator-1", Service: "tag-generator", State: "running"},
	}

	diag := classifyServices(stacks, statuses)

	if !slices.Equal(diag.unhealthy, []string{"search-indexer"}) {
		t.Errorf("unhealthy: got %v, want [search-indexer]", diag.unhealthy)
	}
	if !slices.Equal(diag.running, []string{"auth-token-manager", "tag-generator"}) {
		t.Errorf("running: got %v, want [auth-token-manager tag-generator]", diag.running)
	}
	if len(diag.missing) != 0 {
		t.Errorf("missing: got %v, want []", diag.missing)
	}
}

func TestDiagnosePartialStartup_EmptyStacks(t *testing.T) {
	stacks := []*stack.Stack{
		{Name: "base", Services: []string{}},
	}
	var statuses []compose.ServiceStatus

	diag := classifyServices(stacks, statuses)

	if len(diag.expected) != 0 {
		t.Errorf("expected: got %d, want 0", len(diag.expected))
	}
	if len(diag.running) != 0 {
		t.Errorf("running: got %d, want 0", len(diag.running))
	}
	if len(diag.missing) != 0 {
		t.Errorf("missing: got %d, want 0", len(diag.missing))
	}

	cliErr := buildPartialStartupError(diag, fmt.Errorf("exit status 1"))
	if cliErr != nil {
		t.Errorf("expected nil CLIError for empty stacks, got %v", cliErr)
	}
}

// --- Ready-wait wiring: --detach default, timeout selection, failure diagnostics ---

func TestUp_DetachFlag_DefaultsToFalse(t *testing.T) {
	setupUpTest(t)

	f := upCmd.Flags().Lookup("detach")
	if f == nil {
		t.Fatal("expected --detach flag to exist")
	}
	if f.DefValue != "false" {
		t.Errorf("--detach default = %q, want %q (up must wait for Ready by default; --detach opts back into fire-and-forget)", f.DefValue, "false")
	}
}

func TestUp_DetachFlag_SkipsReadyWaitInDryRun(t *testing.T) {
	setupUpTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"up", "core", "--detach", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up --detach failed: %v", err)
	}
}

func TestMaxStartupTimeout_UsesLargestStackTimeout(t *testing.T) {
	stacks := []*stack.Stack{
		{Name: "core", Timeout: 30 * time.Second},
		{Name: "ai", Timeout: 1200 * time.Second},
		{Name: "recap", Timeout: 1200 * time.Second},
	}
	got := maxStartupTimeout(stacks)
	if got != 1200*time.Second {
		t.Errorf("maxStartupTimeout = %v, want 1200s", got)
	}
}

func TestMaxStartupTimeout_FloorsAtFiveMinutesWhenUnset(t *testing.T) {
	stacks := []*stack.Stack{
		{Name: "core"}, // Timeout unset -> GetTimeout() default is 5m
	}
	got := maxStartupTimeout(stacks)
	if got != 5*time.Minute {
		t.Errorf("maxStartupTimeout = %v, want 5m floor", got)
	}
}

func TestMaxStartupTimeout_EmptyStacks(t *testing.T) {
	got := maxStartupTimeout(nil)
	if got != 5*time.Minute {
		t.Errorf("maxStartupTimeout(nil) = %v, want 5m floor", got)
	}
}

func readyState(service, stackName string) health.State {
	return health.State{Service: service, Stack: stackName, Ready: true, Reason: "running"}
}

func notReadyState(service, stackName, reason string) health.State {
	return health.State{Service: service, Stack: stackName, Ready: false, Reason: reason}
}

func TestDiagnosticFromStates_ClassifiesByReadyAndReason(t *testing.T) {
	stacks := []*stack.Stack{
		{Name: "workers", Services: []string{"auth-token-manager", "search-indexer", "tag-generator"}},
	}
	states := []health.State{
		readyState("auth-token-manager", "workers"),
		notReadyState("search-indexer", "workers", "missing"),
		notReadyState("tag-generator", "workers", "health: starting"),
	}

	diag := diagnosticFromStates(stacks, states)

	if !slices.Equal(diag.running, []string{"auth-token-manager"}) {
		t.Errorf("running: got %v", diag.running)
	}
	if !slices.Equal(diag.missing, []string{"search-indexer"}) {
		t.Errorf("missing: got %v", diag.missing)
	}
	if !slices.Equal(diag.unhealthy, []string{"tag-generator"}) {
		t.Errorf("unhealthy: got %v", diag.unhealthy)
	}
}

func TestRenderReadyFailure_AllReady_ReturnsNil(t *testing.T) {
	printer := newTestPrinter()
	result := &health.Result{Ready: true, States: []health.State{readyState("a", "core")}}

	if cliErr := renderReadyFailure(t.Context(), printer, nil, nil, result); cliErr != nil {
		t.Errorf("expected nil CLIError when Ready, got %+v", cliErr)
	}
}

func TestRenderReadyFailure_TimedOut_ReturnsExitTimeout(t *testing.T) {
	dryRun = true
	printer := newTestPrinter()
	stacks := []*stack.Stack{{Name: "ai", Services: []string{"rerank-local"}}}
	result := &health.Result{
		Ready:    false,
		TimedOut: true,
		States:   []health.State{notReadyState("rerank-local", "ai", "health: starting")},
	}

	cliErr := renderReadyFailure(t.Context(), printer, nil, stacks, result)
	if cliErr == nil {
		t.Fatal("expected a CLIError for a timed-out result")
	}
	if cliErr.ExitCode != output.ExitTimeout {
		t.Errorf("ExitCode = %d, want output.ExitTimeout (%d)", cliErr.ExitCode, output.ExitTimeout)
	}
}

func TestRenderReadyFailure_NotReadyWithoutTimeout_ReturnsExitComposeError(t *testing.T) {
	dryRun = true
	printer := newTestPrinter()
	stacks := []*stack.Stack{{Name: "db", Services: []string{"migrator"}}}
	result := &health.Result{
		Ready:  false,
		States: []health.State{notReadyState("migrator", "db", "exited(1)")},
	}

	cliErr := renderReadyFailure(t.Context(), printer, nil, stacks, result)
	if cliErr == nil {
		t.Fatal("expected a CLIError for a not-ready, non-timed-out result")
	}
	if cliErr.ExitCode != output.ExitComposeError {
		t.Errorf("ExitCode = %d, want output.ExitComposeError (%d)", cliErr.ExitCode, output.ExitComposeError)
	}
}

func newTestPrinter() *output.Printer {
	return output.NewPrinterWithOptions(output.PrinterOptions{ColorMode: output.ColorNever, Quiet: true})
}

// --- M2: exact argv assertions (the kind that would have caught C3/C4/H2) ---

// TestUp_Core_ComposesAggregateFileAndCoreServices is the C3 regression
// guard directly on `altctl up core`'s real argv: before the fix, this
// built `-f base.yaml -f db.yaml -f pgbouncer.yaml -f auth.yaml -f
// sovereign.yaml -f core.yaml`, which real `docker compose ... config`
// rejects ("service 'alt-backend' depends on undefined service
// 'search-indexer'" / pki-agent sidecar variants -- see
// cmd/compose_target.go). It must now build a single `-f
// <composeDir>/compose.yaml` and name every resolved stack's own services
// explicitly (base has none; db/pgbouncer/auth/sovereign/core do).
func TestUp_Core_ComposesAggregateFileAndCoreServices(t *testing.T) {
	setupUpTest(t)
	fake := installFakeComposeClient(t)

	rootCmd.SetArgs([]string{"up", "core", "--dry-run"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up core failed: %v", err)
	}

	argv, ok := fake.findArgv(" up ", "-d")
	if !ok {
		t.Fatalf("expected an 'up' invocation, got calls: %v", fake.argvs())
	}

	wantAggregateFile := "-f " + filepath.Join(getComposeDir(), "compose.yaml")
	if !strings.Contains(argv, wantAggregateFile) {
		t.Errorf("up core argv %q missing aggregate file arg %q", argv, wantAggregateFile)
	}
	// No per-stack narrow -f subset must appear -- that's exactly the
	// broken shape C3 fixed.
	for _, narrow := range []string{"base.yaml", "db.yaml", "pgbouncer.yaml", "auth.yaml", "sovereign.yaml", "core.yaml"} {
		if strings.Contains(argv, "-f "+filepath.Join(getComposeDir(), narrow)) {
			t.Errorf("up core argv %q must not contain a narrow per-stack -f %s (C3 regression)", argv, narrow)
		}
	}
	for _, svc := range []string{"plecto-proxy", "alt-frontend-sv", "alt-backend", "migrate"} {
		if !strings.Contains(argv, svc) {
			t.Errorf("up core argv %q missing core service %q", argv, svc)
		}
	}
}

// TestUp_Perf_IncludesProfileFlag guards the --profile requirement for
// compose-profile-gated stacks (perf declares profile: "perf" in
// .altctl.yaml).
func TestUp_Perf_IncludesProfileFlag(t *testing.T) {
	setupUpTest(t)
	fake := installFakeComposeClient(t)

	rootCmd.SetArgs([]string{"up", "perf", "--dry-run"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up perf failed: %v", err)
	}

	argv, ok := fake.findArgv(" up ", "-d")
	if !ok {
		t.Fatalf("expected an 'up' invocation, got calls: %v", fake.argvs())
	}
	if !strings.Contains(argv, "--profile perf") {
		t.Errorf("up perf argv %q missing '--profile perf'", argv)
	}
}

// TestUp_Dev_UsesIsolatedFileSet guards the isolated-stack branch of
// buildStackInvocation: dev.yaml sits outside compose/compose.yaml's
// include: graph (and combining it with the aggregate breaks -- core.yaml
// and dev.yaml both redeclare alt-frontend-sv with conflicting resource
// limits), so `up dev` must use dev's own file, never the aggregate.
func TestUp_Dev_UsesIsolatedFileSet(t *testing.T) {
	setupUpTest(t)
	fake := installFakeComposeClient(t)

	rootCmd.SetArgs([]string{"up", "dev", "--dry-run"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up dev failed: %v", err)
	}

	argv, ok := fake.findArgv(" up ", "-d")
	if !ok {
		t.Fatalf("expected an 'up' invocation, got calls: %v", fake.argvs())
	}

	wantDevFile := "-f " + filepath.Join(getComposeDir(), "dev.yaml")
	if !strings.Contains(argv, wantDevFile) {
		t.Errorf("up dev argv %q missing %q", argv, wantDevFile)
	}
	wantAggregateFile := "-f " + filepath.Join(getComposeDir(), "compose.yaml")
	if strings.Contains(argv, wantAggregateFile) {
		t.Errorf("up dev argv %q must not contain the aggregate file (dev/core.yaml service redeclarations conflict)", argv)
	}
}

// TestUp_LoadTest_CombinesAggregateWithOwnFile guards the more subtle
// isolated-stack case: load-test.yaml is outside the aggregate's include:
// graph (like dev/frontend-dev), but unlike them it is NOT self-sufficient
// alone -- perf.yaml's k6 service depends_on alt-backend, which only
// exists in core.yaml, unreachable from load-test's own dependency closure
// (base + perf + load-test). Empirically verified against real `docker
// compose ... config`: the pure isolated closure (base.yaml + perf.yaml +
// load-test.yaml) is REJECTED ("k6 depends on undefined service
// alt-backend"), while aggregate + load-test.yaml on top succeeds cleanly
// -- exactly what compose/load-test.yaml's own header comment documents as
// the supported direct-usage recipe. buildStackInvocation must pick the
// aggregate+isolated-file-on-top branch here, not the pure-isolated one.
func TestUp_LoadTest_CombinesAggregateWithOwnFile(t *testing.T) {
	setupUpTest(t)
	fake := installFakeComposeClient(t)

	rootCmd.SetArgs([]string{"up", "load-test", "--dry-run"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up load-test failed: %v", err)
	}

	argv, ok := fake.findArgv(" up ", "-d")
	if !ok {
		t.Fatalf("expected an 'up' invocation, got calls: %v", fake.argvs())
	}

	wantAggregateFile := "-f " + filepath.Join(getComposeDir(), "compose.yaml")
	wantLoadTestFile := "-f " + filepath.Join(getComposeDir(), "load-test.yaml")
	if !strings.Contains(argv, wantAggregateFile) {
		t.Errorf("up load-test argv %q missing %q (load-test alone is not self-sufficient: perf's k6 depends on alt-backend, defined in core.yaml)", argv, wantAggregateFile)
	}
	if !strings.Contains(argv, wantLoadTestFile) {
		t.Errorf("up load-test argv %q missing %q", argv, wantLoadTestFile)
	}
	if !strings.Contains(argv, "--profile perf") || !strings.Contains(argv, "--profile load-test") {
		t.Errorf("up load-test argv %q missing --profile perf / --profile load-test", argv)
	}
	if !strings.Contains(argv, "mock-rss-server") {
		t.Errorf("up load-test argv %q missing mock-rss-server", argv)
	}
}

// cannedPSExecutor is a compose.Executor whose RunWithOutput always returns
// the canned `docker compose ps --format json` payload, for driving
// waitForReady against realistic ps output.
type cannedPSExecutor struct {
	ps string
}

func (c *cannedPSExecutor) Run(ctx context.Context, cmd string, args []string) error { return nil }

func (c *cannedPSExecutor) RunWithOutput(ctx context.Context, cmd string, args []string) ([]byte, error) {
	return []byte(c.ps), nil
}

func (c *cannedPSExecutor) RunWithPipes(ctx context.Context, cmd string, args []string, stdout, stderr io.Writer) error {
	return nil
}

// TestWaitForReady_MatchesComposeServiceName is the regression test for the
// "3/29 Ready — everything (missing)" failure: `docker compose ps` reports
// Name as the CONTAINER name ("alt-alt-butterfly-facade-1") and the compose
// service name in Service. The Ready-wait targets are service names
// (stack.Stack.Services), so the poller must hand the waiter Service, not
// Name — keying on Name left every service whose container_name differs
// from its service name permanently "missing", and `altctl up` sat at the
// Ready-wait until timeout with the whole stack actually healthy.
func TestWaitForReady_MatchesComposeServiceName(t *testing.T) {
	exec := &cannedPSExecutor{
		ps: `{"Name":"alt-alt-butterfly-facade-1","Service":"alt-butterfly-facade","State":"running","Health":"healthy","ExitCode":0}`,
	}
	client := compose.NewClientWithExecutor(exec, t.TempDir(), t.TempDir(), logger)
	printer := output.NewPrinter(false)
	stacks := []*stack.Stack{{Name: "bff", Services: []string{"alt-butterfly-facade"}}}

	result, err := waitForReady(context.Background(), printer, client, []string{"compose.yaml"}, stacks, 3*time.Second)
	if err != nil {
		t.Fatalf("waitForReady failed: %v", err)
	}
	if !result.Ready {
		t.Fatalf("expected Ready for a healthy running container of the target service, got states %+v", result.States)
	}
}

func TestUp_TimeoutBoundsOnlyReadinessWait_NotPullBuildUp(t *testing.T) {
	setupUpTest(t)
	dryRun = false
	fake := installFakeComposeClient(t)

	var gotWaitTimeout time.Duration
	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		gotWaitTimeout = timeout
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"up", "core", "--build", "--timeout", "42s"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up core --build --timeout 42s failed: %v", err)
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

	if gotWaitTimeout != 42*time.Second {
		t.Errorf("readiness wait timeout = %v, want 42s", gotWaitTimeout)
	}
}

func TestUp_UnsetTimeoutUsesMaxStartupTimeout(t *testing.T) {
	setupUpTest(t)
	dryRun = false
	_ = installFakeComposeClient(t)

	var gotWaitTimeout time.Duration
	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		gotWaitTimeout = timeout
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"up", "ai"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("up ai failed: %v", err)
	}

	if gotWaitTimeout != 1200*time.Second {
		t.Errorf("readiness wait timeout = %v, want 1200s (ai stack maxStartupTimeout)", gotWaitTimeout)
	}
}

func TestClassifyServices_RespectsStateHealthExitCode(t *testing.T) {
	stacks := []*stack.Stack{
		{
			Name: "core",
			Services: []string{
				"svc-created",
				"svc-restarting",
				"svc-exited-1",
				"svc-dead",
				"svc-paused",
				"svc-starting",
				"svc-unhealthy",
				"svc-healthy",
				"svc-exited-0",
				"svc-missing",
			},
		},
	}
	statuses := []compose.ServiceStatus{
		{Name: "alt-svc-created-1", Service: "svc-created", State: "created"},
		{Name: "alt-svc-restarting-1", Service: "svc-restarting", State: "restarting"},
		{Name: "alt-svc-exited-1-1", Service: "svc-exited-1", State: "exited", ExitCode: 1},
		{Name: "alt-svc-dead-1", Service: "svc-dead", State: "dead"},
		{Name: "alt-svc-paused-1", Service: "svc-paused", State: "paused"},
		{Name: "alt-svc-starting-1", Service: "svc-starting", State: "running", Health: "starting"},
		{Name: "alt-svc-unhealthy-1", Service: "svc-unhealthy", State: "running", Health: "unhealthy"},
		{Name: "alt-svc-healthy-1", Service: "svc-healthy", State: "running", Health: "healthy"},
		{Name: "alt-svc-exited-0-1", Service: "svc-exited-0", State: "exited", ExitCode: 0},
	}

	diag := classifyServices(stacks, statuses)

	wantRunning := []string{"svc-exited-0", "svc-healthy"}
	if !slices.Equal(diag.running, wantRunning) {
		t.Errorf("running = %v, want %v", diag.running, wantRunning)
	}
	wantUnhealthy := []string{
		"svc-created",
		"svc-dead",
		"svc-exited-1",
		"svc-paused",
		"svc-restarting",
		"svc-starting",
		"svc-unhealthy",
	}
	if !slices.Equal(diag.unhealthy, wantUnhealthy) {
		t.Errorf("unhealthy = %v, want %v", diag.unhealthy, wantUnhealthy)
	}
	wantMissing := []string{"svc-missing"}
	if !slices.Equal(diag.missing, wantMissing) {
		t.Errorf("missing = %v, want %v", diag.missing, wantMissing)
	}

	cliErr := buildPartialStartupError(diag, fmt.Errorf("exit status 1"))
	if cliErr == nil {
		t.Fatal("expected non-nil CLIError")
	}
	if !strings.Contains(cliErr.Summary, "2 of 10 services started") {
		t.Errorf("summary = %q, want '2 of 10 services started'", cliErr.Summary)
	}

	printer := output.NewPrinter(false)
	out := captureStdout(t, func() {
		printDiagnostic(printer, diag)
	})

	lineFor := func(svc string) string {
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, svc) {
				return line
			}
		}
		return ""
	}

	mustNotPrintRunning := map[string]string{
		"svc-created":    "created",
		"svc-restarting": "restarting",
		"svc-exited-1":   "exited(1)",
		"svc-dead":       "dead",
		"svc-paused":     "paused",
		"svc-starting":   "starting",
		"svc-unhealthy":  "unhealthy",
		"svc-exited-0":   "exited(0)",
		"svc-missing":    "not started",
	}
	for svc, wantLabel := range mustNotPrintRunning {
		line := lineFor(svc)
		if line == "" {
			t.Errorf("missing row for %s in diagnostic output:\n%s", svc, out)
			continue
		}
		if !strings.Contains(line, wantLabel) {
			t.Errorf("row for %s = %q, want label %q", svc, line, wantLabel)
		}
		if strings.Contains(line, "running") {
			t.Errorf("row for %s must not print 'running': %q", svc, line)
		}
	}

	healthyLine := lineFor("svc-healthy")
	if !strings.Contains(healthyLine, "running") {
		t.Errorf("row for svc-healthy = %q, want 'running'", healthyLine)
	}
}

func TestBuildStackInvocation_VulkanOverlayFromDotEnv(t *testing.T) {
	stacks := []*stack.Stack{
		{Name: "ai", ComposeFile: "ai.yaml", Services: []string{"news-creator"}, AggregateCovered: true},
	}

	t.Run("vulkan appends overlay after compose.yaml", func(t *testing.T) {
		tmp := t.TempDir()
		require.NoError(t, writeTestEnv(tmp, "ALT_INFERENCE_GPU=vulkan\n"))
		origCfg := cfg
		cfg = testConfig(t, nil)
		cfg.Project.Root = tmp
		t.Cleanup(func() { cfg = origCfg })

		inv := buildStackInvocation(stacks)
		want := []string{stack.AggregateComposeFile, compose.VulkanOverlayFile}
		if !slices.Equal(inv.Files, want) {
			t.Errorf("inv.Files = %v, want %v", inv.Files, want)
		}
	})

	t.Run("cuda keeps compose.yaml only", func(t *testing.T) {
		tmp := t.TempDir()
		require.NoError(t, writeTestEnv(tmp, "ALT_INFERENCE_GPU=cuda\n"))
		origCfg := cfg
		cfg = testConfig(t, nil)
		cfg.Project.Root = tmp
		t.Cleanup(func() { cfg = origCfg })

		inv := buildStackInvocation(stacks)
		want := []string{stack.AggregateComposeFile}
		if !slices.Equal(inv.Files, want) {
			t.Errorf("inv.Files = %v, want %v", inv.Files, want)
		}
	})
}

func installProcNetFixtures(t *testing.T, tcpContent, tcp6Content string) {
	t.Helper()
	dir := t.TempDir()
	tcpPath := filepath.Join(dir, "tcp")
	tcp6Path := filepath.Join(dir, "tcp6")
	require.NoError(t, os.WriteFile(tcpPath, []byte(tcpContent), fsperm.GeneratedFile))
	require.NoError(t, os.WriteFile(tcp6Path, []byte(tcp6Content), fsperm.GeneratedFile))

	origTCP, origTCP6 := procNetTCPPath, procNetTCP6Path
	procNetTCPPath = tcpPath
	procNetTCP6Path = tcp6Path
	t.Cleanup(func() {
		procNetTCPPath = origTCP
		procNetTCP6Path = origTCP6
	})
}

func TestUp_PortPreflight_MultipleConflictsReportedBeforePull(t *testing.T) {
	setupUpTest(t)
	dryRun = false
	fake := installFakeComposeClient(t)

	// Listeners: 0.0.0.0:80, 127.0.0.1:8080, 127.0.0.1:5432, 127.0.0.1:3000 (grafana, outside core)
	tcpFixture := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 1 1 0 100 0 0 10 0",
		"   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 2 1 0 100 0 0 10 0",
		"   2: 0100007F:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 3 1 0 100 0 0 10 0",
		"   3: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 4 1 0 100 0 0 10 0",
		"",
	}, "\n")
	installProcNetFixtures(t, tcpFixture, "  sl local_address remote_address st\n")

	composeConfig := `{
		"name": "alt",
		"services": {
			"plecto-proxy": {
				"ports": [
					{"target": 8443, "published": "80", "protocol": "tcp"},
					{"host_ip": "127.0.0.1", "target": 8080, "published": "8080", "protocol": "tcp"}
				]
			},
			"db": {
				"ports": [
					{"host_ip": "127.0.0.1", "target": 5432, "published": "5432", "protocol": "tcp"}
				]
			},
			"grafana": {
				"ports": [
					{"host_ip": "127.0.0.1", "target": 3000, "published": "3000", "protocol": "tcp"}
				]
			}
		}
	}`
	fake.runWithOutputFn = func(ctx context.Context, cmd string, args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "config --format json") {
			return []byte(composeConfig), nil
		}
		if len(args) > 0 && args[0] == "ps" {
			return nil, nil
		}
		return nil, nil
	}

	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	var err error
	out := captureStdout(t, func() {
		rootCmd.SetArgs([]string{"up", "core"})
		err = rootCmd.Execute()
	})

	require.Error(t, err)
	var cliErr *output.CLIError
	require.ErrorAs(t, err, &cliErr)
	require.NotEqual(t, 0, cliErr.ExitCode)

	require.Contains(t, out, "plecto-proxy")
	require.Contains(t, out, "0.0.0.0:80")
	require.Contains(t, out, "127.0.0.1:8080")
	require.Contains(t, out, "PLECTO_ADMIN_HOST_PORT")
	require.Contains(t, out, "db")
	require.Contains(t, out, "127.0.0.1:5432")
	require.NotContains(t, out, "grafana")
	require.NotContains(t, out, "Pulling Images")

	_, pulled := fake.findArgv(" pull ")
	require.False(t, pulled, "must not run docker compose pull when port conflicts exist")
	_, started := fake.findArgv(" up ")
	require.False(t, started, "must not run docker compose up when port conflicts exist")
}

func TestUp_PortPreflight_ProjectOwnedPortsExcluded(t *testing.T) {
	setupUpTest(t)
	dryRun = false
	fake := installFakeComposeClient(t)

	tcpFixture := strings.Join([]string{
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode",
		"   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 1 1 0 100 0 0 10 0",
		"   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 2 1 0 100 0 0 10 0",
		"",
	}, "\n")
	installProcNetFixtures(t, tcpFixture, "  sl local_address remote_address st\n")

	composeConfig := `{
		"name": "alt",
		"services": {
			"plecto-proxy": {
				"ports": [
					{"target": 8443, "published": "80", "protocol": "tcp"},
					{"host_ip": "127.0.0.1", "target": 8080, "published": "8080", "protocol": "tcp"}
				]
			}
		}
	}`
	fake.runWithOutputFn = func(ctx context.Context, cmd string, args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "config --format json") {
			return []byte(composeConfig), nil
		}
		if len(args) > 0 && args[0] == "ps" {
			return []byte("0.0.0.0:80->8443/tcp, [::]:80->8443/tcp, 127.0.0.1:8080->8080/tcp\n"), nil
		}
		return nil, nil
	}

	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	rootCmd.SetArgs([]string{"up", "core"})
	require.NoError(t, rootCmd.Execute())

	_, pulled := fake.findArgv(" pull ")
	require.True(t, pulled, "should proceed to pull when all listeners belong to this compose project")
	_, started := fake.findArgv(" up ")
	require.True(t, started, "should proceed to up when all listeners belong to this compose project")
}

func TestUp_PortPreflight_UnreadableProcWarnsAndContinues(t *testing.T) {
	setupUpTest(t)
	dryRun = false
	fake := installFakeComposeClient(t)

	origTCP, origTCP6 := procNetTCPPath, procNetTCP6Path
	procNetTCPPath = filepath.Join(t.TempDir(), "missing-tcp")
	procNetTCP6Path = filepath.Join(t.TempDir(), "missing-tcp6")
	t.Cleanup(func() {
		procNetTCPPath = origTCP
		procNetTCP6Path = origTCP6
	})

	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	var err error
	out := captureStdout(t, func() {
		rootCmd.SetArgs([]string{"up", "core"})
		err = rootCmd.Execute()
	})
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(out), "skip")
	require.Contains(t, strings.ToLower(out), "port")

	_, started := fake.findArgv(" up ")
	require.True(t, started, "should proceed to up after warning when /proc/net/tcp is unreadable")
}

func TestUp_PortPreflight_EmptyConfigOutputReturnsError(t *testing.T) {
	setupUpTest(t)
	dryRun = false
	fake := installFakeComposeClient(t)

	installProcNetFixtures(t, "  sl local_address remote_address st\n", "  sl local_address remote_address st\n")

	fake.runWithOutputFn = func(ctx context.Context, cmd string, args []string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "config --format json") {
			return []byte("   \n"), nil
		}
		return nil, nil
	}

	origWait := waitForReadyFunc
	waitForReadyFunc = func(ctx context.Context, printer *output.Printer, client *compose.Client, files []string, stacks []*stack.Stack, timeout time.Duration) (*health.Result, error) {
		return &health.Result{Ready: true}, nil
	}
	t.Cleanup(func() { waitForReadyFunc = origWait })

	var err error
	captureStdout(t, func() {
		rootCmd.SetArgs([]string{"up", "core"})
		err = rootCmd.Execute()
	})

	require.Error(t, err)
	var cliErr *output.CLIError
	require.ErrorAs(t, err, &cliErr)
	require.Equal(t, output.ExitComposeError, cliErr.ExitCode)
	require.Contains(t, strings.ToLower(cliErr.Summary), "no output")

	_, pulled := fake.findArgv(" pull ")
	require.False(t, pulled, "must not run docker compose pull when compose config produces no output")
	_, started := fake.findArgv(" up ")
	require.False(t, started, "must not run docker compose up when compose config produces no output")
}
