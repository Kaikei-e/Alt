package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/alt-project/altctl/internal/compose"
	"github.com/alt-project/altctl/internal/output"
	"github.com/alt-project/altctl/internal/portcheck"
	"github.com/alt-project/altctl/internal/setup"
)

var (
	procNetTCPPath       = portcheck.DefaultProcTCPPath
	procNetTCP6Path      = portcheck.DefaultProcTCP6Path
	initProjectPortsFunc = defaultInitProjectPorts
)

func defaultInitProjectPorts(ctx context.Context, projectRoot, project string) ([]portcheck.Listener, error) {
	client := compose.NewClient(projectRoot, getComposeDir(), logger, false)
	out, err := client.ProjectPublishedPorts(ctx, project)
	if err != nil {
		return nil, err
	}
	return portcheck.ParseDockerPSPorts(out), nil
}

func autoSelectPlectoAdminPort(ctx context.Context, printer *output.Printer, projectRoot string) error {
	if strings.TrimSpace(os.Getenv(setup.PlectoAdminHostPortEnvKey)) != "" {
		return nil
	}
	if strings.TrimSpace(compose.ReadDotEnvValue(projectRoot, setup.PlectoAdminHostPortEnvKey)) != "" {
		return nil
	}

	listeners, err := portcheck.ReadListeners(procNetTCPPath, procNetTCP6Path)
	if err != nil {
		printer.Warning("Skipping admin port auto-selection check: %v", err)
		return nil
	}

	project := resolveComposeProjectName(projectRoot)
	projectOwned, err := initProjectPortsFunc(ctx, projectRoot, project)
	if err != nil {
		printer.Warning("Could not query running containers for project %q (%v); checking against all host listeners", project, err)
	}

	port, needed, err := portcheck.SelectFreeAdminPort(
		listeners,
		projectOwned,
		portcheck.AdminPortRangeStart,
		portcheck.AdminPortRangeEnd,
	)
	if !needed {
		return nil
	}
	if err != nil {
		return &output.CLIError{
			Summary: "failed to auto-select Plecto admin port",
			Detail:  err.Error(),
			Suggestion: fmt.Sprintf(
				"Set %s manually in .env or free a port in %d-%d",
				setup.PlectoAdminHostPortEnvKey,
				portcheck.AdminPortRangeStart,
				portcheck.AdminPortRangeEnd,
			),
			ExitCode: output.ExitConfigError,
		}
	}

	if err := setup.SetEnvKey(projectRoot, setup.PlectoAdminHostPortEnvKey, strconv.Itoa(int(port))); err != nil {
		return &output.CLIError{
			Summary:    fmt.Sprintf("failed to set %s in .env", setup.PlectoAdminHostPortEnvKey),
			Detail:     err.Error(),
			Suggestion: "Check permissions on .env in project root",
			ExitCode:   output.ExitConfigError,
		}
	}
	printer.Success(
		"Set %s=%d in .env (127.0.0.1:%d is in use by another process)",
		setup.PlectoAdminHostPortEnvKey,
		port,
		portcheck.PlectoAdminDefaultHostPort,
	)
	return nil
}

func resolveComposeProjectName(projectRoot string) string {
	if v := strings.TrimSpace(os.Getenv("COMPOSE_PROJECT_NAME")); v != "" {
		return v
	}
	if v := strings.TrimSpace(compose.ReadDotEnvValue(projectRoot, "COMPOSE_PROJECT_NAME")); v != "" {
		return v
	}
	return "alt"
}

func runPortPreflight(ctx context.Context, printer *output.Printer, client *compose.Client, files, profiles, services []string) error {
	if dryRun {
		return nil
	}

	listeners, err := portcheck.ReadListeners(procNetTCPPath, procNetTCP6Path)
	if err != nil {
		printer.Warning("Skipping host port preflight check: %v", err)
		return nil
	}

	configOut, err := client.ConfigJSON(ctx, files, profiles)
	if err != nil {
		return &output.CLIError{
			Summary:    "failed to inspect compose port configuration",
			Detail:     err.Error(),
			Suggestion: "Check compose files and .env with 'docker compose config'",
			ExitCode:   output.ExitComposeError,
		}
	}
	if len(bytes.TrimSpace(configOut)) == 0 {
		return &output.CLIError{
			Summary:    "compose config produced no output",
			Detail:     "docker compose config --format json returned empty output; refusing to skip host port preflight",
			Suggestion: "Check compose files and .env with 'docker compose config --format json'",
			ExitCode:   output.ExitComposeError,
		}
	}

	project, published, err := portcheck.ParseComposeConfigPorts(configOut, services)
	if err != nil {
		return &output.CLIError{
			Summary:    "failed to parse compose port configuration",
			Detail:     err.Error(),
			Suggestion: "Check compose files with 'docker compose config --format json'",
			ExitCode:   output.ExitComposeError,
		}
	}
	if len(published) == 0 {
		return nil
	}
	if project == "" {
		project = resolveComposeProjectName(getProjectRoot())
	}

	psOut, psErr := client.ProjectPublishedPorts(ctx, project)
	if psErr != nil {
		printer.Warning("Could not query running containers for project %q (%v); checking against all host listeners", project, psErr)
	}
	projectOwned := portcheck.ParseDockerPSPorts(psOut)

	conflicts := portcheck.FindConflicts(published, listeners, projectOwned)
	if len(conflicts) == 0 {
		return nil
	}

	printer.Header("Port Preflight")
	hasAdminConflict := false
	for _, c := range conflicts {
		if c.Published.IsPlectoAdmin() {
			hasAdminConflict = true
			printer.Error(
				"Port conflict: %s requires %s (in use by listener on %s) — set %s in .env or environment to use another port",
				c.Published.Service,
				c.Published.DisplayHostPort(),
				c.Listener.String(),
				portcheck.PlectoAdminEnvKey,
			)
		} else {
			printer.Error(
				"Port conflict: %s requires %s (in use by listener on %s)",
				c.Published.Service,
				c.Published.DisplayHostPort(),
				c.Listener.String(),
			)
		}
	}

	suggestion := "Stop the conflicting process(es) and re-run 'altctl up'"
	if hasAdminConflict {
		suggestion = fmt.Sprintf(
			"Set %s in .env or the environment (or re-run 'altctl init') for %s, and stop any other conflicting process(es)",
			portcheck.PlectoAdminEnvKey,
			portcheck.PlectoServiceName,
		)
	}
	return &output.CLIError{
		Summary:    fmt.Sprintf("%d host port conflict(s) detected", len(conflicts)),
		Detail:     "One or more required host TCP ports are already bound by another process",
		Suggestion: suggestion,
		ExitCode:   output.ExitConfigError,
	}
}
