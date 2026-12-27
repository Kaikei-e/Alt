package cmd

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func setupBuildTest(t *testing.T) {
	t.Helper()
	cfg = testConfig(t, []string{"db", "auth", "core", "workers"})
	dryRun = true
	quiet = false
	require.NoError(t, buildCmd.Flags().Set("no-deps", "false"))
	require.NoError(t, buildCmd.Flags().Set("no-cache", "false"))
	require.NoError(t, buildCmd.Flags().Set("pull", "false"))
	require.NoError(t, buildCmd.Flags().Set("progress", "auto"))
}

func TestBuild_DefaultStacks(t *testing.T) {
	setupBuildTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"build", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("build command failed: %v", err)
	}
}

func TestBuild_SpecificStack(t *testing.T) {
	setupBuildTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"build", "core", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("build core failed: %v", err)
	}
}

func TestBuild_UnknownStack(t *testing.T) {
	setupBuildTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"build", "nonexistent", "--dry-run"})

	err := rootCmd.Execute()
	if err == nil {
		t.Fatal("expected error for unknown stack, got nil")
	}
}

func TestBuild_NoDeps(t *testing.T) {
	setupBuildTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"build", "core", "--no-deps", "--dry-run"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("build --no-deps failed: %v", err)
	}
}

// Per-stack files refer to services of other files, so docker compose rejects
// a combination of them. dev.yaml and load-test.yaml are outside the aggregate.
func TestBuild_UsesTheAggregateFileAndNamesTheServices(t *testing.T) {
	for _, tc := range []struct {
		stack string
		want  []string
	}{
		{"core", []string{"compose.yaml"}},
		{"backup", []string{"compose.yaml"}},
		{"load-test", []string{"compose.yaml", "load-test.yaml"}},
	} {
		t.Run(tc.stack, func(t *testing.T) {
			setupBuildTest(t)
			fake := installFakeComposeClient(t)

			rootCmd.SetArgs([]string{"build", tc.stack, "--dry-run"})
			require.NoError(t, rootCmd.Execute())

			require.Len(t, fake.calls, 1)
			var files []string
			for i, arg := range fake.calls[0] {
				if arg == "-f" {
					files = append(files, filepath.Base(fake.calls[0][i+1]))
				}
			}
			require.Equal(t, tc.want, files)

			registry, err := loadRegistry()
			require.NoError(t, err)
			s, ok := registry.Get(tc.stack)
			require.True(t, ok)
			require.Subset(t, fake.calls[0], s.Services)
			if s.Profile != "" {
				require.Subset(t, fake.calls[0], []string{"--profile", s.Profile})
			}
		})
	}
}
