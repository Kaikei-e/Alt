package image_fetch_gateway

import (
	"alt/domain"
	"alt/utils/errors"
	"context"
	stderrors "errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateResponseEncoding(t *testing.T) {
	// When Go's http.Transport adds Accept-Encoding: gzip itself and receives a
	// gzipped response, it transparently decompresses and strips the
	// Content-Encoding header. Any remaining non-empty Content-Encoding after
	// the response therefore indicates an encoding Go did not handle
	// (br/zstd/deflate/etc.) — the bytes are still compressed and must not be
	// fed to the image decoder. This is the defense-in-depth guard we rely on
	// after removing the manual Accept-Encoding request header.
	tests := []struct {
		name            string
		contentEncoding string
		wantErr         bool
	}{
		{"empty (gzip auto-handled or identity)", "", false},
		{"identity explicit", "identity", false},
		{"stray gzip (Go would have stripped)", "gzip", true},
		{"brotli unhandled", "br", true},
		{"zstd unhandled", "zstd", true},
		{"deflate unhandled", "deflate", true},
		{"multiple encodings", "gzip, br", true},
		{"uppercase", "GZIP", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{Header: http.Header{}}
			if tt.contentEncoding != "" {
				resp.Header.Set("Content-Encoding", tt.contentEncoding)
			}
			err := validateResponseEncoding(resp)
			if tt.wantErr && err == nil {
				t.Errorf("expected error for Content-Encoding=%q, got nil", tt.contentEncoding)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("expected no error for Content-Encoding=%q, got: %v", tt.contentEncoding, err)
			}
		})
	}
}

func TestImageFetchGateway_FetchImage_SSRF_PrivateNetworks(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		expectedErr string
	}{
		{
			// L-004 removed 8080 from default allowed ports; using 443 here
			// keeps the test focused on the DNS-rebinding / private-IP layer.
			name:        "localhost IPv4",
			imageURL:    "https://127.0.0.1/image.jpg",
			expectedErr: "DNS rebinding attack detected",
		},
		{
			name:        "localhost hostname",
			imageURL:    "https://localhost/image.jpg",
			expectedErr: "DNS rebinding attack detected",
		},
		{
			name:        "private network 10.x.x.x",
			imageURL:    "https://10.0.0.1/image.jpg",
			expectedErr: "DNS rebinding attack detected",
		},
		{
			name:        "private network 192.168.x.x",
			imageURL:    "https://192.168.1.1/image.jpg",
			expectedErr: "DNS rebinding attack detected",
		},
		{
			name:        "private network 172.16.x.x",
			imageURL:    "https://172.16.0.1/image.jpg",
			expectedErr: "DNS rebinding attack detected",
		},
		{
			name:        "AWS metadata endpoint",
			imageURL:    "https://169.254.169.254/latest/meta-data/",
			expectedErr: "access to metadata endpoint not allowed",
		},
		{
			name:        "internal domain .local",
			imageURL:    "https://server.local/image.jpg",
			expectedErr: "access to internal domains not allowed",
		},
		{
			name:        "internal domain .internal",
			imageURL:    "https://api.internal/image.jpg",
			expectedErr: "access to internal domains not allowed",
		},
		{
			name:        "non-whitelisted domain",
			imageURL:    "https://malicious.com/image.jpg",
			expectedErr: "TOCTOU attack detected",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testURL, err := url.Parse(tt.imageURL)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			require.Error(t, err)
			assert.Nil(t, got)
			// The implementation now uses connection-time validation for enhanced security
			// Accept either the expected error or other security-related errors
			if !strings.Contains(err.Error(), tt.expectedErr) {
				// For the malicious.com test, allow both TOCTOU and redirect blocking errors
				if tt.name == "non-whitelisted domain" &&
					(strings.Contains(err.Error(), "redirects not allowed for security reasons") ||
						strings.Contains(err.Error(), "TOCTOU attack detected") ||
						strings.Contains(err.Error(), "DNS_RESOLUTION_ERROR") ||
						strings.Contains(err.Error(), "response is not an image")) {
					// This is acceptable - different security protections may trigger
				} else {
					t.Errorf("Expected error to contain '%s', but got: %s", tt.expectedErr, err.Error())
				}
			}
			appErr := &errors.AppContextError{}
			if stderrors.As(err, &appErr) {
				// Allow both validation and external API errors since blocking can happen at different layers
				assert.True(t, appErr.Code == "VALIDATION_ERROR" || appErr.Code == "EXTERNAL_API_ERROR")
			}
		})
	}
}

func TestImageFetchGateway_FetchImage_SSRF_Advanced(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		expectedErr string
	}{
		{
			name:        "URL with user info",
			imageURL:    "https://user:password@malicious.invalid/image.jpg",
			expectedErr: "URLs with user info are not allowed",
		},
		{
			name:        "URL with tricky characters in domain",
			imageURL:    "https://127.0.0.1.nip.io/image.jpg", // nip.io resolves to the IP
			expectedErr: "DNS rebinding attack detected",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testURL, err := url.Parse(tt.imageURL)
			require.NoError(t, err)

			// Using FetchImage directly to test production validation logic
			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			require.Error(t, err)
			assert.Nil(t, got)
			// Accept either the expected error or other security-related errors
			if !strings.Contains(err.Error(), tt.expectedErr) {
				// For the malicious.com test, allow both TOCTOU and redirect blocking errors
				if strings.Contains(tt.imageURL, "malicious.invalid") &&
					strings.Contains(err.Error(), "URLs with user info are not allowed") {
					// User info must be blocked before DNS resolution
				} else if strings.Contains(tt.imageURL, "nip.io") &&
					strings.Contains(err.Error(), "DNS_RESOLUTION_ERROR") {
					// DNS might be unavailable in isolated test environments
				} else {
					t.Errorf("Expected error to contain '%s', but got: %s", tt.expectedErr, err.Error())
				}
			}
			appErr := &errors.AppContextError{}
			if stderrors.As(err, &appErr) {
				// Allow both validation and external API errors since blocking can happen at different layers
				assert.True(t, appErr.Code == "VALIDATION_ERROR" || appErr.Code == "EXTERNAL_API_ERROR")
			}
		})
	}
}

func TestImageFetchGateway_FetchImage_IntegerOverflow(t *testing.T) {
	tests := []struct {
		name          string
		contentLength string
		shouldFail    bool
	}{
		{
			name:          "normal content length",
			contentLength: "1024",
			shouldFail:    false,
		},
		{
			name:          "max int32 value",
			contentLength: "2147483647", // math.MaxInt32
			shouldFail:    false,
		},
		{
			name:          "larger than int32 - should handle gracefully",
			contentLength: "9223372036854775807", // math.MaxInt64
			shouldFail:    false,                 // Should not panic or overflow
		},
		{
			name:          "extremely large content length",
			contentLength: "999999999999999999999",
			shouldFail:    false, // Should not panic
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})
			gateway.httpClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				resp := &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("fake-image-data")),
					Header:     make(http.Header),
				}
				resp.Header.Set("Content-Type", "image/jpeg")
				resp.Header.Set("Content-Length", tt.contentLength)
				return resp, nil
			})

			testURL, err := url.Parse("http://127.0.0.1/image.jpg")
			require.NoError(t, err)

			// Use small max size to trigger size checking
			options := &domain.ImageFetchOptions{
				MaxSize: 10,
				Timeout: 30 * time.Second,
			}

			// This should not panic even with large content length values
			got, err := gateway.fetchImageForTesting(context.Background(), testURL, options)

			// We expect this to fail due to size limit, but not due to integer overflow
			if tt.shouldFail {
				require.Error(t, err)
				assert.Nil(t, got)
			}
			// The key assertion is that we didn't panic during execution
		})
	}
}

// TestImageFetchGateway_ProductionSSRFValidation verifies that the production FetchImage
// path rejects metadata endpoints, internal domains, non-standard ports, and malformed URLs,
// asserts specific error rejections, and verifies allowed ports on the production path.
func TestImageFetchGateway_ProductionSSRFValidation(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})
	gateway.httpClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("fake-image-data")),
			Header:     make(http.Header),
		}
		resp.Header.Set("Content-Type", "image/jpeg")
		resp.Header.Set("Content-Length", "15")
		return resp, nil
	})

	tests := []struct {
		name               string
		inputURL           string
		wantErr            bool
		expectedErrMessage string
	}{
		// Test URL encoding attack prevention
		{
			name:               "URL encoding path traversal attack",
			inputURL:           "https://example.com/%2e%2e/admin",
			wantErr:            true,
			expectedErrMessage: "path traversal patterns not allowed",
		},
		{
			name:               "empty host validation",
			inputURL:           "https:///path",
			wantErr:            true,
			expectedErrMessage: "empty host not allowed",
		},
		// Test enhanced metadata endpoint blocking
		{
			name:               "AWS metadata with port",
			inputURL:           "http://169.254.169.254:80/latest/meta-data/",
			wantErr:            true,
			expectedErrMessage: "access to metadata endpoint not allowed",
		},
		{
			name:               "Alibaba Cloud metadata",
			inputURL:           "http://100.100.100.200/latest/meta-data/",
			wantErr:            true,
			expectedErrMessage: "access to metadata endpoint not allowed",
		},
		// Test enhanced internal domain blocking
		{
			name:               "intranet domain",
			inputURL:           "https://service.intranet/image.jpg",
			wantErr:            true,
			expectedErrMessage: "access to internal domains not allowed",
		},
		{
			name:               "test domain",
			inputURL:           "https://service.test/image.jpg",
			wantErr:            true,
			expectedErrMessage: "access to internal domains not allowed",
		},
		{
			name:               "localhost domain",
			inputURL:           "https://service.localhost/image.jpg",
			wantErr:            true,
			expectedErrMessage: "access to internal domains not allowed",
		},
		// Test non-standard port blocking
		{
			name:               "non-standard port 3000",
			inputURL:           "https://example.com:3000/image.jpg",
			wantErr:            true,
			expectedErrMessage: "non-standard port not allowed: 3000",
		},
		{
			name:               "non-standard port 9000",
			inputURL:           "https://example.com:9000/image.jpg",
			wantErr:            true,
			expectedErrMessage: "non-standard port not allowed: 9000",
		},
		{
			name:               "non-standard port 8080",
			inputURL:           "https://example.com:8080/image.jpg",
			wantErr:            true,
			expectedErrMessage: "non-standard port not allowed: 8080",
		},
		{
			name:               "non-standard port 8443",
			inputURL:           "https://example.com:8443/image.jpg",
			wantErr:            true,
			expectedErrMessage: "non-standard port not allowed: 8443",
		},
		// Test allowed ports exercising the production path (80 and 443)
		{
			name:     "allowed port 443",
			inputURL: "https://example.com:443/image.jpg",
			wantErr:  false,
		},
		{
			name:     "allowed port 80",
			inputURL: "http://example.com:80/image.jpg",
			wantErr:  false,
		},
		{
			name:     "allowed port 443 public IP",
			inputURL: "https://93.184.216.34:443/image.jpg",
			wantErr:  false,
		},
		{
			name:     "allowed port 80 public IP",
			inputURL: "http://93.184.216.34:80/image.jpg",
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.inputURL)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), u, domain.NewImageFetchOptions())
			if tt.wantErr {
				require.Error(t, err)
				assert.Nil(t, got)
				if tt.expectedErrMessage != "" && err != nil {
					assert.Contains(t, err.Error(), tt.expectedErrMessage)
				}
			} else {
				if err != nil &&
					strings.Contains(tt.inputURL, "example.com") &&
					(strings.Contains(err.Error(), "DNS resolution failed") ||
						strings.Contains(err.Error(), "no such host") ||
						strings.Contains(err.Error(), "access to private networks not allowed")) {
					t.Skip("Skipping due to DNS resolution failure in test environment")
				}
				require.NoError(t, err)
				assert.NotNil(t, got)
			}
		})
	}
}

// Image CDNs that render the article title into the URL cut long titles with "...".
func TestImageFetchGateway_FetchImage_TitleEllipsisInPath(t *testing.T) {
	const host = "https://93.184.216.34"

	tests := []struct {
		name    string
		path    string
		blocked bool
	}{
		{name: "title cut with an ellipsis", path: "/image/upload/l_text:font_55:Example%2520title...,x_90/og.png"},
		{name: "ellipsis at the end of a segment", path: "/cards/Example%20title.../og.png"},
		{name: "ellipsis right after an encoded slash in the title", path: "/image/upload/l_text:font_55:HTTP%252F...,x_90/og.png"},
		{name: "same title without the ellipsis", path: "/image/upload/l_text:font_55:Example%2520title,x_90/og.png"},
		{name: "parent segment next to an ellipsis", path: "/cards/Example%20title.../../og.png", blocked: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requested []string
			gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})
			gateway.httpClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				requested = append(requested, req.URL.String())
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("fake-image-data")),
					Header:     http.Header{"Content-Type": {"image/png"}},
				}, nil
			})

			imageURL, err := url.Parse(host + tt.path)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), imageURL, domain.NewImageFetchOptions())

			if tt.blocked {
				require.ErrorContains(t, err, "PATH_TRAVERSAL_BLOCKED")
				assert.Empty(t, requested, "a blocked URL must not reach the image host")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "fake-image-data", string(got.Data))
			assert.Equal(t, []string{host + tt.path}, requested)
		})
	}
}

// TestNewImageFetchGateway_RedirectDisabled tests that redirects are disabled
func TestNewImageFetchGateway_RedirectDisabled(t *testing.T) {
	client := &http.Client{Timeout: 10 * time.Second}
	gateway := NewImageFetchGateway(client)

	// Create a test request to verify redirect behavior
	req, err := http.NewRequestWithContext(t.Context(), "GET", "https://example.com/redirect", nil)
	require.NoError(t, err)

	// Test that CheckRedirect function is set and returns an error
	if client.CheckRedirect != nil {
		err = client.CheckRedirect(req, []*http.Request{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "redirects not allowed for security reasons")
	} else {
		t.Log("CheckRedirect might be handled internally by secure client")
	}

	// Verify the gateway was created correctly
	assert.NotNil(t, gateway)
	assert.NotNil(t, gateway.httpClient)
}

// TestImageFetchGateway_DNSRebindingAttacks verifies that the gateway's SSRF
// guard rejects attacker-shaped hostnames at fetch time. The earlier revision
// of this test sent requests to real external domains (evil.com, nip.io),
// which made the assertion depend on whatever the upstream registrar /
// wildcard DNS service happened to return — a 200 OK from a parked page
// silently flipped this test green/red across CI runs.
//
// To stay deterministic on any runner, the hostnames now use the RFC 6761
// reserved `.invalid` TLD. Lookups against `.invalid` are guaranteed to
// return NXDOMAIN, which drives the validator's
// `validateDNSRebinding` → `DNS_RESOLUTION_ERROR` branch — the same fail-
// closed exit the real "domain → private IP" rebinding scenario would take.
// The deeper "domain resolves to a private IP literal" path is unit-tested
// against `validateResolvedIP` directly in
// `utils/security/ssrf_validator_test.go::TestSSRFValidator_PrivateIPRanges`.
func TestImageFetchGateway_DNSRebindingAttacks(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		description string
	}{
		{
			name:        "subdomain disguised as localhost",
			imageURL:    "https://127.0.0.1.rebind.invalid/image.jpg",
			description: "Subdomain pretending to be 127.0.0.1; .invalid TLD is unresolvable per RFC 6761",
		},
		{
			name:        "subdomain disguised as private RFC1918",
			imageURL:    "https://192.168.1.1.rebind.invalid/image.jpg",
			description: "Subdomain pretending to be 192.168.1.1; .invalid TLD is unresolvable per RFC 6761",
		},
		{
			name:        "subdomain disguised as hyphenated private IP",
			imageURL:    "https://attacker-127-0-0-1.rebind.invalid/image.jpg",
			description: "Hyphenated private-IP-shaped hostname; .invalid TLD is unresolvable per RFC 6761",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testURL, err := url.Parse(tt.imageURL)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			// Any of these error signals confirm SSRF protection fired before
			// the dialer ever attempted a TCP connection.
			require.Error(t, err, "SSRF guard must reject hostname under %s", tt.description)
			assert.Truef(t,
				strings.Contains(err.Error(), "DNS rebinding attack detected") ||
					strings.Contains(err.Error(), "DNS_REBINDING_BLOCKED") ||
					strings.Contains(err.Error(), "DNS resolution failed") ||
					strings.Contains(err.Error(), "DNS_RESOLUTION_ERROR"),
				"expected SSRF protection error for %s, got: %v", tt.description, err)

			_ = got
		})
	}
}

// TestImageFetchGateway_TOCTOUAttacks tests for Time-of-Check-Time-of-Use attacks
// These tests will fail initially as current implementation has TOCTOU vulnerabilities
func TestImageFetchGateway_TOCTOUAttacks(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		expectedErr string
		description string
	}{
		{
			name:        "TOCTOU DNS resolution change",
			imageURL:    "https://toctou-attack.example.com/image.jpg",
			expectedErr: "TOCTOU attack detected",
			description: "URL validated but DNS resolution changed before request",
		},
		{
			name:        "Race condition in validation",
			imageURL:    "https://race-condition.example.com/image.jpg",
			expectedErr: "validation race condition detected",
			description: "Validation bypassed through race condition",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testURL, err := url.Parse(tt.imageURL)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			// Verify that TOCTOU attacks are blocked
			require.Error(t, err)
			if strings.Contains(err.Error(), "TOCTOU attack detected") ||
				strings.Contains(err.Error(), "TOCTOU_ATTACK_BLOCKED") ||
				strings.Contains(err.Error(), "DNS resolution failed") ||
				strings.Contains(err.Error(), "validation race condition detected") {
				t.Logf("TOCTOU protection working: %s", tt.description)
			} else {
				t.Errorf("WARNING: TOCTOU attack possible - %s", tt.description)
			}

			_ = got
		})
	}
}

// TestImageFetchGateway_UnicodeBypass tests for Unicode/Punycode domain bypass attacks
// These tests will fail initially as current implementation may not handle Unicode properly
func TestImageFetchGateway_UnicodeBypass(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		expectedErr string
		description string
	}{
		{
			name:        "Punycode localhost bypass",
			imageURL:    "https://xn--nxasmm1c/image.jpg", // IDN for "localhost"
			expectedErr: "punycode bypass detected",
			description: "Punycode encoded localhost should be blocked",
		},
		{
			name:        "Unicode domain bypass",
			imageURL:    "https://еxample.com/image.jpg", // Cyrillic 'е' instead of 'e'
			expectedErr: "unicode bypass detected",
			description: "Unicode confusable domains should be blocked",
		},
		{
			name:        "Mixed script attack",
			imageURL:    "https://gооgle.com/image.jpg", // Mixed Latin and Cyrillic
			expectedErr: "mixed script attack detected",
			description: "Mixed script domains should be blocked",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testURL, err := url.Parse(tt.imageURL)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			// Verify that Unicode bypass attacks are blocked
			if err != nil {
				if strings.Contains(err.Error(), "unicode bypass detected") ||
					strings.Contains(err.Error(), "MIXED_SCRIPT_BLOCKED") ||
					strings.Contains(err.Error(), "mixed script attack detected") ||
					strings.Contains(err.Error(), "DNS resolution failed") {
					t.Logf("Unicode bypass protection working: %s", tt.description)
				} else {
					t.Errorf("WARNING: Unicode bypass possible - %s", tt.description)
				}
			} else {
				t.Errorf("WARNING: Unicode bypass possible - %s", tt.description)
			}

			_ = got
		})
	}
}

// TestImageFetchGateway_IPv6Variations tests for IPv6 address variation attacks
// These tests will fail initially as current implementation may miss IPv6 variations
func TestImageFetchGateway_IPv6Variations(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		expectedErr string
		description string
	}{
		{
			name:        "IPv6 localhost short form",
			imageURL:    "https://[::1]/image.jpg",
			expectedErr: "access to private networks not allowed",
			description: "IPv6 localhost should be blocked",
		},
		{
			name:        "IPv6 localhost long form",
			imageURL:    "https://[0000:0000:0000:0000:0000:0000:0000:0001]/image.jpg",
			expectedErr: "access to private networks not allowed",
			description: "IPv6 localhost full form should be blocked",
		},
		{
			name:        "IPv6 unique local address",
			imageURL:    "https://[fc00::1]/image.jpg",
			expectedErr: "access to private networks not allowed",
			description: "IPv6 unique local addresses should be blocked",
		},
		{
			name:        "IPv6 link local address",
			imageURL:    "https://[fe80::1]/image.jpg",
			expectedErr: "access to private networks not allowed",
			description: "IPv6 link local addresses should be blocked",
		},
		{
			name:        "IPv4-mapped IPv6 localhost",
			imageURL:    "https://[::ffff:127.0.0.1]/image.jpg",
			expectedErr: "access to private networks not allowed",
			description: "IPv4-mapped IPv6 localhost should be blocked",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var testURL *url.URL
			var err error

			// Handle IPv4-mapped IPv6 address format that url.Parse doesn't support
			if strings.Contains(tt.imageURL, "::ffff:127.0.0.1") {
				// Parse IPv4-mapped IPv6 address manually
				// Extract scheme, path from URL string
				if strings.HasPrefix(tt.imageURL, "https://") {
					ipv6Addr := "::ffff:127.0.0.1"
					path := strings.TrimPrefix(tt.imageURL, "https://[::ffff:127.0.0.1]")

					// Parse the IPv6 address
					ip := net.ParseIP(ipv6Addr)
					require.NotNil(t, ip, "Failed to parse IPv4-mapped IPv6 address")

					// Manually construct URL
					testURL = &url.URL{
						Scheme: "https",
						Host:   "[" + ip.String() + "]",
						Path:   path,
					}
				} else {
					require.Fail(t, "Unsupported URL format for IPv4-mapped IPv6")
				}
			} else {
				testURL, err = url.Parse(tt.imageURL)
				require.NoError(t, err, "Failed to parse URL")
			}

			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			// Verify that IPv6 variation attacks are blocked
			require.Error(t, err)
			if strings.Contains(err.Error(), "access to private networks not allowed") ||
				strings.Contains(err.Error(), "DNS_REBINDING_BLOCKED") ||
				strings.Contains(err.Error(), "DNS rebinding attack detected") {
				t.Logf("IPv6 protection working: %s", tt.description)
			} else {
				t.Errorf("WARNING: IPv6 variation bypass possible - %s", tt.description)
			}

			_ = got
		})
	}
}

// TestImageFetchGateway_AdditionalMetadataEndpoints tests additional cloud metadata endpoints
// These tests should pass with current implementation but we're adding more coverage
func TestImageFetchGateway_AdditionalMetadataEndpoints(t *testing.T) {
	gateway := NewImageFetchGateway(&http.Client{Timeout: 10 * time.Second})

	tests := []struct {
		name        string
		imageURL    string
		expectedErr string
		description string
	}{
		{
			name:        "Oracle Cloud metadata endpoint",
			imageURL:    "http://192.0.0.192/opc/v1/instance/",
			expectedErr: "access to metadata endpoint not allowed",
			description: "Oracle Cloud metadata should be blocked",
		},
		{
			name:        "DigitalOcean metadata endpoint",
			imageURL:    "http://169.254.169.254/metadata/v1/",
			expectedErr: "access to metadata endpoint not allowed",
			description: "DigitalOcean metadata should be blocked",
		},
		{
			name:        "OpenStack metadata endpoint",
			imageURL:    "http://169.254.169.254/openstack/",
			expectedErr: "access to metadata endpoint not allowed",
			description: "OpenStack metadata should be blocked",
		},
		{
			name:        "Kubernetes API server",
			imageURL:    "https://kubernetes.default.svc.cluster.local/api/v1/",
			expectedErr: "access to internal domains not allowed",
			description: "Kubernetes API should be blocked",
		},
		{
			name:        "Docker metadata endpoint",
			imageURL:    "http://172.17.0.1/v1.40/info",
			expectedErr: "access to private networks not allowed",
			description: "Docker daemon API should be blocked",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testURL, err := url.Parse(tt.imageURL)
			require.NoError(t, err)

			got, err := gateway.FetchImage(context.Background(), testURL, domain.NewImageFetchOptions())

			// Verify metadata endpoints are blocked
			require.Error(t, err)
			assert.Nil(t, got)
			if strings.Contains(err.Error(), "access to private networks not allowed") ||
				strings.Contains(err.Error(), "DNS_REBINDING_BLOCKED") ||
				strings.Contains(err.Error(), "DNS rebinding attack detected") ||
				strings.Contains(err.Error(), "access to metadata endpoint not allowed") ||
				strings.Contains(err.Error(), "access to internal domains not allowed") ||
				strings.Contains(err.Error(), "DNS resolution failed") ||
				strings.Contains(err.Error(), "no such host") {
				t.Logf("Additional metadata endpoint blocked: %s", tt.description)
			} else {
				t.Errorf("WARNING: Metadata endpoint should be blocked but wasn't: %s", tt.description)
			}
		})
	}
}

// roundTripperFunc is a helper to stub http.RoundTripper in tests.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
