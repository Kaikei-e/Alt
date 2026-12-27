package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/fsperm"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/setup"
)

// volumeListing is what docker prints for a host that runs project alt next
// to others: name, tab, project label.
const volumeListing = "alt_db_data_17\talt\n" +
	"alt_step_ca_data\talt\n" +
	"alt_restored_by_hand\t\n" +
	"renamed\talt\n" +
	"alternative_data\talternative\n" +
	"unrelated\t\n"

var (
	projectVolumes = []string{"alt_db_data_17", "alt_step_ca_data", "alt_restored_by_hand", "renamed"}
	otherVolumes   = []string{"alternative_data", "unrelated"}
)

// runDownCommand executes altctl against a fake docker whose volume list is
// given, and reports whether the project was taken down.
func runDownCommand(t *testing.T, volumes string, volumesErr error, args ...string) (fake *fakeComposeExecutor, tookDown bool, out string, err error) {
	t.Helper()
	setupDownTest(t)
	resetFlags(t, []string{"down"})
	dryRun = slices.Contains(args, "--dry-run")
	t.Setenv("COMPOSE_PROJECT_NAME", "")
	fake = installFakeComposeClient(t)
	fake.runWithOutputFn = func(_ context.Context, _ string, args []string) ([]byte, error) {
		if args[0] == "volume" {
			return []byte(volumes), volumesErr
		}
		return nil, nil
	}

	rootCmd.SetErr(nil) // other tests leave a buffer here
	rootCmd.SetArgs(append([]string{"down"}, args...))
	out = captureStdout(t, func() { err = rootCmd.Execute() })
	_, tookDown = fake.findArgv(" down")
	return fake, tookDown, out, err
}

func requireExitCode(t *testing.T, err error, want int) {
	t.Helper()
	var cliErr *output.CLIError
	require.ErrorAs(t, err, &cliErr)
	require.Equal(t, want, cliErr.ExitCode)
}

func requireNamed(t *testing.T, out string, want, unwanted []string) {
	t.Helper()
	for _, name := range want {
		require.Contains(t, out, "  "+name+"\n")
	}
	for _, name := range unwanted {
		require.NotContains(t, out, name)
	}
}

func TestDownVolumes_RefusesWithoutATerminalOrYes(t *testing.T) {
	_, tookDown, out, err := runDownCommand(t, volumeListing, nil, "--volumes")

	require.False(t, tookDown, "nothing may be deleted without a confirmation")
	requireExitCode(t, err, output.ExitUsageError)
	requireNamed(t, out, projectVolumes, otherVolumes)
}

func TestDownVolumes_UnreadableVolumeListDeletesNothing(t *testing.T) {
	_, tookDown, _, err := runDownCommand(t, "", errors.New("daemon does not answer"), "--volumes")

	require.False(t, tookDown)
	requireExitCode(t, err, output.ExitComposeError)
}

func TestDown_AsksOnlyWhenVolumesWouldBeDeleted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		volumes string
		args    []string
	}{
		{"containers only", volumeListing, nil},
		{"no volume exists", "unrelated\t\n", []string{"--volumes"}},
		{"dry run", volumeListing, []string{"--volumes", "--dry-run"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tookDown, _, err := runDownCommand(t, tc.volumes, nil, tc.args...)
			require.NoError(t, err)
			require.True(t, tookDown)
		})
	}
}

func TestDownVolumes_YesGoesAheadAndPointsAtQuickstart(t *testing.T) {
	for _, args := range [][]string{{"--volumes", "--yes"}, {"--volumes", "--yes", "--quiet"}} {
		_, tookDown, out, err := runDownCommand(t, volumeListing, nil, args...)

		require.NoError(t, err)
		require.True(t, tookDown)
		requireNamed(t, out, projectVolumes, otherVolumes)
		require.Equal(t, len(args) == 2, strings.Contains(out, "./quickstart.sh"), out)
	}
}

func TestDownVolumes_ListsTheProjectThatComposeActsOn(t *testing.T) {
	fake := installFakeComposeClient(t)
	fake.runWithOutputFn = func(context.Context, string, []string) ([]byte, error) {
		return []byte(volumeListing), nil
	}
	t.Setenv("COMPOSE_PROJECT_NAME", "alternative")

	names, err := newComposeClient().ProjectVolumes(t.Context(), compose.ProjectName())

	require.NoError(t, err)
	require.Equal(t, []string{"alternative_data"}, names)
}

// answerOnTerminal makes the commands believe that input is typed by a person.
func answerOnTerminal(t *testing.T, input string) {
	t.Helper()
	original := stdinIsTerminal
	stdinIsTerminal = func() bool { return true }
	rootCmd.SetIn(strings.NewReader(input))
	t.Cleanup(func() {
		stdinIsTerminal = original
		rootCmd.SetIn(nil)
	})
}

func TestTerminal_OnlyTheWordYesGoesAhead(t *testing.T) {
	for _, tc := range []struct {
		input     string
		goesAhead bool
	}{
		{"yes\n", true},
		{"y\n", false},
		{"no\n", false},
		{"\n", false},
		{"", false},
	} {
		t.Run(strings.TrimSpace(tc.input), func(t *testing.T) {
			answerOnTerminal(t, tc.input)

			_, tookDown, out, downErr := runDownCommand(t, volumeListing, nil, "--volumes")
			require.Equal(t, tc.goesAhead, tookDown)
			requireNamed(t, out, projectVolumes, otherVolumes)

			answerOnTerminal(t, tc.input)
			root, secret, _, initErr := runInitCommand(t, "--force")
			require.Equal(t, tc.goesAhead, oldEnv != string(readFileIn(t, root, ".env")))
			require.Equal(t, tc.goesAhead, oldSecret != string(readFileIn(t, root, secret)))

			if tc.goesAhead {
				require.NoError(t, errors.Join(downErr, initErr))
			} else {
				requireExitCode(t, downErr, output.ExitGeneral)
				requireExitCode(t, initErr, output.ExitGeneral)
			}
		})
	}
}

func TestTerminal_InterruptWhileAskingAborts(t *testing.T) {
	answerOnTerminal(t, "")
	unanswered, _ := io.Pipe()
	ctx, interrupt := context.WithCancel(t.Context())
	interrupt()
	command := new(cobra.Command)
	command.SetContext(ctx)
	command.SetIn(unanswered)
	command.SetErr(io.Discard)

	requireExitCode(t, confirmLoss(command, "This deletes:", projectVolumes), output.ExitGeneral)
}

const (
	oldEnv    = "POSTGRES_DB=mine\n"
	oldSecret = "in-use"
)

// runInitCommand executes altctl init in a project that is already set up and
// returns its root and one of its random secrets.
func runInitCommand(t *testing.T, args ...string) (root, secret, out string, err error) {
	t.Helper()
	root = setupInitTest(t)
	resetFlags(t, []string{"init"})
	dryRun = slices.Contains(args, "--dry-run")
	installPassingInitSeams(t)

	specs, specErr := setup.DefaultSecretSpecs()
	require.NoError(t, specErr)
	i := slices.IndexFunc(specs, func(s setup.SecretSpec) bool { return s.Class == setup.SecretClassRandom })
	require.GreaterOrEqual(t, i, 0)
	secret = "secrets/" + specs[i].Filename

	require.NoError(t, os.Mkdir(filepath.Join(root, "secrets"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".env"), []byte(oldEnv), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(filepath.Join(root, secret), []byte(oldSecret), fsperm.SecretFile))

	rootCmd.SetErr(nil)
	rootCmd.SetArgs(append([]string{"init", "--project-dir", root}, args...))
	out = captureStdout(t, func() { err = rootCmd.Execute() })
	return root, secret, out, err
}

func TestInitForce_RefusesWithoutATerminalOrYes(t *testing.T) {
	root, secret, out, err := runInitCommand(t, "--force")

	require.Equal(t, oldEnv, string(readFileIn(t, root, ".env")), ".env must be left alone")
	require.Equal(t, oldSecret, string(readFileIn(t, root, secret)), "secrets must be left alone")
	requireExitCode(t, err, output.ExitUsageError)
	requireNamed(t, out, []string{".env", secret}, nil)
	require.Equal(t, 1, strings.Count(out, "  secrets/"), "only files that exist are listed:\n%s", out)
}

func TestInit_AsksOnlyWhenFilesWouldBeOverwritten(t *testing.T) {
	for _, args := range [][]string{{}, {"--force", "--dry-run"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root, secret, _, err := runInitCommand(t, args...)
			require.NoError(t, err)
			require.Equal(t, oldEnv, string(readFileIn(t, root, ".env")))
			require.Equal(t, oldSecret, string(readFileIn(t, root, secret)))
		})
	}
}

func TestInitForce_SkipSecretsListsOnlyTheEnvFile(t *testing.T) {
	_, secret, out, err := runInitCommand(t, "--force", "--skip-secrets")

	requireExitCode(t, err, output.ExitUsageError)
	requireNamed(t, out, []string{".env"}, []string{secret})
}

func TestInitForce_YesOverwrites(t *testing.T) {
	root, secret, out, err := runInitCommand(t, "--force", "--yes")

	require.NoError(t, err)
	require.NotEqual(t, oldEnv, string(readFileIn(t, root, ".env")))
	require.NotEqual(t, oldSecret, string(readFileIn(t, root, secret)))
	requireNamed(t, out, []string{".env", secret}, nil)
}
