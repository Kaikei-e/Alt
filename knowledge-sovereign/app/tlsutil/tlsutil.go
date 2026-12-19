package tlsutil

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"knowledge-sovereign/internal/httpserver"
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
		// Keep serving the last good leaf if renewal briefly exposes a partial
		// or mismatched pair; initial startup load still fails fast.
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
	cleaned := filepath.Clean(caPath)
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return nil, fmt.Errorf("invalid ca bundle path: %q", caPath)
	}
	root, err := os.OpenRoot(filepath.Dir(cleaned))
	if err != nil {
		return nil, fmt.Errorf("open ca bundle dir %q: %w", caPath, err)
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(filepath.Base(cleaned))
	if err != nil {
		return nil, fmt.Errorf("read ca bundle %q: %w", caPath, err)
	}
	defer func() { _ = f.Close() }()

	pemBytes, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read ca bundle %q: %w", caPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("ca bundle %q did not contain any valid PEM certificates", caPath)
	}
	return pool, nil
}

type ServerOption func(*serverOpts)

type serverOpts struct {
	clientAuth   tls.ClientAuthType
	allowedPeers map[string]struct{}
}

func WithClientAuth(c tls.ClientAuthType) ServerOption {
	return func(o *serverOpts) { o.clientAuth = c }
}

func WithAllowedPeers(names ...string) ServerOption {
	return func(o *serverOpts) {
		if o.allowedPeers == nil {
			o.allowedPeers = make(map[string]struct{}, len(names))
		}
		for _, n := range names {
			trimmed := strings.TrimSpace(n)
			if trimmed == "" {
				continue
			}
			o.allowedPeers[trimmed] = struct{}{}
		}
	}
}

func LoadServerConfig(certPath, keyPath, caPath string, opts ...ServerOption) (*tls.Config, error) {
	reloader, err := newCertReloader(certPath, keyPath)
	if err != nil {
		return nil, err
	}
	clientCAs, err := loadRootCAs(caPath)
	if err != nil {
		return nil, err
	}
	o := &serverOpts{}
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
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("tlsutil: peer presented no certificate (allowlist configured)")
			}
			cn := cs.PeerCertificates[0].Subject.CommonName
			if _, ok := allowed[cn]; ok {
				return nil
			}
			return fmt.Errorf("tlsutil: peer identity %q not in allowlist", cn)
		}
	}
	return cfg, nil
}

// NewMTLSHTTPServer configures an HTTPS server for Connect-RPC mTLS traffic.
// WriteTimeout stays 0 so WatchProjectorEvents server streams are not cut off;
// IdleTimeout is bounded to 60s so HTTP/2 connection reuse follows leaf rotation.
func NewMTLSHTTPServer(addr string, tlsConfig *tls.Config, handler http.Handler) *http.Server {
	return httpserver.New(httpserver.Config{
		Addr:              addr,
		Handler:           handler,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	})
}
