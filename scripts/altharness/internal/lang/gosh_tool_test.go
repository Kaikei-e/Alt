package lang

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"alt/scripts/altharness/internal/canary"
	"alt/scripts/altharness/internal/fsperm"
)

func TestEnsureGoTool_ReusesMatchingPathVersionOffline(t *testing.T) {
	binDir := t.TempDir()
	cacheDir := t.TempDir()
	stubPath := filepath.Join(binDir, "golangci-lint")
	stub := "#!/bin/sh\necho 'golangci-lint has version 2.14.0 built with go1.27.3 from (unknown)'\n"
	if err := fsperm.WriteExecutable(stubPath, []byte(stub)); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOPROXY", "off")

	var stderr bytes.Buffer
	got, rc := ensureGoTool(context.Background(), &stderr, t.TempDir(), cacheDir, "golangci-lint", golangciModule, golangciLintVersion)
	if rc != 0 {
		t.Fatalf("expected pinned PATH binary reuse offline, got rc=%d stderr=%q", rc, stderr.String())
	}
	if got != stubPath {
		t.Fatalf("got bin=%q, want %q", got, stubPath)
	}
}

func TestEnsureGoTool_RejectsMismatchedPathVersionOffline(t *testing.T) {
	binDir := t.TempDir()
	cacheDir := t.TempDir()
	stubPath := filepath.Join(binDir, "golangci-lint")
	stub := "#!/bin/sh\necho 'golangci-lint has version 1.64.0 built with go1.24.0'\n"
	if err := fsperm.WriteExecutable(stubPath, []byte(stub)); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOMODCACHE", t.TempDir())

	var stderr bytes.Buffer
	got, rc := ensureGoTool(context.Background(), &stderr, t.TempDir(), cacheDir, "golangci-lint", golangciModule, golangciLintVersion)
	if rc == 0 || got == stubPath {
		t.Fatalf("mismatched version must NOT be silently reused: got=%q rc=%d", got, rc)
	}
}

func TestGovulncheckArgs_SARIFSymbolAndJSONPackage(t *testing.T) {
	t.Parallel()
	if !slices.Equal(govulnSARIFArgs, []string{"-format=sarif", "./..."}) {
		t.Fatalf("primary SARIF scan must remain full symbol/VTA analysis, got %v", govulnSARIFArgs)
	}
	if !slices.Equal(govulnJSONArgs, []string{"-scan=package", "-format=json", "./..."}) {
		t.Fatalf("secondary JSON metadata scan must use -scan=package, got %v", govulnJSONArgs)
	}
}

func TestGovulncheckPackageScanJSONSatisfiesCanaryVerifier(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/pkg\n\ngo 1.27\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), fsperm.File); err != nil {
		t.Fatal(err)
	}
	sarifPath := filepath.Join(dir, "govulncheck.sarif")
	sarifBody := `{"runs":[{"tool":{"driver":{"name":"govulncheck","rules":[]}},"results":[]}]}`
	if err := os.WriteFile(sarifPath, []byte(sarifBody), fsperm.File); err != nil {
		t.Fatal(err)
	}
	jsonPath := filepath.Join(dir, "govulncheck.json")
	jsonBody := `{"config":{"protocol_version":"v1.0.0","scanner_name":"govulncheck","scanner_version":"v1.6.0","db":"https://vuln.go.dev","go_version":"go1.27.4","scan_level":"package","scan_mode":"source"}}
{"SBOM":{"go_version":"go1.27.4","modules":[{"path":"example.com/pkg"},{"path":"stdlib","version":"v1.27.4"}],"roots":["example.com/pkg"]}}`
	if err := os.WriteFile(jsonPath, []byte(jsonBody), fsperm.File); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	rc := canary.RunAudit(context.Background(), []string{
		"go-verify-govulncheck",
		"--project-dir", dir,
		"--govulncheck-sarif", sarifPath,
		"--govulncheck-json", jsonPath,
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("go-verify-govulncheck rejected -scan=package JSON: rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "2 module(s), 1 root package(s)") {
		t.Fatalf("unexpected verifier output: %q", stdout.String())
	}
}
