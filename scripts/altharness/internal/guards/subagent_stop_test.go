package guards

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/fsperm"
)

func writeTranscriptJSONL(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "agent.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCmdSubagentStop_ReadOnlyNeverBlocked(t *testing.T) {
	repo := initRepoWithMain(t)
	tsRoot := filepath.Join(repo, "alt-frontend-sv")
	if err := os.MkdirAll(filepath.Join(tsRoot, "src"), fsperm.Dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tsRoot, "package.json"), []byte("{}\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tsRoot, "biome.json"), []byte("{}\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tsRoot, "src", "dirty.ts"), []byte("export const x = 1;\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}

	binDir := makeToolBinDir(t, "git")
	isolateToolEnv(t, binDir)
	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

	trPath := writeTranscriptJSONL(t,
		`{"type":"user","message":{"role":"user","content":"Please Edit nothing, just Read."}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"README.md"}},{"type":"tool_use","id":"t2","name":"Grep","input":{"pattern":"foo"}}]}}`,
		`{"type":"tool_result","tool_use_id":"t1","content":"Edit Write NotebookEdit"}`,
	)

	payload := `{"hook_event_name":"SubagentStop","session_id":"s-ro","agent_id":"reader-1","agent_transcript_path":"` + trPath + `","cwd":"` + repo + `","last_assistant_message":"done"}`
	var stdout, stderr bytes.Buffer
	rc := RunHarness(context.Background(), []string{"subagent-stop", "--repo-root", repo}, strings.NewReader(payload), &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("read-only subagent must never be blocked, got rc=%d err=%q", rc, stderr.String())
	}

	runDir, err := RunDirForBranch(repo, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(runDir, subagentsFilename))
	if err != nil || !strings.Contains(string(raw), "reader-1") {
		t.Fatalf("expected telemetry recorded for read-only subagent, err=%v raw=%q", err, string(raw))
	}
}

func TestCmdSubagentStop_EditToolsGateAndStopHookActive(t *testing.T) {
	cases := []struct {
		name  string
		entry string
	}{
		{"Edit nested", `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"alt-frontend-sv/src/dirty.ts"}}]}}`},
		{"Write top-level", `{"type":"tool_use","id":"t2","name":"Write","input":{"file_path":"alt-frontend-sv/src/dirty.ts"}}`},
		{"NotebookEdit content", `{"role":"assistant","content":[{"type":"tool_use","id":"t3","name":"NotebookEdit","input":{"notebook_path":"a.ipynb"}}]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := initRepoWithMain(t)
			tsRoot := filepath.Join(repo, "alt-frontend-sv")
			if err := os.MkdirAll(filepath.Join(tsRoot, "src"), fsperm.Dir); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tsRoot, "package.json"), []byte("{}\n"), fsperm.File); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tsRoot, "biome.json"), []byte("{}\n"), fsperm.File); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(tsRoot, "src", "dirty.ts"), []byte("export const x = 1;\n"), fsperm.File); err != nil {
				t.Fatal(err)
			}

			binDir := makeToolBinDir(t, "git")
			isolateToolEnv(t, binDir)
			t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

			trPath := writeTranscriptJSONL(t, tc.entry)
			payload := `{"hook_event_name":"SubagentStop","session_id":"s-ed","agent_id":"writer-1","agent_transcript_path":"` + trPath + `","cwd":"` + repo + `","stop_hook_active":false,"last_assistant_message":"done"}`
			var stdout, stderr bytes.Buffer
			rc := RunHarness(context.Background(), []string{"subagent-stop", "--repo-root", repo}, strings.NewReader(payload), &stdout, &stderr)
			if rc != 2 || !strings.Contains(stderr.String(), "BLOCKED") {
				t.Fatalf("editing subagent with failing gate must exit 2, got rc=%d err=%q", rc, stderr.String())
			}

			runDir, err := RunDirForBranch(repo, "")
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(runDir, subagentsFilename))
			if err != nil || !strings.Contains(string(raw), "writer-1") {
				t.Fatalf("expected telemetry recorded even when blocked, err=%v raw=%q", err, string(raw))
			}

			activePayload := `{"hook_event_name":"SubagentStop","session_id":"s-ed","agent_id":"writer-1","agent_transcript_path":"` + trPath + `","cwd":"` + repo + `","stop_hook_active":true,"last_assistant_message":"done"}`
			stdout.Reset()
			stderr.Reset()
			rc = RunHarness(context.Background(), []string{"subagent-stop", "--repo-root", repo}, strings.NewReader(activePayload), &stdout, &stderr)
			if rc != 0 || !strings.Contains(stderr.String(), "BLOCKED") {
				t.Fatalf("stop_hook_active=true must exit 0 while printing BLOCKED, got rc=%d err=%q", rc, stderr.String())
			}
		})
	}
}

func TestCmdSubagentStop_EditSubagentPassesWhenClean(t *testing.T) {
	repo := initRepoWithMain(t)
	binDir := makeToolBinDir(t, "git")
	isolateToolEnv(t, binDir)
	t.Setenv("ALT_HARNESS_REPO_ROOT", repo)

	trPath := writeTranscriptJSONL(t,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Edit","input":{"file_path":"README.md"}}]}}`,
	)
	payload := `{"hook_event_name":"SubagentStop","session_id":"s-ok","agent_id":"writer-clean","agent_transcript_path":"` + trPath + `","cwd":"` + repo + `","last_assistant_message":"ok"}`
	var stdout, stderr bytes.Buffer
	rc := RunHarness(context.Background(), []string{"subagent-stop", "--repo-root", repo}, strings.NewReader(payload), &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("clean repo must allow editing subagent stop, got rc=%d err=%q", rc, stderr.String())
	}
}
