package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alt-project/altctl/internal/fsperm"
	"github.com/stretchr/testify/require"
)

type fakeCommandCall struct {
	name string
	args []string
}

type fakeCommandRunner struct {
	calls []fakeCommandCall
	err   error
}

func (f *fakeCommandRunner) Run(ctx context.Context, name string, args []string) error {
	f.calls = append(f.calls, fakeCommandCall{name: name, args: append([]string(nil), args...)})
	return f.err
}

func TestDefaultDataDirs(t *testing.T) {
	dirs := DefaultDataDirs()
	want := []DataDirSpec{
		{Name: "clickhouse-backups", Owner: "101:101", Mode: "0700"},
		{Name: "knowledge-sovereign-snapshots", Owner: "65532:65532", Mode: "0700"},
		{Name: "tag-generator-onnx", Owner: "1000:1000", Mode: "0700"},
		{Name: "rustbert-cache", Owner: "999:999", Mode: "0700"},
		{Name: "recap-subworker-data", Owner: "999:999", Mode: "0700"},
		{Name: "recap-subworker-artifacts", Owner: "999:999", Mode: "0700"},
	}
	require.Equal(t, want, dirs)
}

func TestEnsureDataDirs_CreatesAllMissingInOneContainer(t *testing.T) {
	proj := t.TempDir()
	runner := &fakeCommandRunner{}

	res, err := EnsureDataDirs(context.Background(), proj, DefaultDataDirs(), runner)
	require.NoError(t, err)
	require.Equal(t, []string{
		"clickhouse-backups",
		"knowledge-sovereign-snapshots",
		"tag-generator-onnx",
		"rustbert-cache",
		"recap-subworker-data",
		"recap-subworker-artifacts",
	}, res.Created)
	require.Empty(t, res.Skipped)

	require.Len(t, runner.calls, 1)
	call := runner.calls[0]
	require.Equal(t, "docker", call.name)

	absDataRoot := filepath.Join(proj, ".alt-data")
	require.GreaterOrEqual(t, len(call.args), 8)
	require.Equal(t, []string{
		"run", "--rm",
		"-v", absDataRoot + ":/d",
		"alpine:3.21",
		"sh", "-c",
	}, call.args[:7])

	script := call.args[7]
	for _, want := range []string{
		"mkdir -p",
		"/d/clickhouse-backups",
		"/d/knowledge-sovereign-snapshots",
		"/d/tag-generator-onnx",
		"chown 101:101 /d/clickhouse-backups",
		"chmod 0700 /d/clickhouse-backups",
		"chown 65532:65532 /d/knowledge-sovereign-snapshots",
		"chmod 0700 /d/knowledge-sovereign-snapshots",
		"chown 1000:1000 /d/tag-generator-onnx",
		"chmod 0700 /d/tag-generator-onnx",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("container script %q missing %q", script, want)
		}
	}

	info, statErr := os.Stat(absDataRoot)
	require.NoError(t, statErr)
	require.True(t, info.IsDir())
}

func TestEnsureDataDirs_SkipsExistingDirectories(t *testing.T) {
	proj := t.TempDir()
	existing := filepath.Join(proj, ".alt-data", "clickhouse-backups")
	require.NoError(t, os.MkdirAll(existing, fsperm.SecretDir))

	runner := &fakeCommandRunner{}
	res, err := EnsureDataDirs(context.Background(), proj, DefaultDataDirs(), runner)
	require.NoError(t, err)
	require.Equal(t, []string{"clickhouse-backups"}, res.Skipped)
	require.Equal(t, []string{
		"knowledge-sovereign-snapshots",
		"tag-generator-onnx",
		"rustbert-cache",
		"recap-subworker-data",
		"recap-subworker-artifacts",
	}, res.Created)

	require.Len(t, runner.calls, 1)
	script := runner.calls[0].args[7]
	if strings.Contains(script, "clickhouse-backups") {
		t.Errorf("existing directory clickhouse-backups must be skipped, got script %q", script)
	}
	require.Contains(t, script, "chown 65532:65532 /d/knowledge-sovereign-snapshots")
	require.Contains(t, script, "chown 1000:1000 /d/tag-generator-onnx")
}

func TestEnsureDataDirs_AllExist_SkipsDockerInvocation(t *testing.T) {
	proj := t.TempDir()
	for _, d := range DefaultDataDirs() {
		require.NoError(t, os.MkdirAll(filepath.Join(proj, ".alt-data", d.Name), fsperm.SecretDir))
	}

	runner := &fakeCommandRunner{}
	res, err := EnsureDataDirs(context.Background(), proj, DefaultDataDirs(), runner)
	require.NoError(t, err)
	require.Empty(t, res.Created)
	require.Len(t, res.Skipped, len(DefaultDataDirs()))
	require.Empty(t, runner.calls)
}

func TestEnsureDataDirs_PropagatesRunnerError(t *testing.T) {
	proj := t.TempDir()
	runner := &fakeCommandRunner{err: errors.New("docker run failed")}

	_, err := EnsureDataDirs(context.Background(), proj, DefaultDataDirs(), runner)
	require.Error(t, err)
	require.ErrorContains(t, err, "docker run failed")
}
