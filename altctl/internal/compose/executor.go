// Package compose provides Docker Compose operations for altctl
package compose

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
)

// Executor runs shell commands
type Executor interface {
	Run(ctx context.Context, cmd string, args []string) error
	RunWithOutput(ctx context.Context, cmd string, args []string) ([]byte, error)
	RunWithPipes(ctx context.Context, cmd string, args []string, stdout, stderr io.Writer) error
}

// DefaultExecutor implements Executor using os/exec
type DefaultExecutor struct {
	workDir string
	env     []string
	logger  *slog.Logger
	dryRun  bool
	// stdin is wired into RunWithPipes' child process. Defaults to os.Stdin
	// so interactive/piped commands (e.g. `altctl exec db -- psql`) behave
	// like a normal terminal command instead of seeing instant EOF.
	// Overridable via SetStdin for tests.
	stdin io.Reader
}

// NewExecutor creates a new command executor
func NewExecutor(workDir string, logger *slog.Logger, dryRun bool) *DefaultExecutor {
	e := &DefaultExecutor{
		workDir: workDir,
		env:     os.Environ(),
		logger:  logger,
		dryRun:  dryRun,
		stdin:   os.Stdin,
	}

	e.SetEnv("COMPOSE_PROJECT_NAME", ProjectName())

	return e
}

// ProjectName is the compose project that the commands of an Executor act on.
func ProjectName() string {
	if name := os.Getenv("COMPOSE_PROJECT_NAME"); name != "" {
		return name
	}
	return "alt"
}

func (e *DefaultExecutor) newCommand(ctx context.Context, cmd string, args []string) *exec.Cmd {
	// #nosec G204 -- cmd is caller-supplied binary (production callers pass "docker"); args are separate argv elements without a shell
	c := exec.CommandContext(ctx, cmd, args...)
	c.Dir = e.workDir
	c.Env = e.env
	return c
}

// Run executes a command and waits for completion
func (e *DefaultExecutor) Run(ctx context.Context, cmd string, args []string) error {
	e.logger.Debug("executing command",
		"cmd", cmd,
		"args", args,
		"workdir", e.workDir,
	)

	if e.dryRun {
		msg := fmt.Sprintf("[dry-run] %s %s", cmd, strings.Join(args, " "))
		e.logger.Info(msg)
		return nil
	}

	c := e.newCommand(ctx, cmd, args)
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Stdin = os.Stdin

	return c.Run()
}

// RunWithOutput executes a command and returns its output
func (e *DefaultExecutor) RunWithOutput(ctx context.Context, cmd string, args []string) ([]byte, error) {
	e.logger.Debug("executing command with output capture",
		"cmd", cmd,
		"args", args,
		"workdir", e.workDir,
	)

	if e.dryRun {
		msg := fmt.Sprintf("[dry-run] %s %s", cmd, strings.Join(args, " "))
		e.logger.Info(msg)
		return nil, nil
	}

	c := e.newCommand(ctx, cmd, args)

	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr

	err := c.Run()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, stderr.String())
	}

	return stdout.Bytes(), nil
}

// RunWithPipes executes a command with custom stdout/stderr writers
func (e *DefaultExecutor) RunWithPipes(ctx context.Context, cmd string, args []string, stdout, stderr io.Writer) error {
	e.logger.Debug("executing command with pipes",
		"cmd", cmd,
		"args", args,
		"workdir", e.workDir,
	)

	if e.dryRun {
		msg := fmt.Sprintf("[dry-run] %s %s", cmd, strings.Join(args, " "))
		e.logger.Info(msg)
		if stdout != nil {
			if _, err := fmt.Fprintln(stdout, msg); err != nil {
				return err
			}
		}
		return nil
	}

	c := e.newCommand(ctx, cmd, args)
	c.Stdout = stdout
	c.Stderr = stderr
	c.Stdin = e.stdin

	return c.Run()
}

// SetStdin overrides the reader wired into RunWithPipes' child process.
// Defaults to os.Stdin (set by NewExecutor); tests inject a different
// io.Reader (or nil) here instead of touching the process's real stdin.
func (e *DefaultExecutor) SetStdin(r io.Reader) {
	e.stdin = r
}

// SetEnv adds or updates an environment variable
func (e *DefaultExecutor) SetEnv(key, value string) {
	// Remove existing key if present
	prefix := key + "="
	newEnv := make([]string, 0, len(e.env)+1)
	for _, env := range e.env {
		if !strings.HasPrefix(env, prefix) {
			newEnv = append(newEnv, env)
		}
	}
	newEnv = append(newEnv, prefix+value)
	e.env = newEnv
}
