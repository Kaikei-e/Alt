package tlsutil

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mq-hub/internal/httpserver"
)

type certReloader struct {
	certPath string
	keyPath  string

	mu      sync.Mutex
	cert    *tls.Certificate
	certMod time.Time
	keyMod  time.Time
}

func newCertReloader(certPath, keyPath string) (*certReloader, error) {
	r := &certReloader{certPath: certPath, keyPath: keyPath}
	if _, err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *certReloader) load() (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	certStat, err := os.Stat(r.certPath)
	if err != nil {
		if r.cert != nil {
			return r.cert, nil
		}
		return nil, fmt.Errorf("stat cert %q: %w", r.certPath, err)
	}
	keyStat, err := os.Stat(r.keyPath)
	if err != nil {
		if r.cert != nil {
			return r.cert, nil
		}
		return nil, fmt.Errorf("stat key %q: %w", r.keyPath, err)
	}

	if r.cert != nil && !certStat.ModTime().After(r.certMod) && !keyStat.ModTime().After(r.keyMod) {
		return r.cert, nil
	}

	cert, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
	if err != nil {
		// Retain the last good pair so a transient mid-rotation read cannot take
		// down active handshakes; the initial load still fails fast.
		if r.cert != nil {
			return r.cert, nil
		}
		return nil, fmt.Errorf("load x509 keypair: %w", err)
	}

	r.cert = &cert
	r.certMod = certStat.ModTime()
	r.keyMod = keyStat.ModTime()
	return r.cert, nil
}

func loadRootCAs(caPath string) (*x509.CertPool, error) {
	clean := filepath.Clean(caPath)
	root, err := os.OpenRoot(filepath.Dir(clean))
	if err != nil {
		return nil, fmt.Errorf("read ca bundle %q: %w", caPath, err)
	}
	defer func() { _ = root.Close() }()
	pemBytes, err := root.ReadFile(filepath.Base(clean))
	if err != nil {
		return nil, fmt.Errorf("read ca bundle %q: %w", caPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("ca bundle %q did not contain any valid PEM certificates", caPath)
	}
	return pool, nil
}

// ServerOption customizes the *tls.Config produced by LoadServerConfig.
type ServerOption func(*serverOpts)

type serverOpts struct {
	clientAuth   tls.ClientAuthType
	allowedPeers map[string]struct{}
}

// WithClientAuth sets tls.Config.ClientAuth. LoadServerConfig defaults to
// tls.RequireAndVerifyClientCert so callers cannot accidentally fail open.
func WithClientAuth(c tls.ClientAuthType) ServerOption {
	return func(o *serverOpts) { o.clientAuth = c }
}

// WithAllowedPeers restricts handshakes to client certificates whose verified
// leaf CommonName appears in names.
func WithAllowedPeers(names ...string) ServerOption {
	return func(o *serverOpts) {
		if o.allowedPeers == nil {
			o.allowedPeers = make(map[string]struct{}, len(names))
		}
		for _, n := range names {
			if s := strings.TrimSpace(n); s != "" {
				o.allowedPeers[s] = struct{}{}
			}
		}
	}
}

// LoadServerConfig builds a TLS 1.3 mTLS server config with mtime-based leaf
// hot-reloading and optional handshake-time peer CN allow-listing.
func LoadServerConfig(certPath, keyPath, caPath string, opts ...ServerOption) (*tls.Config, error) {
	reloader, err := newCertReloader(certPath, keyPath)
	if err != nil {
		return nil, err
	}
	clientCAs, err := loadRootCAs(caPath)
	if err != nil {
		return nil, err
	}
	o := &serverOpts{
		clientAuth: tls.RequireAndVerifyClientCert,
	}
	for _, opt := range opts {
		opt(o)
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		ClientAuth: o.clientAuth,
		ClientCAs:  clientCAs,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return reloader.load()
		},
	}
	if len(o.allowedPeers) > 0 {
		allowed := o.allowedPeers
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.VerifiedChains) == 0 || len(cs.VerifiedChains[0]) == 0 {
				return fmt.Errorf("tlsutil: peer presented no verified certificate chain")
			}
			cn := cs.VerifiedChains[0][0].Subject.CommonName
			if _, ok := allowed[cn]; ok {
				return nil
			}
			return fmt.Errorf("tlsutil: peer CN %q not in allowlist", cn)
		}
	}
	return cfg, nil
}

// NewMTLSHTTPServer wraps handler in an *http.Server with bounded timeouts.
// IdleTimeout is kept short so HTTP/2 connection reuse does not outlive leaf
// certificate rotation by a wide margin.
func NewMTLSHTTPServer(addr string, tlsConfig *tls.Config, handler http.Handler) *http.Server {
	return httpserver.New(httpserver.Config{
		Addr:              addr,
		Handler:           handler,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	})
}
