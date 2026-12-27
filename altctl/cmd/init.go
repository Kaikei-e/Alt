package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/setup"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize the Alt platform environment",
	Long: `Initialize the environment for running the Alt platform.

This command performs the following steps:
  1. Check prerequisites (Docker, Docker Compose)
  2. Create .env from .env.example
  3. Generate secret files in secrets/
  4. Regenerate Atlas migration checksums
  5. Validate the setup

After initialization, run 'altctl up' to start the platform.

The command is idempotent: it creates only what is missing and keeps existing
files. --force overwrites .env and regenerates the random secrets, which
rotates database passwords and service tokens; operator-provided secrets and
step-ca provisioner secrets are never rewritten. It names the files and asks
first; a script has to pass --yes.

Examples:
  altctl init                # Initialize environment, creating missing files
  altctl init --force        # Also overwrite .env and rotate random secrets
  altctl init --skip-secrets # Skip secret generation (external management)
  altctl init --dry-run      # Show what would be done`,
	Args: cobra.NoArgs,
	RunE: runInit,
}

func init() {
	rootCmd.AddCommand(initCmd)

	initCmd.Flags().Bool("force", false, "overwrite .env and regenerate random secrets (operator-provided secrets are kept)")
	addYesFlag(initCmd)
	initCmd.Flags().Bool("skip-secrets", false, "skip secret file generation")
	initCmd.Flags().String("gpu", "", "inference GPU backend to record in .env (cuda or vulkan)")
	initCmd.Flags().Bool("sync-env", false, "append .env.example keys that an existing .env does not set (for local quickstart)")
	initCmd.Flags().Bool("open-registration", false, "enable Kratos self-service registration with immediate session in .env (for local quickstart)")
}

var (
	checkPrerequisitesFunc = setup.CheckPrerequisites
	newSetupRunner         = func(root string) setup.CommandRunner { return compose.NewExecutor(root, logger, false) }
)

func runInit(cmd *cobra.Command, args []string) error {
	printer := newPrinter()
	root := getProjectRoot()
	force, _ := cmd.Flags().GetBool("force")
	skipSecrets, _ := cmd.Flags().GetBool("skip-secrets")
	gpu, _ := cmd.Flags().GetString("gpu")
	openRegistration, _ := cmd.Flags().GetBool("open-registration")
	syncEnv, _ := cmd.Flags().GetBool("sync-env")

	if gpu != "" {
		if err := setup.ValidateGPU(gpu); err != nil {
			return &output.CLIError{
				Summary:    err.Error(),
				Suggestion: "Pass --gpu cuda or --gpu vulkan",
				ExitCode:   output.ExitUsageError,
			}
		}
	}

	// Phase 1: Prerequisites
	printer.Header("Prerequisites")
	checks := checkPrerequisitesFunc(cmd.Context())
	allOK := true
	for _, c := range checks {
		if c.OK {
			if c.Version != "" {
				printer.Success("%s v%s", c.Name, c.Version)
			} else {
				printer.Success("%s %s", c.Name, c.Detail)
			}
		} else {
			printer.Error("%s: %s", c.Name, c.Detail)
			allOK = false
		}
	}

	if !allOK {
		return &output.CLIError{
			Summary:    "prerequisites not met",
			Suggestion: "Install Docker and ensure the daemon is running",
			ExitCode:   output.ExitConfigError,
		}
	}
	fmt.Println()

	if force && !dryRun {
		files, err := filesInitForceOverwrites(root, skipSecrets)
		if err != nil {
			return err
		}
		if err := confirmLoss(cmd, "--force overwrites these files. Existing databases keep the old passwords:", files); err != nil {
			return err
		}
	}

	// Phase 2: Environment file
	printer.Header("Environment File")
	if dryRun {
		printer.Info("[dry-run] Would copy .env.example → .env")
		if syncEnv {
			printer.Info("[dry-run] Would append .env.example keys missing from an existing .env")
		}
		if gpu != "" {
			printer.Info("[dry-run] Would set %s=%s in .env", setup.InferenceGPUEnvKey, gpu)
		}
		if openRegistration {
			printer.Info("[dry-run] Would set %s=true in .env", setup.KratosRegistrationEnabledEnvKey)
			printer.Info("[dry-run] Would set %s=session in .env", setup.KratosRegistrationHookEnvKey)
		}
	} else {
		created, err := setup.CreateEnvFile(root, force)
		if err != nil {
			return &output.CLIError{
				Summary:    "failed to create .env",
				Detail:     err.Error(),
				Suggestion: "Ensure .env.example exists in project root",
				ExitCode:   output.ExitConfigError,
			}
		}
		if created {
			printer.Success("Created .env from .env.example")
		} else {
			printer.Info("Skipped .env (already exists, use --force to overwrite)")
		}
		if syncEnv {
			added, err := setup.SyncEnvFile(root)
			if err != nil {
				return &output.CLIError{
					Summary:    "failed to add missing keys to .env",
					Detail:     err.Error(),
					Suggestion: "Check permissions on .env in project root",
					ExitCode:   output.ExitConfigError,
				}
			}
			if len(added) > 0 {
				printer.Success("Added %d missing keys to .env with their .env.example values: %s", len(added), strings.Join(added, ", "))
			}
		}
		if gpu != "" {
			if err := setup.SetEnvKey(root, setup.InferenceGPUEnvKey, gpu); err != nil {
				return &output.CLIError{
					Summary:    fmt.Sprintf("failed to set %s in .env", setup.InferenceGPUEnvKey),
					Detail:     err.Error(),
					Suggestion: "Check permissions on .env in project root",
					ExitCode:   output.ExitConfigError,
				}
			}
			printer.Success("Set %s=%s in .env", setup.InferenceGPUEnvKey, gpu)
		}
		if openRegistration {
			for _, kv := range [][2]string{
				{setup.KratosRegistrationEnabledEnvKey, "true"},
				{setup.KratosRegistrationHookEnvKey, "session"},
			} {
				if err := setup.SetEnvKey(root, kv[0], kv[1]); err != nil {
					return &output.CLIError{
						Summary:    fmt.Sprintf("failed to set %s in .env", kv[0]),
						Detail:     err.Error(),
						Suggestion: "Check permissions on .env in project root",
						ExitCode:   output.ExitConfigError,
					}
				}
				printer.Success("Set %s=%s in .env", kv[0], kv[1])
			}
		}
		if err := autoSelectPlectoAdminPort(cmd.Context(), printer, root); err != nil {
			return err
		}
	}
	fmt.Println()

	// Phase 3: Secrets
	if skipSecrets {
		printer.Header("Secrets")
		printer.Info("Skipped (--skip-secrets)")
		fmt.Println()
	} else {
		printer.Header("Secrets")
		secretsDir := filepath.Join(root, "secrets")
		specs, err := setup.DefaultSecretSpecs()
		if err != nil {
			return &output.CLIError{
				Summary:    "failed to derive required secrets",
				Detail:     err.Error(),
				Suggestion: "Ensure compose/base.yaml exists and has a valid top-level secrets: block; run altctl from within the Alt repo checkout",
				ExitCode:   output.ExitConfigError,
			}
		}

		if dryRun {
			counts := map[setup.SecretClass]int{}
			for _, s := range specs {
				counts[s.Class]++
			}
			printer.Info("[dry-run] Would generate %d random secret files in secrets/", counts[setup.SecretClassRandom])
			printer.Info("[dry-run] Would generate %d Ed25519 key files in secrets/", counts[setup.SecretClassEd25519SigningKey]+counts[setup.SecretClassEd25519VerifyKey])
			printer.Info("[dry-run] Would generate %d VAPID key files in secrets/", counts[setup.SecretClassVAPIDPrivateKey]+counts[setup.SecretClassVAPIDPublicKey])
			printer.Info("[dry-run] Would derive %d Meilisearch search key in secrets/", counts[setup.SecretClassMeiliSearchKey])
			printer.Info("[dry-run] Would create %d operator-provided placeholder files", counts[setup.SecretClassOperatorProvided])
			printer.Info("[dry-run] Would leave %d step-ca provisioner secrets to %s", counts[setup.SecretClassPKIProvisioner], setup.PKIBootstrapScript)
		} else {
			result, err := setup.GenerateSecrets(secretsDir, specs, force)
			if err != nil {
				return &output.CLIError{
					Summary:    "failed to generate secrets",
					Detail:     err.Error(),
					Suggestion: "Check permissions on secrets/ directory",
					ExitCode:   output.ExitConfigError,
				}
			}

			if len(result.Created) > 0 {
				printer.Success("Created %d secret files in secrets/", len(result.Created))
			}
			if len(result.Skipped) > 0 {
				printer.Info("Skipped %d existing files (--force regenerates random secrets only)", len(result.Skipped))
			}
			for _, name := range result.Replaced {
				printer.Warning("Replaced secrets/%s: Meilisearch refused the old value; run ./quickstart.sh again so running services pick up the new one", name)
			}
		}
		fmt.Println()
	}

	// Phase 4: Host Data Directories
	printer.Header("Host Data Directories")
	dataDirs := setup.DefaultDataDirs()
	if dryRun {
		for _, d := range dataDirs {
			target := filepath.Join(root, setup.DataRootDirName, d.Name)
			if _, err := os.Lstat(target); err == nil {
				printer.Info("[dry-run] Would skip %s/%s (already exists)", setup.DataRootDirName, d.Name)
			} else {
				printer.Info("[dry-run] Would create %s/%s (owner %s, mode %s)", setup.DataRootDirName, d.Name, d.Owner, d.Mode)
			}
		}
	} else {
		dataResult, err := setup.EnsureDataDirs(cmd.Context(), root, dataDirs, newSetupRunner(root))
		if err != nil {
			return &output.CLIError{
				Summary:    "failed to create host data directories",
				Detail:     err.Error(),
				Suggestion: "Ensure the Docker daemon is running and the project root is writable",
				ExitCode:   output.ExitConfigError,
			}
		}
		if len(dataResult.Created) > 0 {
			printer.Success("Created %d host data directories in %s/", len(dataResult.Created), setup.DataRootDirName)
		}
		if len(dataResult.Skipped) > 0 {
			printer.Info("Skipped %d existing host data directories in %s/", len(dataResult.Skipped), setup.DataRootDirName)
		}
	}
	fmt.Println()

	// Phase 5: Atlas migration checksums
	printer.Header("Migration Checksums")
	migrationDirs := setup.DefaultMigrationDirs()
	if dryRun {
		printer.Info("[dry-run] Would regenerate atlas.sum for %d migration dirs", len(migrationDirs))
	} else {
		for _, dir := range migrationDirs {
			dirPath := filepath.Join(root, dir.Path)
			if _, err := os.Stat(dirPath); os.IsNotExist(err) {
				printer.Info("Skipped %s (directory not found)", dir.Name)
				continue
			}
			if err := setup.RegenerateAtlasHash(cmd.Context(), root, dir); err != nil {
				printer.Warning("Failed to hash %s: %v", dir.Name, err)
			} else {
				printer.Success("Regenerated atlas.sum for %s", dir.Name)
			}
		}
	}
	fmt.Println()

	// Phase 5: Validation
	printer.Header("Validation")
	secretsDir := filepath.Join(root, "secrets")
	var specs []setup.SecretSpec
	if !skipSecrets {
		var err error
		specs, err = setup.DefaultSecretSpecs()
		if err != nil {
			return &output.CLIError{
				Summary:    "failed to derive required secrets",
				Detail:     err.Error(),
				Suggestion: "Ensure compose/base.yaml exists and has a valid top-level secrets: block; run altctl from within the Alt repo checkout",
				ExitCode:   output.ExitConfigError,
			}
		}
	}
	missing := 0
	for _, spec := range specs {
		if spec.Class == setup.SecretClassRandom ||
			spec.Class == setup.SecretClassEd25519SigningKey ||
			spec.Class == setup.SecretClassEd25519VerifyKey ||
			spec.Class == setup.SecretClassVAPIDPrivateKey ||
			spec.Class == setup.SecretClassVAPIDPublicKey ||
			spec.Class == setup.SecretClassMeiliSearchKey {
			path := filepath.Join(secretsDir, spec.Filename)
			if _, err := os.Stat(path); err != nil {
				printer.Error("Missing: secrets/%s", spec.Filename)
				missing++
			}
		}
	}

	envPath := filepath.Join(root, ".env")
	if _, err := os.Stat(envPath); err != nil {
		printer.Error("Missing: .env")
		missing++
	}

	if missing > 0 && !dryRun && !skipSecrets {
		return missingFilesError(missing)
	}

	pendingActions := 0
	needsCertificates := false
	if !dryRun {
		printer.Success("All generated files present")
		pending, err := setup.FindPendingSecrets(secretsDir, specs)
		if err != nil {
			return &output.CLIError{
				Summary:  "failed to check operator-provisioned secrets",
				Detail:   err.Error(),
				ExitCode: output.ExitConfigError,
			}
		}
		pendingActions = reportPendingSecrets(printer, pending)
		needsCertificates = len(pending.PKIProvisioner) > 0
	} else {
		printer.Info("[dry-run] Validation skipped")
	}
	fmt.Println()

	// Phase 6: Next steps
	if pendingActions > 0 {
		printer.Warning("Initialization complete with %d secret file(s) still needing operator action (see Validation above)", pendingActions)
	} else {
		printer.Success("Initialization complete")
	}
	fmt.Println()
	printer.Info("Next steps:")
	if needsCertificates {
		printer.Info("  ./quickstart.sh --gpu <cuda|vulkan>   # Issue certificates, fetch models and start Alt")
		return nil
	}
	printer.Info("  altctl up          # Start default stacks (db, auth, core, workers)")
	printer.Info("  altctl up --all    # Start all stacks")
	printer.Info("  altctl status      # Check service status")

	return nil
}

// reportPendingSecrets prints what the operator still has to provide and
// returns how many secret files are pending.
func reportPendingSecrets(printer *output.Printer, pending setup.PendingSecrets) int {
	for _, spec := range pending.OperatorProvided {
		state := "is empty — fill it in"
		if spec.Class == setup.SecretClassOperatorFile {
			state = "is missing — create it"
		}
		printer.Warning("Operator-provided: secrets/%s %s: %s", spec.Filename, state, spec.Description)
	}
	if len(pending.PKIProvisioner) > 0 {
		printer.Warning("%d step-ca provisioner secret(s) missing; altctl never generates these, the password must match a registered provisioner:", len(pending.PKIProvisioner))
		for _, spec := range pending.PKIProvisioner {
			printer.Warning("  secrets/%s", spec.Filename)
		}
		printer.Warning("Start step-ca (altctl up pki), then run: bash %s", setup.PKIBootstrapScript)
	}
	return len(pending.OperatorProvided) + len(pending.PKIProvisioner)
}

// missingFilesError points at plain `altctl init`, which creates missing files
// and keeps existing ones; --force would also rotate every existing random
// secret, database passwords included.
func missingFilesError(missing int) *output.CLIError {
	return &output.CLIError{
		Summary:    fmt.Sprintf("%d required files missing", missing),
		Suggestion: "Run 'altctl init' again: it creates the missing files and keeps every existing secret",
		ExitCode:   output.ExitConfigError,
	}
}

// filesInitForceOverwrites lists the existing files, relative to root, that `init --force` writes anew.
func filesInitForceOverwrites(root string, skipSecrets bool) ([]string, error) {
	candidates := []string{".env"}
	if !skipSecrets {
		specs, err := setup.DefaultSecretSpecs()
		if err != nil {
			return nil, fmt.Errorf("deriving required secrets: %w", err)
		}
		for _, spec := range specs {
			if spec.Class == setup.SecretClassRandom {
				candidates = append(candidates, filepath.Join("secrets", spec.Filename))
			}
		}
	}
	var existing []string
	for _, name := range candidates {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			existing = append(existing, name)
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("checking %s: %w", name, err)
		}
	}
	return existing, nil
}
