package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alt-project/altctl/internal/config"
	"github.com/alt-project/altctl/internal/fsperm"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/portcheck"
	"github.com/alt-project/altctl/internal/setup"
	"github.com/stretchr/testify/require"
)

func setupInitTest(t *testing.T) string {
	t.Helper()
	tmpDir := t.TempDir()

	// Create .env.example
	example := "POSTGRES_DB=alt\nPOSTGRES_USER=alt_user\n"
	if err := os.WriteFile(filepath.Join(tmpDir, ".env.example"), []byte(example), fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}

	cfg = &config.Config{
		Output:   config.OutputConfig{Colors: false},
		Logging:  config.LoggingConfig{Level: "info", Format: "text"},
		Defaults: config.DefaultsConfig{Stacks: []string{"db", "auth", "core", "workers"}},
		Project:  config.ProjectConfig{Root: tmpDir},
		Compose:  config.ComposeConfig{Dir: "compose"},
	}
	dryRun = true
	quiet = false

	// Reset flags to defaults
	require.NoError(t, initCmd.Flags().Set("force", "false"))
	require.NoError(t, initCmd.Flags().Set("skip-secrets", "false"))
	require.NoError(t, initCmd.Flags().Set("gpu", ""))
	initCmd.Flags().Lookup("gpu").Changed = false
	if f := initCmd.Flags().Lookup("open-registration"); f != nil {
		require.NoError(t, initCmd.Flags().Set("open-registration", "false"))
		f.Changed = false
	}
	if f := initCmd.Flags().Lookup("sync-env"); f != nil {
		require.NoError(t, initCmd.Flags().Set("sync-env", "false"))
		f.Changed = false
	}
	require.NoError(t, rootCmd.PersistentFlags().Set("project-dir", ""))
	t.Cleanup(func() {
		_ = rootCmd.PersistentFlags().Set("project-dir", "")
	})

	return tmpDir
}

// assertInitDeterministicOutcome runs the already-configured init command
// through captureStdout and checks the one thing that holds regardless of
// whether Docker happens to be present in the test environment: the
// Prerequisites phase always runs and is always reported first, and if it
// fails, init must fail with exactly the structured "prerequisites not met"
// CLIError — not a panic, not some unrelated error, and not a silent
// success. If prerequisites do pass (e.g. a real Docker daemon is
// reachable), dry-run must complete successfully without touching the
// filesystem.
func assertInitDeterministicOutcome(t *testing.T, tmpDir string) {
	t.Helper()

	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})

	if !strings.Contains(out, "Prerequisites") {
		t.Errorf("expected output to contain the Prerequisites header, got:\n%s", out)
	}

	if err != nil {
		cliErr := &output.CLIError{}
		ok := errors.As(err, &cliErr)
		if !ok {
			t.Fatalf("expected *output.CLIError on failure, got %T: %v", err, err)
		}
		if cliErr.Summary != "prerequisites not met" {
			t.Errorf("expected prerequisites-not-met error, got summary %q (detail: %q)", cliErr.Summary, cliErr.Detail)
		}
		if cliErr.ExitCode != output.ExitConfigError {
			t.Errorf("expected ExitConfigError (%d), got %d", output.ExitConfigError, cliErr.ExitCode)
		}
		return
	}

	if !strings.Contains(out, "Initialization complete") {
		t.Errorf("expected successful dry-run to report completion, got:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(tmpDir, ".env")); statErr == nil {
		t.Error("dry-run must not create .env")
	}
}

func TestInit_DryRun(t *testing.T) {
	tmpDir := setupInitTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"init", "--dry-run"})

	assertInitDeterministicOutcome(t, tmpDir)
}

func TestInit_SkipSecrets(t *testing.T) {
	tmpDir := setupInitTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"init", "--skip-secrets", "--dry-run"})

	assertInitDeterministicOutcome(t, tmpDir)
}

func TestInit_NoArgs(t *testing.T) {
	setupInitTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"init", "extra-arg"})

	err := rootCmd.Execute()
	if err == nil {
		t.Error("expected error when passing args to init")
	}
}

// --force overwrites .env and regenerates the random secrets — rotating DB
// passwords and tokens — while operator-provided and step-ca provisioner
// secrets are never rewritten. The help must not promise more than that.
func TestInit_HelpDescribesForceAsRandomSecretRotation(t *testing.T) {
	setupInitTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"init", "--help"})
	t.Cleanup(func() { _ = initCmd.Flags().Set("help", "false") })
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("init --help failed: %v", err)
	}

	out := buf.String()
	for _, stale := range []string{
		"Overwrite existing .env and secrets",
		"overwrite existing .env and secret files",
		"existing files are not overwritten unless --force is used",
	} {
		if strings.Contains(out, stale) {
			t.Errorf("help still claims %q:\n%s", stale, out)
		}
	}
	for _, want := range []string{"random secrets", "operator-provided"} {
		if !strings.Contains(out, want) {
			t.Errorf("help must mention %q:\n%s", want, out)
		}
	}
}

// Plain `altctl init` creates whatever is missing; --force would also rotate
// every random secret that already exists, DB passwords included.
func TestInit_MissingFilesSuggestsPlainInit(t *testing.T) {
	err := missingFilesError(2)

	if err.Summary != "2 required files missing" {
		t.Errorf("summary = %q", err.Summary)
	}
	if strings.Contains(err.Suggestion, "--force") {
		t.Errorf("suggestion must not steer to --force: %q", err.Suggestion)
	}
	if !strings.Contains(err.Suggestion, "altctl init") {
		t.Errorf("suggestion must point at plain altctl init: %q", err.Suggestion)
	}
	if err.ExitCode != output.ExitConfigError {
		t.Errorf("exit code = %d", err.ExitCode)
	}
}

func TestInit_GPUFlag_RejectsInvalidValue(t *testing.T) {
	setupInitTest(t)

	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetArgs([]string{"init", "--gpu", "rocm", "--dry-run"})

	err := rootCmd.Execute()
	require.Error(t, err)
	var cliErr *output.CLIError
	require.ErrorAs(t, err, &cliErr)
	require.Equal(t, output.ExitUsageError, cliErr.ExitCode)
}

type fakeInitRunner struct {
	calls [][]string
}

func (f *fakeInitRunner) Run(ctx context.Context, name string, args []string) error {
	f.calls = append(f.calls, append([]string{name}, args...))
	return nil
}

func installPassingInitSeams(t *testing.T) *fakeInitRunner {
	t.Helper()
	origPrereq := checkPrerequisitesFunc
	checkPrerequisitesFunc = func(ctx context.Context) []setup.CheckResult {
		return []setup.CheckResult{{Name: "Docker", OK: true, Version: "28.0.0"}}
	}
	runner := &fakeInitRunner{}
	origRunner := newSetupRunner
	newSetupRunner = func(string) setup.CommandRunner { return runner }
	t.Cleanup(func() {
		checkPrerequisitesFunc = origPrereq
		newSetupRunner = origRunner
	})
	installInitPortCheckSeams(t, emptyProcTCPHeader, emptyProcTCPHeader, nil)
	return runner
}

func TestInit_DryRun_PrintsDataDirsAndGPU(t *testing.T) {
	tmpDir := setupInitTest(t)
	runner := installPassingInitSeams(t)

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--gpu", "vulkan", "--skip-secrets", "--dry-run"})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)
	require.Empty(t, runner.calls)

	for _, want := range []string{
		"ALT_INFERENCE_GPU=vulkan",
		".alt-data/clickhouse-backups",
		".alt-data/knowledge-sovereign-snapshots",
		".alt-data/tag-generator-onnx",
	} {
		require.Contains(t, out, want)
	}
	_, statErr := os.Stat(filepath.Join(tmpDir, ".env"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
	_, statErr = os.Stat(filepath.Join(tmpDir, ".alt-data"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestInit_WritesGPUAndCreatesDataDirs(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	runner := installPassingInitSeams(t)

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--gpu", "vulkan", "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.Contains(t, envContent, "ALT_INFERENCE_GPU=vulkan\n")
	info, statErr := os.Lstat(filepath.Join(tmpDir, ".env"))
	require.NoError(t, statErr)
	require.Equal(t, fsperm.SecretFile, info.Mode().Perm())

	require.Len(t, runner.calls, 1)
	argv := strings.Join(runner.calls[0], " ")
	require.Contains(t, argv, "docker run --rm -v "+filepath.Join(tmpDir, ".alt-data")+":/d alpine:3.21 sh -c ")
	require.Contains(t, argv, "chown 101:101 /d/clickhouse-backups")
	require.Contains(t, argv, "chown 65532:65532 /d/knowledge-sovereign-snapshots")
	require.Contains(t, argv, "chown 1000:1000 /d/tag-generator-onnx")
}

func TestInit_WithoutGPU_LeavesKeyAlone(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte("ALT_INFERENCE_GPU=vulkan\n"), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	require.Equal(t, "ALT_INFERENCE_GPU=vulkan\n", string(readFileIn(t, tmpDir, ".env")))
}

func TestInit_OpenRegistration_WritesKeysAndPreservesMode0600(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	example := "POSTGRES_DB=alt\nKRATOS_REGISTRATION_ENABLED=false\nKRATOS_REGISTRATION_AFTER_PASSWORD_HOOK=show_verification_ui\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env.example"), []byte(example), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--open-registration", "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.Contains(t, envContent, "KRATOS_REGISTRATION_ENABLED=true\n")
	require.Contains(t, envContent, "KRATOS_REGISTRATION_AFTER_PASSWORD_HOOK=session\n")
	require.NotContains(t, envContent, "KRATOS_REGISTRATION_ENABLED=false")
	require.NotContains(t, envContent, "KRATOS_REGISTRATION_AFTER_PASSWORD_HOOK=show_verification_ui")

	info, statErr := os.Lstat(filepath.Join(tmpDir, ".env"))
	require.NoError(t, statErr)
	require.Equal(t, fsperm.SecretFile, info.Mode().Perm())
}

func TestInit_WithoutOpenRegistration_LeavesKeysAlone(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	initial := "KRATOS_REGISTRATION_ENABLED=false\nKRATOS_REGISTRATION_AFTER_PASSWORD_HOOK=show_verification_ui\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte(initial), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	require.Equal(t, initial, string(readFileIn(t, tmpDir, ".env")))
}

func TestInit_DryRun_OpenRegistration_PrintsKeys(t *testing.T) {
	tmpDir := setupInitTest(t)
	runner := installPassingInitSeams(t)

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--open-registration", "--skip-secrets", "--dry-run"})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)
	require.Empty(t, runner.calls)

	require.Contains(t, out, "KRATOS_REGISTRATION_ENABLED=true")
	require.Contains(t, out, "KRATOS_REGISTRATION_AFTER_PASSWORD_HOOK=session")
	_, statErr := os.Stat(filepath.Join(tmpDir, ".env"))
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestInit_ReportsReplacedSearchKey(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	secretsDir := filepath.Join(tmpDir, "secrets")
	require.NoError(t, os.MkdirAll(secretsDir, fsperm.PrivateDir))
	require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "meili_search_key.txt"), []byte("not-a-meilisearch-key"), fsperm.SecretFile))

	run := func() string {
		rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir})
		var err error
		out := captureStdout(t, func() {
			err = rootCmd.Execute()
		})
		require.NoError(t, err)
		return out
	}

	require.Contains(t, run(), "Replaced secrets/meili_search_key.txt")
	require.NotContains(t, run(), "Replaced secrets/meili_search_key.txt")
}

func TestInit_PointsToQuickstartWhileCertificatesAreMissing(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	_, nextSteps, found := strings.Cut(out, "Next steps:")
	require.True(t, found)
	require.Contains(t, nextSteps, "./quickstart.sh --gpu")
	require.NotContains(t, nextSteps, "altctl up ")
}

func TestInit_AsksForMissingHeartbeatURL(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	require.Contains(t, out, "secrets/deadman_ping_url.txt is missing")
	require.Contains(t, out, "secrets/hugging_face_token.txt is empty")
	require.NoFileExists(t, filepath.Join(tmpDir, "secrets", "deadman_ping_url.txt"))
}

func TestInit_SyncEnv_AppendsOnlyMissingKeysAndNamesThem(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)

	example := "# comment\nPOSTGRES_DB=alt\nPOSTGRES_USER=alt_user\nMEILI_HYBRID_EMBEDDER=\nRECAP_CARDS_JOB=disabled\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env.example"), []byte(example), fsperm.SecretFile))
	existing := "POSTGRES_DB=mine\n#MEILI_HYBRID_EMBEDDER=bge-m3\nRECAP_CARDS_JOB=\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte(existing), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets", "--sync-env"})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	require.Equal(t, existing+"POSTGRES_USER=alt_user\nMEILI_HYBRID_EMBEDDER=\n", string(readFileIn(t, tmpDir, ".env")))
	require.Contains(t, out, "POSTGRES_USER, MEILI_HYBRID_EMBEDDER")
	require.NotContains(t, out, "alt_user")
}

func TestInit_WithoutSyncEnv_LeavesMissingKeysAlone(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte("POSTGRES_DB=mine\n"), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	require.Equal(t, "POSTGRES_DB=mine\n", string(readFileIn(t, tmpDir, ".env")))
}

func installInitPortCheckSeams(t *testing.T, tcpContent, tcp6Content string, owned []portcheck.Listener) {
	t.Helper()
	installProcNetFixtures(t, tcpContent, tcp6Content)
	orig := initProjectPortsFunc
	initProjectPortsFunc = func(ctx context.Context, projectRoot, project string) ([]portcheck.Listener, error) {
		return owned, nil
	}
	t.Cleanup(func() { initProjectPortsFunc = orig })
}

const emptyProcTCPHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

// 127.0.0.1:8080 (0100007F:1F90) listening
const procTCP8080Taken = emptyProcTCPHeader +
	"   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 1 1 0 100 0 0 10 0\n"

// 127.0.0.1:8080 (1F90) and 127.0.0.1:18080 (46A0) listening
const procTCP8080And18080Taken = procTCP8080Taken +
	"   1: 0100007F:46A0 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 2 1 0 100 0 0 10 0\n"

func TestInit_AdminPort_Chooses18080When8080Taken(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	installInitPortCheckSeams(t, procTCP8080Taken, emptyProcTCPHeader, nil)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.Contains(t, envContent, "PLECTO_ADMIN_HOST_PORT=18080\n")
	require.Contains(t, out, "18080")
	require.Contains(t, out, "8080")

	info, statErr := os.Lstat(filepath.Join(tmpDir, ".env"))
	require.NoError(t, statErr)
	require.Equal(t, fsperm.SecretFile, info.Mode().Perm())
}

func TestInit_AdminPort_Chooses18081When8080And18080Taken(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	installInitPortCheckSeams(t, procTCP8080And18080Taken, emptyProcTCPHeader, nil)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.Contains(t, envContent, "PLECTO_ADMIN_HOST_PORT=18081\n")
	require.Contains(t, out, "18081")
}

func TestInit_AdminPort_ExistingEnvMissingKeyStillSelects(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	installInitPortCheckSeams(t, procTCP8080Taken, emptyProcTCPHeader, nil)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	initial := "POSTGRES_DB=custom_db\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte(initial), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.Contains(t, envContent, "POSTGRES_DB=custom_db\n")
	require.Contains(t, envContent, "PLECTO_ADMIN_HOST_PORT=18080\n")
}

func TestInit_AdminPort_WritesNothingWhenAlreadySetInDotEnv(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	installInitPortCheckSeams(t, procTCP8080Taken, emptyProcTCPHeader, nil)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	initial := "POSTGRES_DB=alt\nPLECTO_ADMIN_HOST_PORT=19000\n"
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, ".env"), []byte(initial), fsperm.SecretFile))

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	require.Equal(t, initial, string(readFileIn(t, tmpDir, ".env")))
}

func TestInit_AdminPort_WritesNothingWhenSetInProcessEnv(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	installInitPortCheckSeams(t, procTCP8080Taken, emptyProcTCPHeader, nil)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "19001")

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.NotContains(t, envContent, "PLECTO_ADMIN_HOST_PORT")
}

func TestInit_AdminPort_WritesNothingWhen8080Free(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	installInitPortCheckSeams(t, emptyProcTCPHeader, emptyProcTCPHeader, nil)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.NotContains(t, envContent, "PLECTO_ADMIN_HOST_PORT")
}

func TestInit_AdminPort_WritesNothingWhen8080OwnedByProject(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	owned := portcheck.ParseDockerPSPorts([]byte("127.0.0.1:8080->8080/tcp\n"))
	installInitPortCheckSeams(t, procTCP8080Taken, emptyProcTCPHeader, owned)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)

	envContent := string(readFileIn(t, tmpDir, ".env"))
	require.NotContains(t, envContent, "PLECTO_ADMIN_HOST_PORT")
}

func TestInit_AdminPort_UnreadableProcWarnsAndWritesNothing(t *testing.T) {
	tmpDir := setupInitTest(t)
	dryRun = false
	_ = installPassingInitSeams(t)
	t.Setenv("PLECTO_ADMIN_HOST_PORT", "")

	origTCP, origTCP6 := procNetTCPPath, procNetTCP6Path
	procNetTCPPath = filepath.Join(t.TempDir(), "missing-tcp")
	procNetTCP6Path = filepath.Join(t.TempDir(), "missing-tcp6")
	t.Cleanup(func() {
		procNetTCPPath = origTCP
		procNetTCP6Path = origTCP6
	})

	rootCmd.SetArgs([]string{"init", "--project-dir", tmpDir, "--skip-secrets"})
	var err error
	out := captureStdout(t, func() {
		err = rootCmd.Execute()
	})
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(out), "skip")
	require.NotContains(t, string(readFileIn(t, tmpDir, ".env")), "PLECTO_ADMIN_HOST_PORT")
}
