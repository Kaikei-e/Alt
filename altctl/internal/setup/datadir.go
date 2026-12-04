package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alt-project/altctl/internal/fsperm"
)

const (
	// DataRootDirName is the repo-relative directory holding quickstart host
	// data bind-mount directories.
	DataRootDirName = ".alt-data"

	dataInitImage = "alpine:3.21"
)

var (
	validDataDirName  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	validDataDirOwner = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
	validDataDirMode  = regexp.MustCompile(`^[0-7]{3,4}$`)
)

// CommandRunner executes an external command (e.g. docker). Abstracted as an
// interface so setup phases that shell out to Docker are unit-testable without
// a live Docker daemon.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) error
}

// ExecCommandRunner runs commands directly via os/exec.
type ExecCommandRunner struct{}

// Run executes name with args attached to standard output/error.
func (ExecCommandRunner) Run(ctx context.Context, name string, args ...string) error {
	// #nosec G204 -- caller passes constant binary ("docker") with explicit argv elements
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// DataDirSpec defines a quickstart host data directory under .alt-data/.
type DataDirSpec struct {
	Name  string // single subdirectory name under .alt-data/
	Owner string // uid:gid (e.g. "101:101")
	Mode  string // octal mode string (e.g. "0700")
}

// DataDirsResult holds the outcome of EnsureDataDirs.
type DataDirsResult struct {
	Created []string
	Skipped []string
}

// DefaultDataDirs returns the quickstart host data directories required by
// compose bind mounts (ADR-001070).
func DefaultDataDirs() []DataDirSpec {
	return []DataDirSpec{
		{Name: "clickhouse-backups", Owner: "101:101", Mode: "0700"},
		{Name: "knowledge-sovereign-snapshots", Owner: "65532:65532", Mode: "0700"},
		{Name: "tag-generator-onnx", Owner: "1000:1000", Mode: "0700"},
	}
}

// EnsureDataDirs creates any missing directories in dirs under
// <projectRoot>/.alt-data and sets their owner and mode without sudo using a
// single throwaway alpine container. Directories that already exist are skipped.
func EnsureDataDirs(ctx context.Context, projectRoot string, dirs []DataDirSpec, runner CommandRunner) (*DataDirsResult, error) {
	if runner == nil {
		runner = ExecCommandRunner{}
	}

	absDataRoot, err := filepath.Abs(filepath.Join(projectRoot, DataRootDirName))
	if err != nil {
		return nil, fmt.Errorf("resolving %s path: %w", DataRootDirName, err)
	}

	result := &DataDirsResult{}
	var missing []DataDirSpec

	for _, d := range dirs {
		if err := validateDataDirSpec(d); err != nil {
			return nil, err
		}
		target := filepath.Join(absDataRoot, d.Name)
		_, statErr := os.Lstat(target)
		switch {
		case statErr == nil:
			result.Skipped = append(result.Skipped, d.Name)
		case errors.Is(statErr, os.ErrNotExist):
			missing = append(missing, d)
		default:
			return nil, fmt.Errorf("inspecting %s/%s: %w", DataRootDirName, d.Name, statErr)
		}
	}

	if len(missing) == 0 {
		return result, nil
	}

	// Ensure .alt-data exists on the host owned by the invoking user before
	// Docker bind-mounts it (otherwise Docker creates it owned by root:root).
	if err := os.MkdirAll(absDataRoot, fsperm.GeneratedDir); err != nil {
		return nil, fmt.Errorf("creating %s directory: %w", DataRootDirName, err)
	}

	script := buildDataDirScript(missing)
	if err := runner.Run(ctx, "docker",
		"run", "--rm",
		"-v", absDataRoot+":/d",
		dataInitImage,
		"sh", "-c", script,
	); err != nil {
		return nil, fmt.Errorf("initializing %s directories via %s: %w", DataRootDirName, dataInitImage, err)
	}

	for _, d := range missing {
		result.Created = append(result.Created, d.Name)
	}
	return result, nil
}

func validateDataDirSpec(d DataDirSpec) error {
	if !validDataDirName.MatchString(d.Name) {
		return fmt.Errorf("invalid data directory name %q", d.Name)
	}
	if !validDataDirOwner.MatchString(d.Owner) {
		return fmt.Errorf("invalid data directory owner %q for %s", d.Owner, d.Name)
	}
	if !validDataDirMode.MatchString(d.Mode) {
		return fmt.Errorf("invalid data directory mode %q for %s", d.Mode, d.Name)
	}
	return nil
}

func buildDataDirScript(dirs []DataDirSpec) string {
	paths := make([]string, 0, len(dirs))
	cmds := make([]string, 0, 1+len(dirs)*2)
	for _, d := range dirs {
		paths = append(paths, "/d/"+d.Name)
	}
	cmds = append(cmds, "mkdir -p "+strings.Join(paths, " "))
	for _, d := range dirs {
		p := "/d/" + d.Name
		cmds = append(cmds, "chown "+d.Owner+" "+p)
		cmds = append(cmds, "chmod "+d.Mode+" "+p)
	}
	return strings.Join(cmds, " && ")
}
