package infrastructure_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"pki-agent/internal/fsperm"
	"strings"
	"testing"
	"text/template"
)

type templateTestCase struct {
	Name      string   `json:"name"`
	Template  string   `json:"template"`
	TokenSub  string   `json:"token_sub"`
	TokenSANs []string `json:"token_sans"`
	CSRCN     string   `json:"csr_cn"`
	CSRDNS    []string `json:"csr_dns"`
	CSRIPs    []string `json:"csr_ips"`
	CSRURIs   []string `json:"csr_uris"`
	CSREmails []string `json:"csr_emails"`
	WantErr   bool     `json:"-"`
}

func evaluateTemplateCase(tc templateTestCase) error {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	var ips []net.IP
	for _, ipStr := range tc.CSRIPs {
		if ip := net.ParseIP(ipStr); ip != nil {
			ips = append(ips, ip)
		}
	}
	var uris []*url.URL
	for _, uriStr := range tc.CSRURIs {
		if u, err := url.Parse(uriStr); err == nil {
			uris = append(uris, u)
		}
	}
	csrTemplate := &x509.CertificateRequest{
		Subject:        pkix.Name{CommonName: tc.CSRCN},
		DNSNames:       tc.CSRDNS,
		IPAddresses:    ips,
		URIs:           uris,
		EmailAddresses: tc.CSREmails,
	}
	csrBytes, err := x509.CreateCertificateRequest(rand.Reader, csrTemplate, priv)
	if err != nil {
		return err
	}
	cr, err := x509.ParseCertificateRequest(csrBytes)
	if err != nil {
		return err
	}

	tmpl, err := template.New("x509").Funcs(template.FuncMap{
		"fail": func(msg string) (string, error) {
			return "", errors.New(msg)
		},
	}).Parse(tc.Template)
	if err != nil {
		return err
	}

	data := map[string]any{
		"Token": map[string]any{
			"sub":  tc.TokenSub,
			"sans": tc.TokenSANs,
		},
		"Insecure": map[string]any{
			"CR": cr,
		},
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return err
	}

	var rendered map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rendered); err != nil {
		return fmt.Errorf("rendered template is not valid JSON: %w", err)
	}
	return nil
}

func findRepoRoot() (string, error) {
	candidates := []string{
		"../../..",
		"../..",
		"..",
		".",
	}
	for _, c := range candidates {
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(abs, "pki-agent", "scripts", "bootstrap-pki-provisioner.sh")); err == nil {
			return abs, nil
		}
	}
	return "", fmt.Errorf("cannot locate repository containing pki-agent/scripts/bootstrap-pki-provisioner.sh")
}

func TestFindRepoRootPortableWithoutCompose(t *testing.T) {
	root := t.TempDir()
	scriptsDir := filepath.Join(root, "pki-agent", "scripts")
	if err := os.MkdirAll(scriptsDir, fsperm.SecretDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "bootstrap-pki-provisioner.sh"), nil, fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}
	packageDir := filepath.Join(root, "pki-agent", "internal", "infrastructure")
	if err := os.MkdirAll(packageDir, fsperm.SecretDir); err != nil {
		t.Fatal(err)
	}
	t.Chdir(packageDir)
	got, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("repository root = %q, want sparse checkout root %q", got, root)
	}
}

func extractHeredocTemplates(t *testing.T) (subjectTpl, localhostTpl string) {
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("cannot find repo root: %v", err)
	}
	scriptPath := filepath.Join(repoRoot, "pki-agent", "scripts", "bootstrap-pki-provisioner.sh")
	// #nosec G304 -- reads fixed repo script bootstrap-pki-provisioner.sh from findRepoRoot()
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("cannot read bootstrap script %s: %v", scriptPath, err)
	}
	content := string(data)

	// Extract localhost template
	locMarker := "if [ \"$subject\" = \"localhost\" ]; then"
	locIdx := strings.Index(content, locMarker)
	if locIdx == -1 {
		t.Fatalf("failed to find localhost marker %q in script", locMarker)
	}
	catMarker := "cat <<EOF\n"
	locCatIdx := strings.Index(content[locIdx:], catMarker)
	if locCatIdx == -1 {
		t.Fatalf("failed to find localhost heredoc start in script")
	}
	locStart := locIdx + locCatIdx + len(catMarker)
	locEnd := strings.Index(content[locStart:], "\nEOF")
	if locEnd == -1 {
		t.Fatalf("failed to find localhost heredoc end in script")
	}
	rawLocalhost := content[locStart : locStart+locEnd]
	localhostTpl = strings.ReplaceAll(rawLocalhost, `\$has_subject`, "$has_subject")

	// Extract subject template
	elseMarker := "else\n    cat <<EOF\n"
	elseIdx := strings.Index(content[locStart+locEnd:], elseMarker)
	if elseIdx == -1 {
		t.Fatalf("failed to find subject heredoc start in script")
	}
	subStart := locStart + locEnd + elseIdx + len(elseMarker)
	subEnd := strings.Index(content[subStart:], "\nEOF")
	if subEnd == -1 {
		t.Fatalf("failed to find subject heredoc end in script")
	}
	rawSubject := content[subStart : subStart+subEnd]
	subjectTpl = strings.ReplaceAll(rawSubject, `\$has_subject`, "$has_subject")
	subjectTpl = strings.ReplaceAll(subjectTpl, "${subject}", "alt-backend")

	return subjectTpl, localhostTpl
}

func executeTemplateCases(t *testing.T, cases []templateTestCase) {
	t.Helper()
	for _, tc := range cases {
		err := evaluateTemplateCase(tc)
		hasErr := err != nil
		if hasErr != tc.WantErr {
			t.Errorf("[%s] error mismatch: got error=%v (hasErr=%v), wantErr=%v", tc.Name, err, hasErr, tc.WantErr)
		}
	}
}

func TestX509TemplateConstraints(t *testing.T) {
	subjectTpl, _ := extractHeredocTemplates(t)

	tests := []templateTestCase{
		{
			Name:      "subject_valid_with_localhost",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend", "localhost"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend", "localhost"},
			WantErr:   false,
		},
		{
			Name:      "subject_valid_subject_only",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			WantErr:   false,
		},
		{
			Name:      "subject_foreign_ott_sub",
			Template:  subjectTpl,
			TokenSub:  "alt-harvester",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_foreign_ott_sans",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend", "alt-harvester"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_foreign_csr_cn",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-harvester",
			CSRDNS:    []string{"alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_foreign_csr_dns",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend", "alt-harvester"},
			WantErr:   true,
		},
		{
			Name:      "subject_missing_own_dns",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"localhost"},
			WantErr:   true,
		},
		{
			Name:      "subject_csr_ip_sans",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			CSRIPs:    []string{"127.0.0.1"},
			WantErr:   true,
		},
		{
			Name:      "subject_csr_uri_sans",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			CSRURIs:   []string{"spiffe://alt/backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_csr_email_sans",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			CSREmails: []string{"admin@alt.internal"},
			WantErr:   true,
		},
		{
			Name:      "subject_duplicate_ott_sans",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend", "alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_duplicate_csr_dns",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend", "alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_too_many_ott_sans",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend", "localhost", "alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "subject_too_many_csr_dns",
			Template:  subjectTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"alt-backend"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"alt-backend", "localhost", "extra"},
			WantErr:   true,
		},
	}

	executeTemplateCases(t, tests)
}

func TestX509TemplateConstraintsLocalhost(t *testing.T) {
	_, localhostTpl := extractHeredocTemplates(t)

	tests := []templateTestCase{
		{
			Name:      "localhost_valid",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			WantErr:   false,
		},
		{
			Name:      "localhost_foreign_ott_sub",
			Template:  localhostTpl,
			TokenSub:  "alt-backend",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			WantErr:   true,
		},
		{
			Name:      "localhost_foreign_ott_sans",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost", "alt-backend"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			WantErr:   true,
		},
		{
			Name:      "localhost_foreign_csr_cn",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "alt-backend",
			CSRDNS:    []string{"localhost"},
			WantErr:   true,
		},
		{
			Name:      "localhost_foreign_csr_dns",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost", "alt-backend"},
			WantErr:   true,
		},
		{
			Name:      "localhost_duplicate_ott_sans",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost", "localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			WantErr:   true,
		},
		{
			Name:      "localhost_duplicate_csr_dns",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost", "localhost"},
			WantErr:   true,
		},
		{
			Name:      "localhost_csr_ip_sans",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			CSRIPs:    []string{"127.0.0.1"},
			WantErr:   true,
		},
		{
			Name:      "localhost_csr_uri_sans",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			CSRURIs:   []string{"spiffe://alt/localhost"},
			WantErr:   true,
		},
		{
			Name:      "localhost_csr_email_sans",
			Template:  localhostTpl,
			TokenSub:  "localhost",
			TokenSANs: []string{"localhost"},
			CSRCN:     "localhost",
			CSRDNS:    []string{"localhost"},
			CSREmails: []string{"root@localhost"},
			WantErr:   true,
		},
	}

	executeTemplateCases(t, tests)
}

func readBootstrapScript(t *testing.T) string {
	t.Helper()
	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("cannot find repo root: %v", err)
	}
	scriptPath := filepath.Join(repoRoot, "pki-agent", "scripts", "bootstrap-pki-provisioner.sh")
	// #nosec G304 -- reads fixed repo script bootstrap-pki-provisioner.sh from findRepoRoot()
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("cannot read bootstrap script %s: %v", scriptPath, err)
	}
	return string(data)
}

// The host copy of a provisioner password must be readable by the nonroot
// containers that bind-mount it, so the guard against other host users is
// the 0750 secrets directory; only the copy inside step-ca is 0400.
func TestBootstrapScript_ProvisionerPasswordModes(t *testing.T) {
	content := readBootstrapScript(t)
	for _, want := range []string{"umask 0022", "chmod 0644 \"$path\"", "chmod 0750 \"$dir\"", "chmod 0750 \"$SECRET_DIR\"", "chmod 400"} {
		if !strings.Contains(content, want) {
			t.Fatalf("bootstrap-pki-provisioner.sh must contain %q (0644 host files inside a 0750 directory, 0400 inside step-ca)", want)
		}
	}
	for _, banned := range []string{"chmod 0755", "chmod 0777", "chmod 0666", "chmod o+", "chmod a+"} {
		if strings.Contains(content, banned) {
			t.Fatalf("bootstrap-pki-provisioner.sh must not open secrets to other host users (%q)", banned)
		}
	}
}

func extractShellFunction(t *testing.T, content, name string) string {
	t.Helper()
	marker := name + "() {\n"
	start := strings.Index(content, marker)
	if start == -1 {
		t.Fatalf("function %s not found in bootstrap script", name)
	}
	end := strings.Index(content[start:], "\n}\n")
	if end == -1 {
		t.Fatalf("end of function %s not found in bootstrap script", name)
	}
	return content[start : start+end+3]
}

// Existing overly-permissive secrets directories must be tightened so 0644
// host JWK files are not readable by other host users, while stricter
// operator-set modes (such as 0700) must never be loosened.
func TestBootstrapScript_TightensExistingSecretDirWithoutLoosening(t *testing.T) {
	fn := extractShellFunction(t, readBootstrapScript(t), "ensure_host_password_file")

	run := func(t *testing.T, initialDirMode os.FileMode, existingFile bool) os.FileMode {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "secrets")
		if err := os.Mkdir(dir, initialDirMode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, initialDirMode); err != nil {
			t.Fatal(err)
		}
		pw := filepath.Join(dir, "pki-agent-example-jwk.txt")
		if existingFile {
			if err := os.WriteFile(pw, []byte("placeholder\n"), fsperm.GeneratedFile); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), "bash", "-s")
		cmd.Stdin = strings.NewReader(fn + "\nensure_host_password_file \"$TARGET_PW\"\n")
		cmd.Env = append(os.Environ(), "TARGET_PW="+pw)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ensure_host_password_file failed: %v\n%s", err, out)
		}
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()
	}

	t.Run("tightens_0755_to_0750_new_file", func(t *testing.T) {
		if got := run(t, fsperm.GeneratedDir, false); got != fsperm.PrivateDir {
			t.Fatalf("existing 0755 secrets dir mode = %04o, want %04o", got, fsperm.PrivateDir)
		}
	})

	t.Run("tightens_0755_to_0750_existing_file", func(t *testing.T) {
		if got := run(t, fsperm.GeneratedDir, true); got != fsperm.PrivateDir {
			t.Fatalf("existing 0755 secrets dir mode = %04o, want %04o", got, fsperm.PrivateDir)
		}
	})

	t.Run("keeps_0700_without_loosening", func(t *testing.T) {
		if got := run(t, fsperm.SecretDir, false); got != fsperm.SecretDir {
			t.Fatalf("existing 0700 secrets dir mode = %04o, want %04o", got, fsperm.SecretDir)
		}
	})
}
