package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/alt-project/altctl/internal/fsperm"
)

const (
	envExampleFilename = ".env.example"
	envFilename        = ".env"

	// InferenceGPUEnvKey is the .env variable selecting the inference GPU backend.
	InferenceGPUEnvKey = "ALT_INFERENCE_GPU"

	// KratosRegistrationEnabledEnvKey is the .env variable enabling Kratos self-service registration.
	KratosRegistrationEnabledEnvKey = "KRATOS_REGISTRATION_ENABLED"

	// KratosRegistrationHookEnvKey is the .env variable selecting the Kratos after-password registration hook.
	KratosRegistrationHookEnvKey = "KRATOS_REGISTRATION_AFTER_PASSWORD_HOOK"

	// PlectoAdminHostPortEnvKey is the .env variable configuring the host port for plecto-proxy's admin listener.
	PlectoAdminHostPortEnvKey = "PLECTO_ADMIN_HOST_PORT"
)

// ValidateGPU validates the --gpu flag value for `altctl init`.
func ValidateGPU(gpu string) error {
	switch gpu {
	case "cuda", "vulkan":
		return nil
	default:
		return fmt.Errorf("invalid GPU backend %q: must be \"cuda\" or \"vulkan\"", gpu)
	}
}

// CreateEnvFile copies .env.example to .env in the given project root.
// Returns true if the file was created or overwritten. Existing regular .env
// files are skipped unless force is true. Symlinks and non-regular .env targets
// are always rejected, and written files are locked down to fsperm.SecretFile.
func CreateEnvFile(projectRoot string, force bool) (bool, error) {
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return false, fmt.Errorf("opening project root %s: %w", projectRoot, err)
	}
	defer func() { _ = root.Close() }()

	content, err := readEnvExample(root, projectRoot)
	if err != nil {
		return false, err
	}

	info, err := root.Lstat(envFilename)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("refusing to write %s: symlink is not allowed", envFilename)
		}
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("refusing to write %s: existing path is not a regular file", envFilename)
		}
		if !force {
			return false, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("inspecting %s: %w", envFilename, err)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}

	f, err := root.OpenFile(envFilename, flags, fsperm.SecretFile)
	if err != nil {
		return false, fmt.Errorf("opening %s: %w", envFilename, err)
	}
	openInfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return false, fmt.Errorf("stat %s: %w", envFilename, err)
	}
	if !openInfo.Mode().IsRegular() {
		_ = f.Close()
		return false, fmt.Errorf("refusing to write %s: opened path is not a regular file", envFilename)
	}
	if err := f.Chmod(fsperm.SecretFile); err != nil {
		_ = f.Close()
		return false, fmt.Errorf("setting %s permissions: %w", envFilename, err)
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return false, fmt.Errorf("writing %s: %w", envFilename, err)
	}
	if err := f.Close(); err != nil {
		return false, fmt.Errorf("closing %s: %w", envFilename, err)
	}

	return true, nil
}

func readEnvExample(root *os.Root, projectRoot string) ([]byte, error) {
	f, err := root.Open(envExampleFilename)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s not found in %s: %w", envExampleFilename, projectRoot, err)
		}
		return nil, fmt.Errorf("reading %s: %w", envExampleFilename, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", envExampleFilename, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", envExampleFilename)
	}

	content, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", envExampleFilename, err)
	}

	return content, nil
}

// SyncEnvFile appends every active key of .env.example that .env does not set,
// with the example's value, and returns the keys it added. Keys .env already
// sets, even to an empty value, are left alone.
func SyncEnvFile(projectRoot string) ([]string, error) {
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return nil, fmt.Errorf("opening project root %s: %w", projectRoot, err)
	}
	defer func() { _ = root.Close() }()

	example, err := readEnvExample(root, projectRoot)
	if err != nil {
		return nil, err
	}
	current, err := root.ReadFile(envFilename)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", envFilename, err)
	}

	present := map[string]bool{}
	for line := range strings.Lines(string(current)) {
		if key, _, ok := activeEnvLine(line); ok {
			present[key] = true
		}
	}
	var added []string
	for line := range strings.Lines(string(example)) {
		key, value, ok := activeEnvLine(line)
		if !ok || present[key] {
			continue
		}
		if err := SetEnvKey(projectRoot, key, value); err != nil {
			return added, err
		}
		present[key] = true
		added = append(added, key)
	}
	return added, nil
}

// activeEnvLine splits a KEY=value line; comments and blank lines are not active.
func activeEnvLine(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(line)
	if strings.HasPrefix(line, "#") {
		return "", "", false
	}
	key, value, ok = strings.Cut(line, "=")
	return strings.TrimSpace(key), value, ok
}

// SetEnvKey sets or replaces key=value in projectRoot/.env while preserving
// unrelated lines, rejecting symlinks or non-regular targets, and enforcing
// fsperm.SecretFile (0600) permissions.
func SetEnvKey(projectRoot, key, value string) error {
	if key == "" || strings.ContainsAny(key, "=\r\n") {
		return fmt.Errorf("invalid env key %q", key)
	}
	if strings.ContainsAny(value, "\r\n") {
		return fmt.Errorf("invalid env value for %s", key)
	}

	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return fmt.Errorf("opening project root %s: %w", projectRoot, err)
	}
	defer func() { _ = root.Close() }()

	var existing []byte
	info, err := root.Lstat(envFilename)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write %s: symlink is not allowed", envFilename)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing to write %s: existing path is not a regular file", envFilename)
		}
		existing, err = root.ReadFile(envFilename)
		if err != nil {
			return fmt.Errorf("reading %s: %w", envFilename, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspecting %s: %w", envFilename, err)
	}

	updated := upsertEnvLine(string(existing), key, value)

	f, err := root.OpenFile(envFilename, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fsperm.SecretFile)
	if err != nil {
		return fmt.Errorf("opening %s: %w", envFilename, err)
	}
	openInfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("stat %s: %w", envFilename, err)
	}
	if !openInfo.Mode().IsRegular() {
		_ = f.Close()
		return fmt.Errorf("refusing to write %s: opened path is not a regular file", envFilename)
	}
	if err := f.Chmod(fsperm.SecretFile); err != nil {
		_ = f.Close()
		return fmt.Errorf("setting %s permissions: %w", envFilename, err)
	}
	if _, err := f.Write([]byte(updated)); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing %s: %w", envFilename, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", envFilename, err)
	}
	return nil
}

func upsertEnvLine(content, key, value string) string {
	targetLine := key + "=" + value
	if content == "" {
		return targetLine + "\n"
	}

	rawLines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	out := make([]string, 0, len(rawLines)+1)
	replaced := false
	for _, line := range rawLines {
		if k, _, ok := activeEnvLine(line); ok && k == key {
			if !replaced {
				out = append(out, targetLine)
				replaced = true
			}
			continue
		}
		out = append(out, line)
	}
	if !replaced {
		out = append(out, targetLine)
	}
	return strings.Join(out, "\n") + "\n"
}
