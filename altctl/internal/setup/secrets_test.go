package setup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/alt-project/altctl/internal/fsperm"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// repoBaseComposeFile resolves compose/base.yaml from this test file's own
// location (runtime.Caller), independent of `go test`'s working directory,
// so the test is not coupled to findBaseComposeFile's cwd-walk logic (that
// logic is exercised separately by TestFindBaseComposeFile_LocatesRealFile).
func repoBaseComposeFile(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// this file: <repo>/altctl/internal/setup/secrets_test.go
	repoRoot := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	path := filepath.Join(repoRoot, "compose", "base.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("resolved compose/base.yaml does not exist at %s: %v", path, err)
	}
	return path
}

// requiredSecretsFromBaseYAML is required's ground truth: it re-derives the
// secret filename list straight from compose/base.yaml's secrets: block,
// independent of DefaultSecretSpecs/knownSecretMeta, so this test can't pass
// just because the production code and the test list drifted together.
func requiredSecretsFromBaseYAML(t *testing.T) []string {
	t.Helper()
	names, err := secretNamesFromComposeFile(repoBaseComposeFile(t))
	if err != nil {
		t.Fatalf("secretNamesFromComposeFile: %v", err)
	}
	if len(names) == 0 {
		t.Fatal("compose/base.yaml secrets: block parsed to zero names")
	}
	return names
}

// TestKnownSecretMeta_CoversEveryComposeSecret is the drift gate between
// compose/base.yaml and the provisioning table. A secret declared in compose
// with no class is the 2026-10-02 failure: nothing provisioned it, and the
// deploy only found out when the container would not start.
func TestKnownSecretMeta_CoversEveryComposeSecret(t *testing.T) {
	var unclassified []string
	for _, name := range requiredSecretsFromBaseYAML(t) {
		if _, ok := metaFor(name); !ok {
			unclassified = append(unclassified, name)
		}
	}
	if len(unclassified) > 0 {
		t.Errorf("compose/base.yaml declares secrets with no provisioning class in knownSecretMeta: %v", unclassified)
	}
}

// TestDefaultSecretSpecs_ContainsAllRequired is the regression test for the
// missing-8-secrets bug: DefaultSecretSpecs must contain every secret
// compose/base.yaml declares, each provisioned by the right class.
func TestDefaultSecretSpecs_ContainsAllRequired(t *testing.T) {
	required := requiredSecretsFromBaseYAML(t)

	specs, err := DefaultSecretSpecs()
	if err != nil {
		t.Fatalf("DefaultSecretSpecs: %v", err)
	}
	specMap := make(map[string]SecretSpec, len(specs))
	for _, s := range specs {
		specMap[s.Filename] = s
	}

	operatorProvided := map[string]bool{
		"hugging_face_token.txt":      true,
		"inoreader_client_id.txt":     true,
		"inoreader_client_secret.txt": true,
		"k6_api_token.txt":            true,
		"pushover_user_key.txt":       true,
		"pushover_token.txt":          true,
	}

	for _, name := range required {
		spec, ok := specMap[name]
		if !ok {
			t.Errorf("DefaultSecretSpecs missing secret declared in compose/base.yaml: %s", name)
			continue
		}
		want := SecretClassRandom
		switch {
		case name == backendTokenSigningKeyFile:
			want = SecretClassEd25519SigningKey
		case name == backendTokenVerifyKeyFile:
			want = SecretClassEd25519VerifyKey
		case name == vapidPrivateKeyFile:
			want = SecretClassVAPIDPrivateKey
		case name == vapidPublicKeyFile:
			want = SecretClassVAPIDPublicKey
		case operatorProvided[name]:
			want = SecretClassOperatorProvided
		case name == deadmanPingURLFile:
			want = "operator-file"
		case name == meiliSearchKeyFile:
			want = "meili-search-key"
		case strings.HasPrefix(name, "pki-agent-") && strings.HasSuffix(name, "-jwk.txt"):
			want = SecretClassPKIProvisioner
		}
		if spec.Class != want {
			t.Errorf("%s: Class = %q, want %q", name, spec.Class, want)
		}
	}
}

func TestDefaultSecretSpecs_MqhubAuthTokenRetired(t *testing.T) {
	specs, err := DefaultSecretSpecs()
	if err != nil {
		t.Fatalf("DefaultSecretSpecs: %v", err)
	}
	for _, s := range specs {
		if s.Filename == "mqhub_auth_token.txt" {
			t.Fatalf("mqhub_auth_token.txt must not be in DefaultSecretSpecs after mTLS cutover")
		}
	}
}

// TestPKIBootstrapScript_ProvisionsEveryComposeSubject guards the hand-off a
// pki-provisioner secret relies on: altctl tells the operator to run the
// bootstrap script, so that script must know every subject compose mounts a
// provisioner password for, or the instruction silently does nothing.
func TestPKIBootstrapScript_ProvisionsEveryComposeSubject(t *testing.T) {
	repoRoot := filepath.Dir(filepath.Dir(repoBaseComposeFile(t)))
	script := readFileIn(t, repoRoot, PKIBootstrapScript)

	subjects := map[string]bool{}
	inArray := false
	for _, line := range strings.Split(string(script), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "SUBJECTS=(":
			inArray = true
		case inArray && trimmed == ")":
			inArray = false
		case inArray && trimmed != "" && !strings.HasPrefix(trimmed, "#"):
			subjects[trimmed] = true
		}
	}
	if len(subjects) == 0 {
		t.Fatalf("no SUBJECTS=( ... ) array found in %s", PKIBootstrapScript)
	}

	for _, name := range requiredSecretsFromBaseYAML(t) {
		meta, ok := metaFor(name)
		if !ok || meta.Class != SecretClassPKIProvisioner {
			continue
		}
		subject := strings.TrimSuffix(strings.TrimPrefix(name, "pki-agent-"), "-jwk.txt")
		if !subjects[subject] {
			t.Errorf("compose/base.yaml mounts %s, but %s has no %q subject to create it", name, PKIBootstrapScript, subject)
		}
	}
}

// TestDefaultSecretSpecs_ExactlyMatchesBaseYAML asserts there's no drift in
// either direction: no secret base.yaml requires is missing, and no dead
// secret (removed from base.yaml, e.g. by the mTLS migration ADR-000743
// that deleted service_secret.txt) lingers in the generated list.
func TestDefaultSecretSpecs_ExactlyMatchesBaseYAML(t *testing.T) {
	required := requiredSecretsFromBaseYAML(t)
	requiredSet := make(map[string]bool, len(required))
	for _, n := range required {
		requiredSet[n] = true
	}

	specs, err := DefaultSecretSpecs()
	if err != nil {
		t.Fatalf("DefaultSecretSpecs: %v", err)
	}
	gotSet := make(map[string]bool, len(specs))
	for _, s := range specs {
		gotSet[s.Filename] = true
	}

	for name := range requiredSet {
		if !gotSet[name] {
			t.Errorf("missing from DefaultSecretSpecs: %s", name)
		}
	}
	for name := range gotSet {
		if !requiredSet[name] {
			t.Errorf("DefaultSecretSpecs has a secret not declared in compose/base.yaml (dead entry?): %s", name)
		}
	}
}

// TestDefaultSecretSpecs_NoDeadSecrets pins down the specific dead entries
// the bug report named: three phantom per-service DB passwords nothing
// reads, a dead shared-auth secret, and service_secret.txt (removed by the
// mTLS migration, ADR-000743).
func TestDefaultSecretSpecs_NoDeadSecrets(t *testing.T) {
	dead := []string{
		"pre_processor_db_password.txt",
		"tag_generator_db_password.txt",
		"search_indexer_db_password.txt",
		"auth_shared_secret.txt",
		"service_secret.txt",
	}

	specs, err := DefaultSecretSpecs()
	if err != nil {
		t.Fatalf("DefaultSecretSpecs: %v", err)
	}
	specMap := make(map[string]bool, len(specs))
	for _, s := range specs {
		specMap[s.Filename] = true
	}

	for _, name := range dead {
		if specMap[name] {
			t.Errorf("dead secret %s should not be in DefaultSecretSpecs", name)
		}
	}
}

func TestDefaultSecretSpecs_Stage3cNoRetiredSovereignBearerSecrets(t *testing.T) {
	retired := []string{
		"sovereign_event_token.txt",
		"sovereign_backend_token.txt",
		"sovereign_operator_token.txt",
		"sovereign_datahub_token.txt",
		"sovereign_harvester_token.txt",
		"sovereign_rag_token.txt",
		"sovereign_recap_token.txt",
	}

	for _, name := range retired {
		if _, ok := metaFor(name); ok {
			t.Errorf("retired sovereign bearer secret %s must be removed from knownSecretMeta", name)
		}
	}

	specs, err := DefaultSecretSpecs()
	require.NoError(t, err)

	specSet := make(map[string]bool, len(specs))
	for _, s := range specs {
		specSet[s.Filename] = true
	}
	for _, name := range retired {
		if specSet[name] {
			t.Errorf("retired sovereign bearer secret %s must not be in DefaultSecretSpecs", name)
		}
	}
	if !specSet["sovereign_admin_token.txt"] {
		t.Errorf("sovereign_admin_token.txt must remain in DefaultSecretSpecs for :9501 admin surface")
	}

	dir := t.TempDir()
	_, err = GenerateSecrets(dir, specs, false)
	require.NoError(t, err)
	for _, name := range retired {
		if _, statErr := os.Stat(filepath.Join(dir, name)); statErr == nil {
			t.Errorf("GenerateSecrets must not create retired secret %s", name)
		}
	}
	_, err = os.Stat(filepath.Join(dir, "sovereign_admin_token.txt"))
	require.NoError(t, err)
}

// TestDefaultSecretSpecs_KratosCipherSecretTruncatedTo32 guards a specific
// generation-strategy requirement Kratos enforces: the cipher secret must
// be exactly 32 characters.
func TestDefaultSecretSpecs_KratosCipherSecretTruncatedTo32(t *testing.T) {
	specs, err := DefaultSecretSpecs()
	if err != nil {
		t.Fatalf("DefaultSecretSpecs: %v", err)
	}
	for _, s := range specs {
		if s.Filename == "kratos_cipher_secret.txt" {
			if s.Truncate != 32 {
				t.Errorf("kratos_cipher_secret.txt Truncate = %d, want 32", s.Truncate)
			}
			return
		}
	}
	t.Fatal("kratos_cipher_secret.txt not found in DefaultSecretSpecs")
}

func TestDefaultSecretSpecs_OperatorProvidedSecretsNotGenerated(t *testing.T) {
	specs, err := DefaultSecretSpecs()
	if err != nil {
		t.Fatalf("DefaultSecretSpecs: %v", err)
	}

	optional := []string{
		"hugging_face_token.txt",
		"inoreader_client_id.txt",
		"inoreader_client_secret.txt",
	}

	specMap := make(map[string]SecretSpec)
	for _, s := range specs {
		specMap[s.Filename] = s
	}

	for _, name := range optional {
		spec, ok := specMap[name]
		if !ok {
			t.Errorf("missing optional secret spec: %s", name)
			continue
		}
		if spec.Class != SecretClassOperatorProvided {
			t.Errorf("optional secret %s should be operator-provided, got %q", name, spec.Class)
		}
	}
}

// TestFindBaseComposeFile_LocatesRealFile exercises the production
// cwd-walk lookup (as opposed to repoBaseComposeFile's runtime.Caller
// shortcut used elsewhere in this file) to make sure DefaultSecretSpecs'
// actual runtime path-finding works from this package's test cwd.
func TestFindBaseComposeFile_LocatesRealFile(t *testing.T) {
	path, err := findBaseComposeFile()
	if err != nil {
		t.Fatalf("findBaseComposeFile: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("findBaseComposeFile returned %s, but it doesn't exist: %v", path, err)
	}
	if filepath.Base(path) != "base.yaml" {
		t.Errorf("findBaseComposeFile returned %s, want a base.yaml path", path)
	}
}

// TestDeriveSecretSpecs_UnknownSecretFailsFast: a secret compose declares
// that altctl cannot classify must stop `altctl init`, not get random bytes.
// Random bytes are wrong for two of the three classes — a pki-agent
// provisioner password nobody registered with step-ca, or half of a keypair —
// and the service only discovers that at enrollment or signing time.
func TestDeriveSecretSpecs_UnknownSecretFailsFast(t *testing.T) {
	dir := t.TempDir()
	fakeBase := filepath.Join(dir, "base.yaml")
	content := `
secrets:
  totally_new_secret_nobody_documented_yet:
    file: ../secrets/totally_new_secret_nobody_documented_yet.txt
  postgres_password:
    file: ../secrets/postgres_password.txt
`
	if err := os.WriteFile(fakeBase, []byte(content), fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}

	specs, err := DeriveSecretSpecs(fakeBase)
	if err == nil {
		t.Fatalf("expected an error for an unclassified secret, got %d specs", len(specs))
	}
	if !strings.Contains(err.Error(), "totally_new_secret_nobody_documented_yet.txt") {
		t.Errorf("error should name the unclassified secret, got: %v", err)
	}
}

func TestDeriveSecretSpecs_RejectsInvalidSecretBasename(t *testing.T) {
	for _, badFile := range []string{"..", ".", "/"} {
		t.Run(badFile, func(t *testing.T) {
			fakeBase := filepath.Join(t.TempDir(), "base.yaml")
			content := "secrets:\n  bad:\n    file: " + badFile + "\n"
			if err := os.WriteFile(fakeBase, []byte(content), fsperm.SecretFile); err != nil {
				t.Fatal(err)
			}
			_, err := DeriveSecretSpecs(fakeBase)
			if err == nil || !strings.Contains(err.Error(), "invalid secret file path") {
				t.Fatalf("expected invalid secret file path error for %q, got %v", badFile, err)
			}
		})
	}
}

func TestDeriveSecretSpecs_PKIAgentSecretIsPKIProvisioner(t *testing.T) {
	dir := t.TempDir()
	fakeBase := filepath.Join(dir, "base.yaml")
	content := `
secrets:
  pki-agent-some-new-service-jwk:
    file: ../secrets/pki-agent-some-new-service-jwk.txt
`
	if err := os.WriteFile(fakeBase, []byte(content), fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}

	specs, err := DeriveSecretSpecs(fakeBase)
	if err != nil {
		t.Fatalf("DeriveSecretSpecs: %v", err)
	}
	if len(specs) != 1 || specs[0].Class != SecretClassPKIProvisioner {
		t.Fatalf("specs = %+v, want one pki-provisioner spec", specs)
	}
}

// TestDefaultSecretSpecs_ErrorsWhenBaseComposeFileNotFound is the C2
// regression test: DefaultSecretSpecs used to silently fall back to a
// hardcoded 3-secret list (fallbackSecretSpecs) whenever compose/base.yaml
// couldn't be located, and cmd/init.go both generated AND validated against
// that same shrunken list -- so `altctl init` reported success having
// created only 3 of the 24 required secret files. The fallback is gone:
// DefaultSecretSpecs must now return a loud error instead of a degraded
// list when it's invoked somewhere with no compose/base.yaml above it in
// the directory tree (e.g. altctl run from outside an Alt checkout).
func TestDefaultSecretSpecs_ErrorsWhenBaseComposeFileNotFound(t *testing.T) {
	t.Chdir(t.TempDir())

	specs, err := DefaultSecretSpecs()
	if err == nil {
		t.Fatalf("expected an error when compose/base.yaml cannot be found, got %d specs", len(specs))
	}
	if specs != nil {
		t.Errorf("expected nil specs alongside the error, got %v", specs)
	}
}

// TestDeriveSecretSpecs_MissingSecretsBlock exercises the error path: a
// compose file with no top-level secrets: block should fail loudly rather
// than silently return an empty spec list (which would make `altctl init`
// generate zero secrets without any indication why).
func TestDeriveSecretSpecs_MissingSecretsBlock(t *testing.T) {
	dir := t.TempDir()
	fakeBase := filepath.Join(dir, "base.yaml")
	if err := os.WriteFile(fakeBase, []byte("name: alt\nnetworks:\n  alt-network:\n"), fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}

	if _, err := DeriveSecretSpecs(fakeBase); err == nil {
		t.Error("expected an error for a compose file with no secrets: block")
	}
}

func TestGenerateSecrets_CreatesFiles(t *testing.T) {
	dir := t.TempDir()

	specs := []SecretSpec{
		{Filename: "test_password.txt", Class: SecretClassRandom, Length: 32},
		{Filename: "test_token.txt", Class: SecretClassOperatorProvided},
	}

	result, err := GenerateSecrets(dir, specs, false)
	if err != nil {
		t.Fatalf("GenerateSecrets failed: %v", err)
	}

	if len(result.Created) != 2 {
		t.Errorf("expected 2 created, got %d", len(result.Created))
	}

	// Auto-generated file should have content
	content := readFileIn(t, dir, "test_password.txt")
	if len(content) == 0 {
		t.Error("auto-generated secret should not be empty")
	}

	// Optional file should be empty
	content = readFileIn(t, dir, "test_token.txt")
	if len(content) != 0 {
		t.Error("optional secret should be empty")
	}
}

func TestGenerateSecrets_Idempotent(t *testing.T) {
	dir := t.TempDir()

	specs := []SecretSpec{
		{Filename: "test_password.txt", Class: SecretClassRandom, Length: 32},
	}

	// First run
	_, err := GenerateSecrets(dir, specs, false)
	if err != nil {
		t.Fatalf("first GenerateSecrets failed: %v", err)
	}

	// Read the generated value
	original := readFileIn(t, dir, "test_password.txt")

	// Second run - should skip
	result, err := GenerateSecrets(dir, specs, false)
	if err != nil {
		t.Fatalf("second GenerateSecrets failed: %v", err)
	}

	if len(result.Skipped) != 1 {
		t.Errorf("expected 1 skipped, got %d", len(result.Skipped))
	}

	// Value should be unchanged
	after := readFileIn(t, dir, "test_password.txt")
	if string(original) != string(after) {
		t.Error("idempotent run should not change existing secret")
	}
}

func TestGenerateSecrets_ForceOverwrites(t *testing.T) {
	dir := t.TempDir()

	specs := []SecretSpec{
		{Filename: "test_password.txt", Class: SecretClassRandom, Length: 32},
	}

	// First run
	_, _ = GenerateSecrets(dir, specs, false)
	original := readFileIn(t, dir, "test_password.txt")

	// Force run
	result, err := GenerateSecrets(dir, specs, true)
	if err != nil {
		t.Fatalf("force GenerateSecrets failed: %v", err)
	}

	if len(result.Created) != 1 {
		t.Errorf("expected 1 created (force), got %d", len(result.Created))
	}

	after := readFileIn(t, dir, "test_password.txt")
	if string(original) == string(after) {
		t.Error("force should generate a new value")
	}
}

// Compose bind-mounts a `file:`-style secret into the container with the
// host file's mode intact, and Alt's images run as nonroot (UID 65532): an
// owner-only secret reads back as empty there and the service treats it as
// "not configured" rather than failing (on koko-b that turned a 0600
// meili_master_key into MEILISEARCH_API_KEY=placeholder and 403s). The
// canonical secrets dir is also shared with a second user — the alt-prod CI
// runner stages from it over the altcfg group — so owner-only files break
// the deploy's staging step as well.
//
// The umask is forced here because os.WriteFile's perm argument is masked by
// it: without an explicit chmod, an operator running altctl under umask 077
// gets 0600 files and neither of the two readers above works.
func TestGenerateSecrets_ModeStaysReadableUnderRestrictiveUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	dir := t.TempDir()
	specs := []SecretSpec{
		{Filename: "test_password.txt", Class: SecretClassRandom, Length: 32},
		{Filename: "test_token.txt", Class: SecretClassOperatorProvided},
	}

	if _, err := GenerateSecrets(dir, specs, false); err != nil {
		t.Fatalf("GenerateSecrets failed: %v", err)
	}

	for _, spec := range specs {
		info, err := os.Stat(filepath.Join(dir, spec.Filename))
		if err != nil {
			t.Fatalf("stat %s: %v", spec.Filename, err)
		}
		if got := info.Mode().Perm(); got != 0o644 {
			t.Errorf("%s has mode %#o, want 0644", spec.Filename, got)
		}
	}
}

func TestGenerateRandomSecret_Length(t *testing.T) {
	secret, err := generateRandomSecret(32)
	if err != nil {
		t.Fatalf("generateRandomSecret failed: %v", err)
	}
	// base64 of 32 bytes = 44 chars (with padding)
	if len(secret) == 0 {
		t.Error("secret should not be empty")
	}
}

func TestGenerateRandomSecret_Unique(t *testing.T) {
	s1, _ := generateRandomSecret(32)
	s2, _ := generateRandomSecret(32)
	if s1 == s2 {
		t.Error("two generated secrets should differ")
	}
}

// A pki-provisioner password is only valid once step-ca has a provisioner
// registered with the same bytes. Writing random bytes here is how a deploy
// gets a secret file that exists, mounts, and fails at enrollment.
func TestGenerateSecrets_NeverWritesPKIProvisionerSecret(t *testing.T) {
	dir := t.TempDir()
	specs := []SecretSpec{
		{Filename: "pki-agent-alt-backend-jwk.txt", Class: SecretClassPKIProvisioner},
	}

	for _, force := range []bool{false, true} {
		result, err := GenerateSecrets(dir, specs, force)
		if err != nil {
			t.Fatalf("GenerateSecrets(force=%v): %v", force, err)
		}
		if len(result.Created) != 0 {
			t.Errorf("force=%v: pki-provisioner secret reported as created: %v", force, result.Created)
		}
		if _, err := os.Stat(filepath.Join(dir, "pki-agent-alt-backend-jwk.txt")); !os.IsNotExist(err) {
			t.Fatalf("force=%v: pki-provisioner secret file must not be created, stat err = %v", force, err)
		}
	}
}

// --force regenerates what altctl generated. It must not truncate a value
// issued outside Alt or rotate a provisioner password away from the one
// registered in step-ca.
func TestGenerateSecrets_ForceLeavesNonRandomSecretsAlone(t *testing.T) {
	dir := t.TempDir()
	// #nosec G101 -- synthetic test fixture values, not real credentials
	keep := map[string]string{
		"hugging_face_token.txt":        "hf_operator_value",
		"pki-agent-alt-backend-jwk.txt": "registered-provisioner-password",
	}
	for name, value := range keep {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), fsperm.SecretFile); err != nil {
			t.Fatal(err)
		}
	}
	specs := []SecretSpec{
		{Filename: "hugging_face_token.txt", Class: SecretClassOperatorProvided},
		{Filename: "pki-agent-alt-backend-jwk.txt", Class: SecretClassPKIProvisioner},
	}

	if _, err := GenerateSecrets(dir, specs, true); err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}
	for name, want := range keep {
		got := readFileIn(t, dir, name)
		if string(got) != want {
			t.Errorf("%s was rewritten by --force: got %q, want %q", name, got, want)
		}
	}
}

// The canonical secrets directory is staged by a second user over a shared
// group; an owner-only directory hides the 0644 files inside it.
func TestGenerateSecrets_CreatesGroupReadableDirectory(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	dir := filepath.Join(t.TempDir(), "secrets")
	specs := []SecretSpec{{Filename: "test_password.txt", Class: SecretClassRandom, Length: 32}}
	if _, err := GenerateSecrets(dir, specs, false); err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o750 {
		t.Errorf("secrets directory mode = %#o, want 0750", got)
	}
}

func TestGenerateSecrets_TightensExistingDirectoryTo0750(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	// #nosec G301 -- test intentionally creates 0755 dir to verify tightening to 0750
	if err := os.MkdirAll(dir, fsperm.GeneratedDir); err != nil {
		t.Fatal(err)
	}
	// #nosec G302 -- test intentionally sets 0755 dir mode to verify tightening to 0750
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	specs := []SecretSpec{{Filename: "test_password.txt", Class: SecretClassRandom, Length: 32}}
	if _, err := GenerateSecrets(dir, specs, false); err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o750 {
		t.Errorf("existing secrets directory mode = %#o, want 0750", got)
	}

	fileInfo, err := os.Stat(filepath.Join(dir, "test_password.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o644 {
		t.Errorf("secret file mode = %#o, want 0644", got)
	}
}

func TestFindPendingSecrets(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"filled_token.txt":           "value",
		"empty_token.txt":            "",
		"pki-agent-auth-hub-jwk.txt": "registered",
		"generated_password.txt":     "random",
	}
	for name, value := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), fsperm.SecretFile); err != nil {
			t.Fatal(err)
		}
	}
	specs := []SecretSpec{
		{Filename: "filled_token.txt", Class: SecretClassOperatorProvided},
		{Filename: "empty_token.txt", Class: SecretClassOperatorProvided},
		{Filename: "missing_token.txt", Class: SecretClassOperatorProvided},
		{Filename: "pki-agent-auth-hub-jwk.txt", Class: SecretClassPKIProvisioner},
		{Filename: "pki-agent-alt-backend-jwk.txt", Class: SecretClassPKIProvisioner},
		{Filename: "generated_password.txt", Class: SecretClassRandom},
	}

	pending, err := FindPendingSecrets(dir, specs)
	if err != nil {
		t.Fatalf("FindPendingSecrets: %v", err)
	}

	names := func(specs []SecretSpec) string {
		var out []string
		for _, s := range specs {
			out = append(out, s.Filename)
		}
		return strings.Join(out, ",")
	}
	if got := names(pending.OperatorProvided); got != "empty_token.txt,missing_token.txt" {
		t.Errorf("OperatorProvided = %s, want empty_token.txt,missing_token.txt", got)
	}
	if got := names(pending.PKIProvisioner); got != "pki-agent-alt-backend-jwk.txt" {
		t.Errorf("PKIProvisioner = %s, want pki-agent-alt-backend-jwk.txt", got)
	}
}

func TestEnvTemplate_NoInsecureKratosLiteralSecrets(t *testing.T) {
	repoRoot := filepath.Dir(filepath.Dir(repoBaseComposeFile(t)))
	data := readFileIn(t, repoRoot, ".env.template")
	content := string(data)
	for _, insecure := range []string{
		"0123456789abcdef0123456789abcdef",
		"fedcba9876543210fedcba9876543210",
	} {
		if strings.Contains(content, insecure) {
			t.Errorf(".env.template still contains insecure Kratos secret literal %q", insecure)
		}
	}
}

func TestKratosEntrypoint_RejectsInsecureOrShortSecrets(t *testing.T) {
	repoRoot := filepath.Dir(filepath.Dir(repoBaseComposeFile(t)))
	entrypoint := filepath.Join(repoRoot, "kratos", "entrypoint.sh")
	templateFile := filepath.Join(repoRoot, "kratos", "kratos_template.yml")

	// #nosec G101 -- synthetic test inputs for Kratos entrypoint secret-rejection tests
	cases := []struct {
		name         string
		cookieSecret string
		cipherSecret string
		wantErr      bool
	}{
		{
			name:         "short_cookie_secret",
			cookieSecret: "too-short-secret",
			cipherSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			wantErr:      true,
		},
		{
			name:         "short_cipher_secret",
			cookieSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			cipherSecret: "too-short-secret",
			wantErr:      true,
		},
		{
			name:         "template_hex_cookie_placeholder",
			cookieSecret: "0123456789abcdef0123456789abcdef",
			cipherSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			wantErr:      true,
		},
		{
			name:         "template_hex_cipher_placeholder",
			cookieSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			cipherSecret: "fedcba9876543210fedcba9876543210",
			wantErr:      true,
		},
		{
			name:         "change_me_cookie_placeholder",
			cookieSecret: "CHANGE_ME_GENERATE_WITH_OPENSSL_RAND_HEX_16",
			cipherSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			wantErr:      true,
		},
		{
			name:         "change_me_cipher_placeholder",
			cookieSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			cipherSecret: "CHANGE_ME_GENERATE_WITH_OPENSSL_RAND_HEX_16",
			wantErr:      true,
		},
		{
			name:         "valid_secrets",
			cookieSecret: "v1a2l3i4d5c6o7o8k9i0e1s2e3c4r5e6t7x8y9z0",
			cipherSecret: "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6",
			wantErr:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbPassFile := filepath.Join(dir, "db_pass")
			cookieFile := filepath.Join(dir, "cookie_secret")
			cipherFile := filepath.Join(dir, "cipher_secret")
			outConfig := filepath.Join(dir, "kratos.yml")

			if err := os.WriteFile(dbPassFile, []byte("db-password-for-test\n"), fsperm.SecretFile); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cookieFile, []byte(tc.cookieSecret+"\n"), fsperm.SecretFile); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cipherFile, []byte(tc.cipherSecret+"\n"), fsperm.SecretFile); err != nil {
				t.Fatal(err)
			}

			// #nosec G204 -- constant "/bin/sh" running repo kratos/entrypoint.sh without -c shell interpolation
			cmd := exec.CommandContext(t.Context(), "/bin/sh", entrypoint, "true")
			cmd.Env = append(os.Environ(),
				"KRATOS_DB_PASSWORD_FILE="+dbPassFile,
				"KRATOS_COOKIE_SECRET_FILE="+cookieFile,
				"KRATOS_CIPHER_SECRET_FILE="+cipherFile,
				"KRATOS_TEMPLATE_FILE="+templateFile,
				"KRATOS_CONFIG_FILE="+outConfig,
				"KRATOS_COOKIE_DOMAIN=",
				"KRATOS_ALLOWED_RETURN_URL_1=http://localhost:4173/sv/",
			)
			out, err := cmd.CombinedOutput()
			if tc.wantErr && err == nil {
				t.Fatalf("expected entrypoint to fail for %s, but it succeeded (output: %s)", tc.name, string(out))
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected entrypoint to succeed for %s, got err=%v (output: %s)", tc.name, err, string(out))
			}
		})
	}
}

const (
	backendTokenSigningKeyFile = "backend_token_signing_key.txt"
	backendTokenVerifyKeyFile  = "backend_token_verify_key.txt"
)

func keyPairSpecs() []SecretSpec {
	return []SecretSpec{
		{Filename: backendTokenSigningKeyFile, Class: SecretClassEd25519SigningKey, Partner: backendTokenVerifyKeyFile},
		{Filename: backendTokenVerifyKeyFile, Class: SecretClassEd25519VerifyKey, Partner: backendTokenSigningKeyFile},
	}
}

func readKeyPair(t *testing.T, dir string) (ed25519.PrivateKey, ed25519.PublicKey) {
	t.Helper()
	privPEM := readFileIn(t, dir, backendTokenSigningKeyFile)
	block, _ := pem.Decode(privPEM)
	if block == nil || block.Type != "PRIVATE KEY" {
		t.Fatalf("signing key is not a PKCS#8 PRIVATE KEY PEM block")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse PKCS#8: %v", err)
	}
	priv, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		t.Fatalf("signing key is %T, want ed25519.PrivateKey", parsed)
	}
	pubPEM := readFileIn(t, dir, backendTokenVerifyKeyFile)
	block, _ = pem.Decode(pubPEM)
	if block == nil || block.Type != "PUBLIC KEY" {
		t.Fatalf("verify key is not an SPKI PUBLIC KEY PEM block")
	}
	pubParsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("parse SPKI: %v", err)
	}
	pub, ok := pubParsed.(ed25519.PublicKey)
	if !ok {
		t.Fatalf("verify key is %T, want ed25519.PublicKey", pubParsed)
	}
	return priv, pub
}

func TestDeriveSecretSpecs_BackendTokenKeyPair(t *testing.T) {
	fakeBase := filepath.Join(t.TempDir(), "base.yaml")
	body := "secrets:\n  a:\n    file: ../secrets/" + backendTokenSigningKeyFile + "\n  b:\n    file: ../secrets/" + backendTokenVerifyKeyFile + "\n"
	if err := os.WriteFile(fakeBase, []byte(body), fsperm.SecretFile); err != nil {
		t.Fatal(err)
	}
	specs, err := DeriveSecretSpecs(fakeBase)
	if err != nil {
		t.Fatalf("DeriveSecretSpecs: %v", err)
	}
	got := map[string]SecretSpec{}
	for _, s := range specs {
		got[s.Filename] = s
	}
	sign, verify := got[backendTokenSigningKeyFile], got[backendTokenVerifyKeyFile]
	if sign.Class != SecretClassEd25519SigningKey || sign.Partner != backendTokenVerifyKeyFile {
		t.Errorf("signing spec = %+v", sign)
	}
	if verify.Class != SecretClassEd25519VerifyKey || verify.Partner != backendTokenSigningKeyFile {
		t.Errorf("verify spec = %+v", verify)
	}
}

func TestGenerateSecrets_WritesMatchingEd25519KeyPair(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	dir := t.TempDir()
	result, err := GenerateSecrets(dir, keyPairSpecs(), false)
	if err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}
	if len(result.Created) != 2 {
		t.Errorf("Created = %v, want both key files", result.Created)
	}
	priv, pub := readKeyPair(t, dir)
	if !priv.Public().(ed25519.PublicKey).Equal(pub) {
		t.Error("verify key does not match signing key")
	}
	for _, name := range []string{backendTokenSigningKeyFile, backendTokenVerifyKeyFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o644 {
			t.Errorf("%s mode = %#o, want 0644", name, got)
		}
	}
}

func TestGenerateSecrets_KeepsExistingKeyPair(t *testing.T) {
	dir := t.TempDir()
	if _, err := GenerateSecrets(dir, keyPairSpecs(), false); err != nil {
		t.Fatal(err)
	}
	before, _ := readKeyPair(t, dir)

	for _, force := range []bool{false, true} {
		result, err := GenerateSecrets(dir, keyPairSpecs(), force)
		if err != nil {
			t.Fatalf("GenerateSecrets(force=%v): %v", force, err)
		}
		if len(result.Created) != 0 || len(result.Skipped) != 2 {
			t.Errorf("force=%v: Created=%v Skipped=%v, want 0 created and 2 skipped", force, result.Created, result.Skipped)
		}
		after, _ := readKeyPair(t, dir)
		if !before.Equal(after) {
			t.Errorf("force=%v: key pair was regenerated", force)
		}
	}
}

func TestGenerateSecrets_HalfPresentKeyPairIsAnError(t *testing.T) {
	for _, present := range []string{backendTokenSigningKeyFile, backendTokenVerifyKeyFile} {
		t.Run(present, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, present)
			if err := os.WriteFile(path, []byte("existing"), fsperm.SecretFile); err != nil {
				t.Fatal(err)
			}
			if _, err := GenerateSecrets(dir, keyPairSpecs(), false); err == nil {
				t.Fatal("GenerateSecrets succeeded with a half-present key pair")
			}
			got := readFileIn(t, dir, present)
			if string(got) != "existing" {
				t.Errorf("existing key file was modified: %q", got)
			}
			for _, name := range []string{backendTokenSigningKeyFile, backendTokenVerifyKeyFile} {
				if name == present {
					continue
				}
				if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
					t.Errorf("%s was created next to a half-present pair", name)
				}
			}
		})
	}
}

func TestFindPendingSecrets_IgnoresKeyPair(t *testing.T) {
	pending, err := FindPendingSecrets(t.TempDir(), keyPairSpecs())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending.OperatorProvided) != 0 || len(pending.PKIProvisioner) != 0 {
		t.Errorf("key pair reported as pending: %+v", pending)
	}
}

func TestMetaFor_RedisStreamsCredentialsAreSplit(t *testing.T) {
	for _, name := range []string{"redis_streams_producer_password.txt", "redis_streams_consumer_password.txt"} {
		meta, ok := metaFor(name)
		if !ok || meta.Class != SecretClassRandom || meta.Length != 32 {
			t.Errorf("%s = %+v (known=%v), want random with 32 bytes", name, meta, ok)
		}
	}
	if _, ok := metaFor("redis_streams_password.txt"); ok {
		t.Error("redis_streams_password.txt must no longer be known to altctl")
	}
}

func TestEnsureEd25519KeyPair_FailedPublicWriteLeavesNeitherFile(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, root.Close()) })

	if _, err := ensureEd25519KeyPair(root, "signing.txt", "missing-subdir/verify.txt"); err == nil {
		t.Fatal("expected an error when the public key cannot be written")
	}
	if _, err := os.Lstat(filepath.Join(dir, "signing.txt")); !os.IsNotExist(err) {
		t.Errorf("private key file was left behind (lstat err = %v)", err)
	}
}

func TestEnsureEd25519KeyPair_NeverFollowsAPreexistingSymlink(t *testing.T) {
	for _, linkIsPrivate := range []bool{true, false} {
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, root.Close()) })

		target := filepath.Join(dir, "elsewhere.txt")
		link := filepath.Join(dir, "verify.txt")
		if linkIsPrivate {
			link = filepath.Join(dir, "signing.txt")
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}

		if _, err := ensureEd25519KeyPair(root, "signing.txt", "verify.txt"); err == nil {
			t.Fatalf("linkIsPrivate=%v: expected an error", linkIsPrivate)
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Errorf("linkIsPrivate=%v: the symlink target was created (lstat err = %v)", linkIsPrivate, err)
		}
	}
}

func TestGenerateSecrets_RejectsDanglingAndLiveSymlinksRandom(t *testing.T) {
	t.Run("dangling symlink outside secrets dir force=false and force=true", func(t *testing.T) {
		for _, force := range []bool{false, true} {
			name := "force=false"
			if force {
				name = "force=true"
			}
			t.Run(name, func(t *testing.T) {
				outsideDir := t.TempDir()
				danglingTarget := filepath.Join(outsideDir, "dangling_victim")
				secretsDir := t.TempDir()
				require.NoError(t, os.Symlink(danglingTarget, filepath.Join(secretsDir, "postgres_password.txt")))

				specs := []SecretSpec{{Filename: "postgres_password.txt", Class: SecretClassRandom, Length: 32}}
				res, err := GenerateSecrets(secretsDir, specs, force)
				require.Error(t, err)
				require.Nil(t, res)

				_, statErr := os.Stat(danglingTarget)
				require.ErrorIs(t, statErr, os.ErrNotExist, "GenerateSecrets must not create file through dangling symlink")
			})
		}
	})

	t.Run("live symlink outside secrets dir preserves target content and 0600 mode", func(t *testing.T) {
		for _, force := range []bool{false, true} {
			name := "force=false"
			if force {
				name = "force=true"
			}
			t.Run(name, func(t *testing.T) {
				outsideDir := t.TempDir()
				liveTarget := filepath.Join(outsideDir, "live_victim")
				require.NoError(t, os.WriteFile(liveTarget, []byte("KEEP"), fsperm.SecretFile))
				require.NoError(t, os.Chmod(liveTarget, fsperm.SecretFile))

				secretsDir := t.TempDir()
				require.NoError(t, os.Symlink(liveTarget, filepath.Join(secretsDir, "postgres_password.txt")))

				specs := []SecretSpec{{Filename: "postgres_password.txt", Class: SecretClassRandom, Length: 32}}
				res, err := GenerateSecrets(secretsDir, specs, force)
				require.Error(t, err)
				require.Nil(t, res)

				require.Equal(t, "KEEP", string(readFileIn(t, outsideDir, "live_victim")))
				fi, err := os.Stat(liveTarget)
				require.NoError(t, err)
				require.Equal(t, fsperm.SecretFile, fi.Mode().Perm())
			})
		}
	})
}

func TestGenerateSecrets_RejectsSymlinksForOperatorProvided(t *testing.T) {
	for _, dangling := range []bool{true, false} {
		for _, force := range []bool{false, true} {
			label := "live"
			if dangling {
				label = "dangling"
			}
			if force {
				label += "_force=true"
			} else {
				label += "_force=false"
			}
			t.Run(label, func(t *testing.T) {
				outsideDir := t.TempDir()
				target := filepath.Join(outsideDir, "operator_victim")
				if !dangling {
					require.NoError(t, os.WriteFile(target, []byte("OPERATOR_SECRET"), fsperm.SecretFile))
					require.NoError(t, os.Chmod(target, fsperm.SecretFile))
				}

				secretsDir := t.TempDir()
				require.NoError(t, os.Symlink(target, filepath.Join(secretsDir, "hugging_face_token.txt")))

				specs := []SecretSpec{{Filename: "hugging_face_token.txt", Class: SecretClassOperatorProvided}}
				res, err := GenerateSecrets(secretsDir, specs, force)
				require.Error(t, err)
				require.Nil(t, res)

				if dangling {
					_, statErr := os.Stat(target)
					require.ErrorIs(t, statErr, os.ErrNotExist)
				} else {
					require.Equal(t, "OPERATOR_SECRET", string(readFileIn(t, outsideDir, "operator_victim")))
					fi, err := os.Stat(target)
					require.NoError(t, err)
					require.Equal(t, fsperm.SecretFile, fi.Mode().Perm())
				}
			})
		}
	}
}

func TestGenerateSecrets_RejectsSymlinksForEd25519KeyPair(t *testing.T) {
	type keyLinkCase struct {
		name        string
		privSymlink bool
		pubSymlink  bool
		dangling    bool
	}
	cases := []keyLinkCase{
		{name: "dangling priv symlink", privSymlink: true, dangling: true},
		{name: "dangling pub symlink", pubSymlink: true, dangling: true},
		{name: "live priv symlink", privSymlink: true, dangling: false},
		{name: "live pub symlink", pubSymlink: true, dangling: false},
		{name: "both live symlinks", privSymlink: true, pubSymlink: true, dangling: false},
	}

	for _, tc := range cases {
		for _, force := range []bool{false, true} {
			name := tc.name + "_force=false"
			if force {
				name = tc.name + "_force=true"
			}
			t.Run(name, func(t *testing.T) {
				outsideDir := t.TempDir()
				privOutside := filepath.Join(outsideDir, "priv_victim")
				pubOutside := filepath.Join(outsideDir, "pub_victim")
				if !tc.dangling {
					if tc.privSymlink {
						require.NoError(t, os.WriteFile(privOutside, []byte("PRIV_KEEP"), fsperm.SecretFile))
						require.NoError(t, os.Chmod(privOutside, fsperm.SecretFile))
					}
					if tc.pubSymlink {
						require.NoError(t, os.WriteFile(pubOutside, []byte("PUB_KEEP"), fsperm.SecretFile))
						require.NoError(t, os.Chmod(pubOutside, fsperm.SecretFile))
					}
				}

				secretsDir := t.TempDir()
				if tc.privSymlink {
					require.NoError(t, os.Symlink(privOutside, filepath.Join(secretsDir, backendTokenSigningKeyFile)))
				}
				if tc.pubSymlink {
					require.NoError(t, os.Symlink(pubOutside, filepath.Join(secretsDir, backendTokenVerifyKeyFile)))
				}

				res, err := GenerateSecrets(secretsDir, keyPairSpecs(), force)
				require.Error(t, err)
				require.Nil(t, res)

				if tc.privSymlink {
					if tc.dangling {
						_, statErr := os.Stat(privOutside)
						require.ErrorIs(t, statErr, os.ErrNotExist)
					} else {
						require.Equal(t, "PRIV_KEEP", string(readFileIn(t, outsideDir, "priv_victim")))
					}
				}
				if tc.pubSymlink {
					if tc.dangling {
						_, statErr := os.Stat(pubOutside)
						require.ErrorIs(t, statErr, os.ErrNotExist)
					} else {
						require.Equal(t, "PUB_KEEP", string(readFileIn(t, outsideDir, "pub_victim")))
					}
				}
			})
		}
	}
}

func TestGenerateSecrets_RejectsNonRegularTargetsAndEscapingFilenames(t *testing.T) {
	t.Run("directory at secret target rejected for force=false and force=true", func(t *testing.T) {
		for _, force := range []bool{false, true} {
			secretsDir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(secretsDir, "postgres_password.txt"), fsperm.SecretDir))

			specs := []SecretSpec{{Filename: "postgres_password.txt", Class: SecretClassRandom, Length: 32}}
			res, err := GenerateSecrets(secretsDir, specs, force)
			require.Error(t, err)
			require.Nil(t, res)
		}
	})

	t.Run("escaping or multi-segment filenames rejected", func(t *testing.T) {
		badNames := []string{"../escape.txt", "sub/secret.txt", "/etc/passwd", ".", "..", "", "a\\b.txt"}
		for _, bad := range badNames {
			t.Run(bad, func(t *testing.T) {
				parentDir := t.TempDir()
				secretsDir := filepath.Join(parentDir, "secrets")
				specs := []SecretSpec{{Filename: bad, Class: SecretClassRandom, Length: 32}}
				res, err := GenerateSecrets(secretsDir, specs, false)
				require.Error(t, err)
				require.Nil(t, res)

				_, statErr := os.Stat(filepath.Join(parentDir, "escape.txt"))
				require.ErrorIs(t, statErr, os.ErrNotExist)
			})
		}
	})

	t.Run("escaping partner filename rejected for Ed25519 key pair", func(t *testing.T) {
		parentDir := t.TempDir()
		secretsDir := filepath.Join(parentDir, "secrets")
		specs := []SecretSpec{
			{Filename: backendTokenSigningKeyFile, Class: SecretClassEd25519SigningKey, Partner: "../escape_pub.txt"},
		}
		res, err := GenerateSecrets(secretsDir, specs, false)
		require.Error(t, err)
		require.Nil(t, res)

		_, statErr := os.Stat(filepath.Join(parentDir, "escape_pub.txt"))
		require.ErrorIs(t, statErr, os.ErrNotExist)
	})
}

const (
	vapidPrivateKeyFile = "vapid_private_key.txt"
	vapidPublicKeyFile  = "vapid_public_key.txt"
)

func vapidKeyPairSpecs() []SecretSpec {
	return []SecretSpec{
		{Filename: vapidPrivateKeyFile, Class: SecretClassVAPIDPrivateKey, Partner: vapidPublicKeyFile},
		{Filename: vapidPublicKeyFile, Class: SecretClassVAPIDPublicKey, Partner: vapidPrivateKeyFile},
	}
}

func assertValidVAPIDKeyPair(t *testing.T, dir string) (string, string) {
	t.Helper()
	privB64 := string(readFileIn(t, dir, vapidPrivateKeyFile))
	pubB64 := string(readFileIn(t, dir, vapidPublicKeyFile))

	rawPriv, err := base64.RawURLEncoding.DecodeString(privB64)
	if err != nil {
		t.Fatalf("decode VAPID private key (%q): %v", privB64, err)
	}
	if len(rawPriv) != 32 {
		t.Fatalf("VAPID private key length = %d, want 32", len(rawPriv))
	}

	rawPub, err := base64.RawURLEncoding.DecodeString(pubB64)
	if err != nil {
		t.Fatalf("decode VAPID public key (%q): %v", pubB64, err)
	}
	if len(rawPub) != 65 {
		t.Fatalf("VAPID public key length = %d, want 65", len(rawPub))
	}

	ecdsaPriv, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), rawPriv)
	if err != nil {
		t.Fatalf("ecdsa.ParseRawPrivateKey(P256): %v", err)
	}
	derivedPub, err := ecdsaPriv.PublicKey.Bytes()
	if err != nil {
		t.Fatalf("ecdsaPriv.PublicKey.Bytes(): %v", err)
	}
	if !bytes.Equal(rawPub, derivedPub) {
		t.Fatalf("VAPID public key bytes do not match private key's public point")
	}
	return privB64, pubB64
}

func TestGenerateSecrets_WritesMatchingVAPIDKeyPair(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	dir := t.TempDir()
	result, err := GenerateSecrets(dir, vapidKeyPairSpecs(), false)
	if err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}
	if len(result.Created) != 2 {
		t.Errorf("Created = %v, want both VAPID key files", result.Created)
	}

	assertValidVAPIDKeyPair(t, dir)

	for _, name := range []string{vapidPrivateKeyFile, vapidPublicKeyFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o644 {
			t.Errorf("%s mode = %#o, want 0644", name, got)
		}
	}
}

func TestGenerateSecrets_PopulatesEmptyVAPIDPlaceholders(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, vapidPrivateKeyFile), nil, fsperm.SecretFile))
	require.NoError(t, os.WriteFile(filepath.Join(dir, vapidPublicKeyFile), nil, fsperm.SecretFile))

	result, err := GenerateSecrets(dir, vapidKeyPairSpecs(), false)
	if err != nil {
		t.Fatalf("GenerateSecrets: %v", err)
	}
	if len(result.Created) != 2 {
		t.Errorf("Created = %v, want both VAPID key files populated", result.Created)
	}
	assertValidVAPIDKeyPair(t, dir)
}

func TestGenerateSecrets_KeepsExistingVAPIDKeyPair(t *testing.T) {
	dir := t.TempDir()
	if _, err := GenerateSecrets(dir, vapidKeyPairSpecs(), false); err != nil {
		t.Fatal(err)
	}
	beforePriv, beforePub := assertValidVAPIDKeyPair(t, dir)

	for _, force := range []bool{false, true} {
		result, err := GenerateSecrets(dir, vapidKeyPairSpecs(), force)
		if err != nil {
			t.Fatalf("GenerateSecrets(force=%v): %v", force, err)
		}
		if len(result.Created) != 0 || len(result.Skipped) != 2 {
			t.Errorf("force=%v: Created=%v Skipped=%v, want 0 created and 2 skipped", force, result.Created, result.Skipped)
		}
		afterPriv, afterPub := assertValidVAPIDKeyPair(t, dir)
		if afterPriv != beforePriv || afterPub != beforePub {
			t.Errorf("force=%v: VAPID key pair was overwritten", force)
		}
	}
}

func TestGenerateSecrets_HalfPopulatedVAPIDKeyPairIsAnError(t *testing.T) {
	for _, present := range []string{vapidPrivateKeyFile, vapidPublicKeyFile} {
		t.Run(present, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, present), []byte("existing-value"), fsperm.SecretFile))

			if _, err := GenerateSecrets(dir, vapidKeyPairSpecs(), false); err == nil {
				t.Fatal("GenerateSecrets succeeded with half-populated VAPID pair")
			}
			got := readFileIn(t, dir, present)
			if string(got) != "existing-value" {
				t.Errorf("existing VAPID file was modified: %q", got)
			}
		})
	}
}

func TestFindPendingSecrets_IgnoresVAPIDKeyPair(t *testing.T) {
	pending, err := FindPendingSecrets(t.TempDir(), vapidKeyPairSpecs())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending.OperatorProvided) != 0 || len(pending.PKIProvisioner) != 0 {
		t.Errorf("VAPID key pair reported as pending: %+v", pending)
	}
}

const (
	meiliMasterKeyFile = "meili_master_key.txt"
	meiliSearchKeyFile = "meili_search_key.txt"
)

// registeredSearchKeyUID is the uid quickstart registers in Meilisearch.
const registeredSearchKeyUID = "b7f1c3a2-5d64-4e0b-9a57-2c8e6d1f0a43"

// registeredSearchKey is the value Meilisearch gives a key: HMAC-SHA256(master, uid).
func registeredSearchKey(master string) string {
	mac := hmac.New(sha256.New, []byte(master))
	mac.Write([]byte(registeredSearchKeyUID))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestQuickstartRegistersTheSearchKeyUIDInitDerivesFrom(t *testing.T) {
	repoRoot := filepath.Dir(filepath.Dir(repoBaseComposeFile(t)))
	script, err := os.ReadFile(filepath.Join(repoRoot, "scripts", "quickstart-meilisearch-inner.sh")) // #nosec G304 -- repo-relative test input
	require.NoError(t, err)
	require.Contains(t, string(script), "\nSEARCH_KEY_UID=\""+registeredSearchKeyUID+"\"\n")
}

func meiliSpecs(t *testing.T) []SecretSpec {
	t.Helper()
	specs, err := specsFromNames([]string{meiliSearchKeyFile, meiliMasterKeyFile})
	require.NoError(t, err)
	return specs
}

func writeSecretFixture(t *testing.T, dir, name, value string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(value), fsperm.SecretFile))
}

func readSecretFixture(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- test temp dir
	require.NoError(t, err)
	return string(data)
}

// A random search key matches no key Meilisearch knows, so every article
// search on a fresh clone was refused with 403.
func TestGenerateSecrets_SearchKeyMatchesTheKeyMeilisearchRegisters(t *testing.T) {
	dir := t.TempDir()

	_, err := GenerateSecrets(dir, meiliSpecs(t), false)
	require.NoError(t, err)

	master := readSecretFixture(t, dir, meiliMasterKeyFile)
	require.Equal(t, registeredSearchKey(master), readSecretFixture(t, dir, meiliSearchKeyFile))
}

func TestGenerateSecrets_SearchKeyIgnoresTrailingNewlineInMasterKey(t *testing.T) {
	dir := t.TempDir()
	writeSecretFixture(t, dir, meiliMasterKeyFile, "operator-chosen-master-key\n")

	_, err := GenerateSecrets(dir, meiliSpecs(t), false)
	require.NoError(t, err)

	require.Equal(t, registeredSearchKey("operator-chosen-master-key"), readSecretFixture(t, dir, meiliSearchKeyFile))
}

func TestGenerateSecrets_ReplacesUnusableRandomSearchKey(t *testing.T) {
	dir := t.TempDir()
	unusable, err := generateRandomSecret(32)
	require.NoError(t, err)
	writeSecretFixture(t, dir, meiliMasterKeyFile, "existing-master-key")
	writeSecretFixture(t, dir, meiliSearchKeyFile, unusable)

	_, err = GenerateSecrets(dir, meiliSpecs(t), false)
	require.NoError(t, err)

	require.Equal(t, "existing-master-key", readSecretFixture(t, dir, meiliMasterKeyFile))
	require.Equal(t, registeredSearchKey("existing-master-key"), readSecretFixture(t, dir, meiliSearchKeyFile))
}

func TestGenerateSecrets_KeepsSearchKeyTheOperatorTookFromMeilisearch(t *testing.T) {
	dir := t.TempDir()
	fromMeilisearch := strings.Repeat("0a", 32)
	writeSecretFixture(t, dir, meiliMasterKeyFile, "existing-master-key")
	writeSecretFixture(t, dir, meiliSearchKeyFile, fromMeilisearch+"\n")

	_, err := GenerateSecrets(dir, meiliSpecs(t), false)
	require.NoError(t, err)

	require.Equal(t, fromMeilisearch+"\n", readSecretFixture(t, dir, meiliSearchKeyFile))
}

func TestGenerateSecrets_ForceRotatesSearchKeyWithMasterKey(t *testing.T) {
	dir := t.TempDir()
	_, err := GenerateSecrets(dir, meiliSpecs(t), false)
	require.NoError(t, err)
	before := readSecretFixture(t, dir, meiliSearchKeyFile)

	_, err = GenerateSecrets(dir, meiliSpecs(t), true)
	require.NoError(t, err)

	after := readSecretFixture(t, dir, meiliSearchKeyFile)
	require.NotEqual(t, before, after)
	require.Equal(t, registeredSearchKey(readSecretFixture(t, dir, meiliMasterKeyFile)), after)
}

const deadmanPingURLFile = "deadman_ping_url.txt"

// A secret declared only in a stack's own compose file was never created, so
// that stack could not start on a fresh clone.
func TestDefaultSecretSpecs_CoversEverySecretTheAggregateDeclares(t *testing.T) {
	composeDir := filepath.Dir(repoBaseComposeFile(t))
	data, err := os.ReadFile(filepath.Join(composeDir, "compose.yaml")) // #nosec G304 -- repo-relative test input
	require.NoError(t, err)
	var aggregate struct {
		Include []string `yaml:"include"`
	}
	require.NoError(t, yaml.Unmarshal(data, &aggregate))
	require.NotEmpty(t, aggregate.Include)

	specs, err := DefaultSecretSpecs()
	require.NoError(t, err)
	provisioned := map[string]bool{}
	for _, spec := range specs {
		provisioned[spec.Filename] = true
	}

	for _, file := range aggregate.Include {
		stackData, err := os.ReadFile(filepath.Join(composeDir, file)) // #nosec G304 -- repo-relative test input
		require.NoError(t, err)
		var stack struct {
			Secrets map[string]secretFileEntry `yaml:"secrets"`
		}
		require.NoError(t, yaml.Unmarshal(stackData, &stack))
		for name, entry := range stack.Secrets {
			if !provisioned[filepath.Base(entry.File)] {
				t.Errorf("%s declares secret %s, which altctl init neither creates nor reports", file, name)
			}
		}
	}
}

// An empty heartbeat URL would let Alertmanager start with a watchdog that
// goes nowhere, so init reports the file instead of creating a placeholder.
func TestGenerateSecrets_ReportsMissingHeartbeatURLWithoutPlaceholder(t *testing.T) {
	dir := t.TempDir()
	specs, err := specsFromNames([]string{deadmanPingURLFile})
	require.NoError(t, err)

	result, err := GenerateSecrets(dir, specs, true)
	require.NoError(t, err)
	require.Empty(t, result.Created)
	require.NoFileExists(t, filepath.Join(dir, deadmanPingURLFile))

	pending, err := FindPendingSecrets(dir, specs)
	require.NoError(t, err)
	require.Len(t, pending.OperatorProvided, 1)
}
