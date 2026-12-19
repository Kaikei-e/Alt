package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"knowledge-sovereign/gateway/authgw"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"knowledge-sovereign/internal/fsperm"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTempTokenFile(t *testing.T, filename, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, filename)
	require.NoError(t, os.WriteFile(path, []byte(content), fsperm.SecretFile))
	return path
}

func setupTempMTLSCerts(t *testing.T) (certPath, keyPath, caPath string, caCertPEM []byte, serverTLS *tls.Config) {
	t.Helper()
	dir := t.TempDir()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: "test-alt-ca",
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}

	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	require.NoError(t, err)

	caCertPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caPath = filepath.Join(dir, "ca-bundle.pem")
	require.NoError(t, os.WriteFile(caPath, caCertPEM, fsperm.SecretFile))

	// Client certificate (knowledge-sovereign)
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject: pkix.Name{
			CommonName: "knowledge-sovereign",
		},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}

	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caTemplate, &clientKey.PublicKey, caKey)
	require.NoError(t, err)

	certPath = filepath.Join(dir, "svc-cert.pem")
	clientCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})
	require.NoError(t, os.WriteFile(certPath, clientCertPEM, fsperm.SecretFile))

	clientKeyBytes, err := x509.MarshalECPrivateKey(clientKey)
	require.NoError(t, err)
	keyPath = filepath.Join(dir, "svc-key.pem")
	clientKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: clientKeyBytes})
	require.NoError(t, os.WriteFile(keyPath, clientKeyPEM, fsperm.SecretFile))

	// Server certificate (for mock auth-hub in tests)
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	serverTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject: pkix.Name{
			CommonName: "auth-hub",
		},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback},
		DNSNames:              []string{"localhost", "auth-hub"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}

	serverDER, err := x509.CreateCertificate(rand.Reader, serverTemplate, caTemplate, &serverKey.PublicKey, caKey)
	require.NoError(t, err)

	serverCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	serverKeyBytes, err := x509.MarshalECPrivateKey(serverKey)
	require.NoError(t, err)
	serverKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: serverKeyBytes})

	serverCert, err := tls.X509KeyPair(serverCertPEM, serverKeyPEM)
	require.NoError(t, err)

	clientCAPool := x509.NewCertPool()
	require.True(t, clientCAPool.AppendCertsFromPEM(caCertPEM))

	serverTLS = &tls.Config{
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    clientCAPool,
	}

	t.Setenv("MTLS_CERT_FILE", certPath)
	t.Setenv("MTLS_KEY_FILE", keyPath)
	t.Setenv("MTLS_CA_FILE", caPath)

	return certPath, keyPath, caPath, caCertPEM, serverTLS
}

func TestLoadPolicy_Success(t *testing.T) {
	tok1 := writeTempTokenFile(t, "tok1", "backend-service-super-secret-token-12345")
	tok2 := writeTempTokenFile(t, "tok2", "recap-service-super-secret-token-67890")

	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "alt-backend",
				"token_file": "` + tok1 + `",
				"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints"],
				"allowed_events": ["ArticleCreated"],
				"require_user_token": true,
				"allow_system_scope": false
			},
			{
				"name": "recap-worker",
				"token_file": "` + tok2 + `",
				"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/AppendKnowledgeEvent"],
				"allowed_events": ["recap.topic_snapshotted.v1"],
				"require_user_token": false,
				"allow_system_scope": false
			}
		]
	}`

	policyFile := writeTempTokenFile(t, "policy.json", policyJSON)
	policy, err := LoadPolicyFile(policyFile)
	require.NoError(t, err)
	require.NotNil(t, policy)
	require.Len(t, policy.Services, 2)

	svc1 := policy.FindServiceByName("alt-backend")
	require.NotNil(t, svc1)
	assert.Equal(t, "backend-service-super-secret-token-12345", svc1.Token)
	assert.True(t, svc1.AllowedMethods["/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints"])
	assert.True(t, svc1.AllowedEvents["ArticleCreated"])
	assert.True(t, svc1.RequireUserToken)
	assert.False(t, svc1.AllowSystemScope)

	svc2 := policy.FindServiceByName("recap-worker")
	require.NotNil(t, svc2)
	assert.Equal(t, "recap-service-super-secret-token-67890", svc2.Token)
	assert.True(t, svc2.AllowedEvents["recap.topic_snapshotted.v1"])
}

func TestLoadPolicy_ExampleFixtureValid(t *testing.T) {
	data, err := os.ReadFile("fixtures/event_auth_policy.example.json")
	require.NoError(t, err, "example fixture must exist in owned config fixtures")

	// Create temp mock secrets so the example file paths or token references resolve
	dir := t.TempDir()
	backendTok := filepath.Join(dir, "backend_tok")
	operatorTok := filepath.Join(dir, "operator_tok")
	recapTok := filepath.Join(dir, "recap_tok")
	ragTok := filepath.Join(dir, "rag_tok")
	datahubTok := filepath.Join(dir, "datahub_tok")
	harvesterTok := filepath.Join(dir, "harvester_tok")

	require.NoError(t, os.WriteFile(backendTok, []byte("backend-sovereign-token-length-24-plus"), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(operatorTok, []byte("operator-sovereign-token-24-plus-xyz"), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(recapTok, []byte("recap-sovereign-token-length-24-plus-xyz"), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(ragTok, []byte("rag-orchestrator-sovereign-token-24-plus"), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(datahubTok, []byte("datahub-sovereign-token-length-24-plus-1"), fsperm.SecretFile))
	require.NoError(t, os.WriteFile(harvesterTok, []byte("harvester-sovereign-token-24-plus-xyz"), fsperm.SecretFile))

	// Replace the /run/secrets paths with test temp paths for validation
	substituted := string(data)
	substituted = replaceSecretPath(substituted, "/run/secrets/sovereign_backend_token", backendTok)
	substituted = replaceSecretPath(substituted, "/run/secrets/sovereign_operator_token", operatorTok)
	substituted = replaceSecretPath(substituted, "/run/secrets/sovereign_recap_token", recapTok)
	substituted = replaceSecretPath(substituted, "/run/secrets/sovereign_rag_token", ragTok)
	substituted = replaceSecretPath(substituted, "/run/secrets/sovereign_datahub_token", datahubTok)
	substituted = replaceSecretPath(substituted, "/run/secrets/sovereign_harvester_token", harvesterTok)

	testPolicyFile := filepath.Join(dir, "test_policy.json")
	// #nosec G703 -- test writes temporary policy file inside t.TempDir()
	require.NoError(t, os.WriteFile(testPolicyFile, []byte(substituted), fsperm.SecretFile))

	pol, err := LoadPolicyFile(testPolicyFile)
	require.NoError(t, err)
	assert.Len(t, pol.Services, 5)
	assert.Nil(t, pol.FindServiceByName("harvester"))
	assert.Nil(t, pol.FindServiceByName("operator"))
	assert.NotNil(t, pol.FindServiceByName("alt-harvester"))

	recapSvc := pol.FindServiceByName("recap-worker")
	require.NotNil(t, recapSvc)
	assert.True(t, recapSvc.AllowedEvents["recap.topic_snapshotted.v1"])
	assert.True(t, recapSvc.AllowedEvents["reading.theme_version_created.v1"])
	assert.False(t, recapSvc.AllowedEvents["recap.evening_pulse_generated.v1"])
	assert.True(t, recapSvc.AllowedMethods["/services.sovereign.v1.KnowledgeSovereignService/ListReadingSourcesInWindow"])

	backendSvc := pol.FindServiceByName("alt-backend")
	require.NotNil(t, backendSvc)
	assert.True(t, backendSvc.AllowedEvents["reading.theme_opened.v1"])
	assert.True(t, backendSvc.AllowedMethods["/services.sovereign.v1.KnowledgeSovereignService/ListReadingThemes"])
}

func TestProductionPolicy_Stage3aPrincipalBoundaryAndRename(t *testing.T) {
	expectedOperatorRPCs := []string{
		"/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion",
		"/services.sovereign.v1.KnowledgeSovereignService/GetProjectionCheckpoint",
		"/services.sovereign.v1.KnowledgeSovereignService/GetProjectionFreshness",
		"/services.sovereign.v1.KnowledgeSovereignService/ListBackfillJobs",
		"/services.sovereign.v1.KnowledgeSovereignService/GetProjectionLag",
		"/services.sovereign.v1.KnowledgeSovereignService/CreateProjectionAudit",
		"/services.sovereign.v1.KnowledgeSovereignService/GetReprojectRun",
		"/services.sovereign.v1.KnowledgeSovereignService/ListReprojectRuns",
		"/services.sovereign.v1.KnowledgeSovereignService/CompareProjections",
		"/services.sovereign.v1.KnowledgeSovereignService/UpdateReprojectRun",
		"/services.sovereign.v1.KnowledgeSovereignService/ActivateProjectionVersion",
		"/services.sovereign.v1.KnowledgeSovereignService/UpdateProjectionCheckpoint",
		"/services.sovereign.v1.KnowledgeSovereignService/GetBackfillJob",
		"/services.sovereign.v1.KnowledgeSovereignService/UpdateBackfillJob",
	}

	prodData, err := os.ReadFile(filepath.Join("..", "..", "config", "event-auth-policy.json"))
	require.NoError(t, err)
	exampleData, err := os.ReadFile("fixtures/event_auth_policy.example.json")
	require.NoError(t, err)

	cases := []struct {
		name string
		data []byte
	}{
		{name: "event-auth-policy.json", data: prodData},
		{name: "event_auth_policy.example.json", data: exampleData},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var pol struct {
				Services []struct {
					Name                   string   `json:"name"`
					AllowedMethods         []string `json:"allowed_methods"`
					AllowedEvents          []string `json:"allowed_events"`
					RequireUserToken       bool     `json:"require_user_token"`
					AllowSystemScope       bool     `json:"allow_system_scope"`
					UserTokenExemptMethods []string `json:"user_token_exempt_methods"`
					UserTokenExemptEvents  []string `json:"user_token_exempt_events"`
				} `json:"services"`
			}
			require.NoError(t, json.Unmarshal(tc.data, &pol))

			names := make([]string, 0, len(pol.Services))
			for _, svc := range pol.Services {
				names = append(names, svc.Name)
			}
			assert.Contains(t, names, "alt-harvester")
			assert.NotContains(t, names, "harvester")
			assert.NotContains(t, names, "operator")
			assert.ElementsMatch(t, []string{
				"alt-backend",
				"alt-data-hub",
				"alt-harvester",
				"rag-orchestrator",
				"recap-worker",
			}, names)

			var backendFound, harvesterFound bool
			for _, svc := range pol.Services {
				switch svc.Name {
				case "alt-backend":
					backendFound = true
					assert.True(t, svc.RequireUserToken)
					assert.False(t, svc.AllowSystemScope)
					for _, rpc := range expectedOperatorRPCs {
						assert.Contains(t, svc.AllowedMethods, rpc)
					}
					assert.ElementsMatch(t, expectedOperatorRPCs, svc.UserTokenExemptMethods)
					assert.Contains(t, svc.AllowedEvents, "ArticleUrlBackfilled")
					assert.ElementsMatch(t, []string{"ArticleUrlBackfilled"}, svc.UserTokenExemptEvents)
				case "alt-harvester":
					harvesterFound = true
					assert.False(t, svc.RequireUserToken)
					assert.True(t, svc.AllowSystemScope)
					assert.Contains(t, svc.AllowedEvents, "ArticleCreated")
				}
			}
			require.True(t, backendFound)
			require.True(t, harvesterFound)
		})
	}
}

func TestLoadPolicy_OptionalTokenFile(t *testing.T) {
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "alt-backend",
				"allowed_methods": [
					"/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion",
					"/services.sovereign.v1.KnowledgeSovereignService/AppendKnowledgeEvent"
				],
				"allowed_events": ["ArticleUrlBackfilled"],
				"require_user_token": true,
				"user_token_exempt_methods": [
					"/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion"
				],
				"user_token_exempt_events": ["ArticleUrlBackfilled"],
				"allow_system_scope": false
			}
		]
	}`

	policyFile := writeTempTokenFile(t, "policy_no_token.json", policyJSON)
	pol, err := LoadPolicyFile(policyFile)
	require.NoError(t, err)
	svc := pol.FindServiceByName("alt-backend")
	require.NotNil(t, svc)
	assert.Empty(t, svc.Token)
	assert.True(t, svc.UserTokenExemptMethods["/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion"])
	assert.True(t, svc.UserTokenExemptEvents["ArticleUrlBackfilled"])
}

// alt-data-hub's article ingestion appends ArticleCreated and refuses to
// acknowledge the write when sovereign denies it.
func TestProductionPolicy_DataHubMayAppendArticleCreated(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "event-auth-policy.json"))
	require.NoError(t, err)

	var pol struct {
		Services []struct {
			Name          string   `json:"name"`
			AllowedEvents []string `json:"allowed_events"`
		} `json:"services"`
	}
	require.NoError(t, json.Unmarshal(data, &pol))

	var events []string
	for _, svc := range pol.Services {
		if svc.Name == "alt-data-hub" {
			events = svc.AllowedEvents
		}
	}
	assert.Contains(t, events, "ArticleCreated")
}

// recap-worker may no longer append recap.evening_pulse_generated.v1 after Evening Pulse retirement.
func TestProductionPolicy_RecapWorkerMayNotAppendEveningPulseGenerated(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "event-auth-policy.json"))
	require.NoError(t, err)

	var pol struct {
		Services []struct {
			Name           string   `json:"name"`
			AllowedMethods []string `json:"allowed_methods"`
			AllowedEvents  []string `json:"allowed_events"`
		} `json:"services"`
	}
	require.NoError(t, json.Unmarshal(data, &pol))

	const eventType = "recap.evening_pulse_generated.v1"

	var recapFound bool
	for _, svc := range pol.Services {
		if svc.Name == "recap-worker" {
			recapFound = true
		}
		assert.NotContains(t, svc.AllowedEvents, eventType,
			"service %s must not be allowed to append %s", svc.Name, eventType)
	}
	require.True(t, recapFound, "recap-worker service entry must exist in production policy")
}

func TestProductionPolicy_AltBackendMayAppendReadingEvents(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "event-auth-policy.json"))
	require.NoError(t, err)

	var pol AuthPolicy
	require.NoError(t, json.Unmarshal(data, &pol))

	backendReadingEvents := []string{
		"reading.surface_viewed.v1",
		"reading.reached_end.v1",
		"reading.session_ended.v1",
		"reading.opened.v1",
		"reading.queued.v1",
		"reading.unqueued.v1",
		"reading.theme_opened.v1",
	}
	backendOnlyReadingMethods := []string{
		"/services.sovereign.v1.KnowledgeSovereignService/GetReadingQueue",
		"/services.sovereign.v1.KnowledgeSovereignService/CountReadingSourcesSince",
		"/services.sovereign.v1.KnowledgeSovereignService/ListReadingThemes",
	}
	const listReadingSourcesMethod = "/services.sovereign.v1.KnowledgeSovereignService/ListReadingSourcesInWindow"
	const themeVersionCreatedEvent = "reading.theme_version_created.v1"

	var backendFound, recapFound bool
	var listReadingSourcesCallers []string
	var themeVersionCreators []string
	for _, svc := range pol.Services {
		for _, m := range svc.RawAllowedMethods {
			if m == listReadingSourcesMethod {
				listReadingSourcesCallers = append(listReadingSourcesCallers, svc.Name)
			}
		}
		for _, ev := range svc.RawAllowedEvents {
			if ev == themeVersionCreatedEvent {
				themeVersionCreators = append(themeVersionCreators, svc.Name)
			}
		}
		if svc.Name == "alt-backend" {
			backendFound = true
			assert.True(t, svc.RequireUserToken, "alt-backend must require a user token")
			assert.False(t, svc.AllowSystemScope, "alt-backend must not allow system scope")
			for _, ev := range backendReadingEvents {
				assert.Contains(t, svc.RawAllowedEvents, ev)
			}
			for _, m := range backendOnlyReadingMethods {
				assert.Contains(t, svc.RawAllowedMethods, m)
			}
		} else {
			for _, ev := range backendReadingEvents {
				assert.NotContains(t, svc.RawAllowedEvents, ev,
					"service %s must not be allowed to append %s", svc.Name, ev)
			}
			for _, m := range backendOnlyReadingMethods {
				assert.NotContains(t, svc.RawAllowedMethods, m,
					"service %s must not be allowed to call %s", svc.Name, m)
			}
		}
		if svc.Name == "recap-worker" {
			recapFound = true
			assert.False(t, svc.RequireUserToken, "recap-worker must not require a user token")
			assert.False(t, svc.AllowSystemScope, "recap-worker must not allow system scope")
		}
	}
	require.True(t, backendFound, "alt-backend service entry must exist in production policy")
	require.True(t, recapFound, "recap-worker service entry must exist in production policy")
	assert.ElementsMatch(t, []string{"alt-backend", "recap-worker"}, listReadingSourcesCallers)
	assert.ElementsMatch(t, []string{"recap-worker"}, themeVersionCreators)
}

func TestProductionPolicy_TakeawayRevisitAndConnectionsAreAltBackendOnly(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "event-auth-policy.json"))
	require.NoError(t, err)

	var pol AuthPolicy
	require.NoError(t, json.Unmarshal(data, &pol))

	events := []string{
		"reading.annotation_hidden.v1",
		"reading.annotation_resolved.v1",
		"reading.connection_proposed.v1",
		"reading.connections_evaluated.v1",
		"reading.connection_judged.v1",
	}
	methods := []string{
		"/services.sovereign.v1.KnowledgeSovereignService/ListReadingThemeIdsForArticles",
		"/services.sovereign.v1.KnowledgeSovereignService/ListReadingConnections",
	}

	var backendFound bool
	for _, svc := range pol.Services {
		if svc.Name == "alt-backend" {
			backendFound = true
			for _, ev := range events {
				assert.Contains(t, svc.RawAllowedEvents, ev)
			}
			for _, m := range methods {
				assert.Contains(t, svc.RawAllowedMethods, m)
			}
			continue
		}
		for _, ev := range events {
			assert.NotContains(t, svc.RawAllowedEvents, ev, "service %s must not append %s", svc.Name, ev)
		}
		for _, m := range methods {
			assert.NotContains(t, svc.RawAllowedMethods, m, "service %s must not call %s", svc.Name, m)
		}
	}
	require.True(t, backendFound)
}

func replaceSecretPath(content, oldPath, newPath string) string {
	return strings.ReplaceAll(content, oldPath, newPath)
}

func TestLoadPolicy_FailsOnDuplicateTokens(t *testing.T) {
	const duplicateToken = "identical-secret-shared-across-services-bad"
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "svc1",
				"token": "` + duplicateToken + `",
				"allowed_methods": ["/test"]
			},
			{
				"name": "svc2",
				"token": "` + duplicateToken + `",
				"allowed_methods": ["/test"]
			}
		]
	}`

	policyFile := writeTempTokenFile(t, "policy_dup.json", policyJSON)
	_, err := LoadPolicyFile(policyFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate token")
	assert.NotContains(t, err.Error(), duplicateToken, "error must be sanitized and never leak token values")
}

func TestLoadPolicy_FailsOnEmptyOrWhitespaceToken(t *testing.T) {
	tokEmpty := writeTempTokenFile(t, "empty_tok", "   \t\n  ")
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "svc1",
				"token_file": "` + tokEmpty + `"
			}
		]
	}`

	policyFile := writeTempTokenFile(t, "policy_empty.json", policyJSON)
	_, err := LoadPolicyFile(policyFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty token")
}

func TestLoadPolicy_FailsOnShortToken(t *testing.T) {
	const shortTok = "too-short"
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "svc1",
				"token": "` + shortTok + `"
			}
		]
	}`

	policyFile := writeTempTokenFile(t, "policy_short.json", policyJSON)
	_, err := LoadPolicyFile(policyFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "shorter than minimum length")
	assert.NotContains(t, err.Error(), shortTok, "error must be sanitized")
}

func TestLoadPolicy_FailsOnMissingPolicyFile(t *testing.T) {
	_, err := LoadPolicyFile("/nonexistent/path/to/policy.json")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read policy file")
}

func TestLoadPolicy_FailsOnMissingTokenFile(t *testing.T) {
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "svc1",
				"token_file": "/nonexistent/token/file"
			}
		]
	}`

	policyFile := writeTempTokenFile(t, "policy_missing_token_file.json", policyJSON)
	_, err := LoadPolicyFile(policyFile)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read token_file")
}

func TestLoadConfig_PolicyPrecedenceNoLegacyEscape(t *testing.T) {
	setupTempMTLSCerts(t)

	tok := writeTempTokenFile(t, "tok", "service-token-that-is-long-enough-12345")
	policyJSON := `{
		"version": 1,
		"services": [
			{
				"name": "alt-backend",
				"token_file": "` + tok + `",
				"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetTrailFootprints"]
			}
		]
	}`
	policyFile := writeTempTokenFile(t, "policy.json", policyJSON)

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "")
	t.Setenv("EVENT_TOKEN", "legacy-shared-token-value-12345")
	t.Setenv("EVENT_AUTH_POLICY_FILE", policyFile)
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.EventAuthEnabled)
	require.NotNil(t, cfg.AuthPolicy)
	assert.Empty(t, cfg.EventToken, "when policy is enabled, legacy shared token must be empty/disabled to prevent legacy escape")
}

func TestLoadConfig_UserJWTVerifierConfig(t *testing.T) {
	certPath, keyPath, caPath, _, _ := setupTempMTLSCerts(t)

	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", "postgres://test:test@localhost:5432/test")
	t.Setenv("ADMIN_AUTH", "disabled")
	t.Setenv("EVENT_AUTH", "disabled")
	t.Setenv("USER_JWT_INTROSPECTION_URL", "https://auth-hub:9443/internal/token/introspect")
	t.Setenv("MTLS_LISTEN", "false")

	cfg, err := Load()
	require.NoError(t, err)
	require.NotNil(t, cfg.UserJWTVerifier)

	gw, ok := cfg.UserJWTVerifier.(*authgw.Gateway)
	require.True(t, ok)
	remoteVerifier, ok := gw.Driver().(*RemoteUserJWTVerifier)
	require.True(t, ok)
	assert.Equal(t, "https://auth-hub:9443/internal/token/introspect", remoteVerifier.URL())
	assert.Equal(t, certPath, remoteVerifier.CertPath())
	assert.Equal(t, keyPath, remoteVerifier.KeyPath())
	assert.Equal(t, caPath, remoteVerifier.CAPath())
}

func TestStage3c_PolicySchemaAndFilesRejectTokenFile(t *testing.T) {
	t.Run("ServicePolicy schema has no token or token_file fields", func(t *testing.T) {
		rt := reflect.TypeFor[ServicePolicy]()
		for i := range rt.NumField() {
			field := rt.Field(i)
			jsonTag := strings.Split(field.Tag.Get("json"), ",")[0]
			assert.NotEqual(t, "token_file", jsonTag, "ServicePolicy must not declare token_file")
			assert.NotEqual(t, "token", jsonTag, "ServicePolicy must not declare token")
			assert.NotEqual(t, "TokenFile", field.Name)
			assert.NotEqual(t, "Token", field.Name)
		}
	})

	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "production policy", path: filepath.Join("..", "..", "config", "event-auth-policy.json")},
		{name: "example fixture", path: filepath.Join("fixtures", "event_auth_policy.example.json")},
	} {
		t.Run(tc.name+" has no token_file or token keys", func(t *testing.T) {
			raw, err := os.ReadFile(tc.path)
			require.NoError(t, err)

			var doc struct {
				Services []map[string]any `json:"services"`
			}
			require.NoError(t, json.Unmarshal(raw, &doc))
			require.Len(t, doc.Services, 5)
			for _, svc := range doc.Services {
				assert.NotContains(t, svc, "token_file", "service %v must not carry token_file", svc["name"])
				assert.NotContains(t, svc, "token", "service %v must not carry token", svc["name"])
			}

			pol, err := LoadPolicyFile(tc.path)
			require.NoError(t, err)
			assert.Len(t, pol.Services, 5)
		})
	}

	t.Run("LoadPolicyFile rejects leftover token_file key fail-fast", func(t *testing.T) {
		tok := writeTempTokenFile(t, "legacy_tok", "legacy-token-that-used-to-be-valid-32ch")
		policyJSON := `{
			"version": 1,
			"services": [
				{
					"name": "alt-backend",
					"token_file": "` + tok + `",
					"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion"]
				}
			]
		}`
		policyFile := writeTempTokenFile(t, "policy_leftover_token_file.json", policyJSON)

		_, err := LoadPolicyFile(policyFile)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "token_file")
	})

	t.Run("LoadPolicyFile rejects leftover inline token key fail-fast", func(t *testing.T) {
		policyJSON := `{
			"version": 1,
			"services": [
				{
					"name": "alt-backend",
					"token": "legacy-inline-token-that-used-to-be-valid",
					"allowed_methods": ["/services.sovereign.v1.KnowledgeSovereignService/GetActiveProjectionVersion"]
				}
			]
		}`
		policyFile := writeTempTokenFile(t, "policy_leftover_token.json", policyJSON)

		_, err := LoadPolicyFile(policyFile)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "token")
	})
}
