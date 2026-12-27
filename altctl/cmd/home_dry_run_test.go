package cmd

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

const dryRunTestUUID = "550e8400-e29b-41d4-a716-446655440000"

// homeWriteCommands is every `altctl home` command that changes state on the
// server, with the text its --dry-run preview must contain.
var homeWriteCommands = []struct {
	name    string
	urlFlag string
	args    []string
	preview []string
}{
	{"reproject start", "--backend-url", []string{"reproject", "start", "--mode", "live", "--from", "1", "--to", "2"}, []string{"StartReproject", `"mode":"live"`}},
	{"reproject swap", "--backend-url", []string{"reproject", "swap", "--run-id", dryRunTestUUID}, []string{"SwapReproject", dryRunTestUUID}},
	{"reproject rollback", "--backend-url", []string{"reproject", "rollback", "--run-id", dryRunTestUUID}, []string{"RollbackReproject", dryRunTestUUID}},
	{"backfill trigger", "--backend-url", []string{"backfill", "trigger", "--projection-version", "7"}, []string{"TriggerBackfill", `"projectionVersion":7`}},
	{"backfill pause", "--backend-url", []string{"backfill", "pause", "--job-id", dryRunTestUUID}, []string{"PauseBackfill", dryRunTestUUID}},
	{"backfill resume", "--backend-url", []string{"backfill", "resume", "--job-id", dryRunTestUUID}, []string{"ResumeBackfill", dryRunTestUUID}},
	{"audit", "--backend-url", []string{"audit", "--sample-size", "5"}, []string{"RunProjectionAudit", `"sampleSize":5`}},
	{"snapshot create", "--sovereign-url", []string{"snapshot", "create"}, []string{"/admin/snapshots/create"}},
	{"retention run", "--sovereign-url", []string{"retention", "run"}, []string{"/admin/retention/run", `"dry_run":true`}},
	{"retention run live", "--sovereign-url", []string{"retention", "run", "--live"}, []string{"/admin/retention/run", `"dry_run":false`}},
}

// startCountingServer answers every request with an empty JSON object and
// records what arrived.
func startCountingServer(t *testing.T) (string, *[]string) {
	t.Helper()
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, r.Method+" "+r.URL.Path+" "+string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(server.Close)
	return server.URL, &requests
}

// resetHomeFlags puts the command's flags back to their defaults afterwards:
// cobra keeps parsed values between executions.
func resetHomeFlags(t *testing.T, args []string) {
	t.Helper()
	command, _, err := homeCmd.Find(args)
	require.NoError(t, err)
	t.Cleanup(func() {
		command.Flags().Visit(func(f *pflag.Flag) {
			require.NoError(t, f.Value.Set(f.DefValue))
			f.Changed = false
		})
	})
}

func TestHomeWriteCommands_DryRunSendsNothing(t *testing.T) {
	for _, tc := range homeWriteCommands {
		t.Run(tc.name, func(t *testing.T) {
			setupHomeTest(t)
			resetHomeFlags(t, tc.args)
			url, requests := startCountingServer(t)

			args := append([]string{"--dry-run", "home"}, tc.args...)
			rootCmd.SetArgs(append(args, tc.urlFlag, url))
			var err error
			out := captureStdout(t, func() { err = rootCmd.Execute() })

			require.NoError(t, err)
			require.Empty(t, *requests, "--dry-run must not reach the server")
			for _, want := range append([]string{"[dry-run]", url}, tc.preview...) {
				require.Contains(t, out, want)
			}
		})
	}
}

func TestHomeWriteCommands_WithoutDryRunSendOneRequest(t *testing.T) {
	for _, tc := range homeWriteCommands {
		t.Run(tc.name, func(t *testing.T) {
			setupHomeTest(t)
			resetHomeFlags(t, tc.args)
			url, requests := startCountingServer(t)

			args := append([]string{"home"}, tc.args...)
			rootCmd.SetArgs(append(args, tc.urlFlag, url))
			var err error
			out := captureStdout(t, func() { err = rootCmd.Execute() })

			require.NoError(t, err)
			require.Len(t, *requests, 1)
			for _, want := range tc.preview {
				require.Contains(t, (*requests)[0], want)
			}
			require.False(t, strings.Contains(out, "[dry-run]"), "output: %s", out)
		})
	}
}

// Reading is safe, so --dry-run leaves the read commands working.
func TestHomeReadCommands_DryRunStillReads(t *testing.T) {
	for _, args := range [][]string{
		{"retention", "status"},
		{"retention", "eligible"},
		{"snapshot", "list"},
		{"snapshot", "latest"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			setupHomeTest(t)
			resetHomeFlags(t, args)
			url, requests := startCountingServer(t)

			full := append([]string{"--dry-run", "home"}, args...)
			rootCmd.SetArgs(append(full, "--sovereign-url", url))
			var err error
			captureStdout(t, func() { err = rootCmd.Execute() })

			require.NoError(t, err)
			require.Len(t, *requests, 1)
			require.True(t, strings.HasPrefix((*requests)[0], "GET "), "request: %s", (*requests)[0])
		})
	}
}
