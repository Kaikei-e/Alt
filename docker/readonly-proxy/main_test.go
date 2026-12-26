package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestIsAllowed(t *testing.T) {
	tests := []struct {
		method string
		path   string
		want   bool
	}{
		// Docker engine GET /_ping exact safe compat
		{"GET", "/_ping", true},
		{"GET", "/v1.41/_ping", true},
		{"GET", "/v1.44/_ping", true},

		// Allowed routes (versionless)
		{"GET", "/containers/json", true},
		{"GET", "/containers/id123/logs", true},
		{"GET", "/info", true},
		{"HEAD", "/info", true},
		{"GET", "/version", true},
		{"HEAD", "/version", true},
		{"HEAD", "/_ping", true},
		{"GET", "/containers/" + scopedID + "/json", true},

		// Allowed routes (versioned)
		{"GET", "/v1.44/containers/json", true},
		{"GET", "/v1.45/containers/json", true},
		{"GET", "/v1.45/containers/abc/logs", true},
		{"GET", "/v1.41/info", true},
		{"HEAD", "/v1.44/info", true},
		{"GET", "/v1.44/version", true},
		{"HEAD", "/v1.44/version", true},
		{"HEAD", "/v1.44/_ping", true},
		{"GET", "/v1.44/containers/" + scopedID + "/json", true},

		// Disallowed HTTP methods
		{"POST", "/containers/json", false},
		{"DELETE", "/containers/abc/json", false},
		{"PUT", "/info", false},
		{"POST", "/info", false},
		{"DELETE", "/info", false},
		{"POST", "/version", false},
		{"PUT", "/version", false},
		{"HEAD", "/containers/" + scopedID + "/json", false},
		{"POST", "/containers/" + scopedID + "/json", false},
		{"PUT", "/containers/" + scopedID + "/json", false},
		{"PATCH", "/containers/" + scopedID + "/json", false},
		{"DELETE", "/containers/" + scopedID + "/json", false},
		{"PATCH", "/containers/abc/json", false},
		{"POST", "/v1.44/containers/abc/start", false},

		// Disallowed routes (short ids, names, uppercase hex, events, exec, archive)
		{"GET", "/events", false},
		{"GET", "/v1.45/events", false},
		{"GET", "/containers/123abc_/json", false},
		{"GET", "/v1.45/containers/abc/json", false},
		{"GET", "/containers/alt-backend/json", false},
		{"GET", "/containers/" + scopedID[:12] + "/json", false},
		{"GET", "/containers/" + scopedID[:63] + "/json", false},
		{"GET", "/containers/" + scopedID + "a/json", false},
		{"GET", "/containers/" + strings.ToUpper(scopedID) + "/json", false},
		{"GET", "/containers/test-container.name/stats", false},
		{"GET", "/v1.44/containers/abc/stats", false},
		{"GET", "/containers/abc/export", false},
		{"GET", "/containers/abc/archive", false},
		{"GET", "/containers/abc/exec", false},
		{"GET", "/v1.45/containers/abc/exec", false},
		{"GET", "/images/json", false},
		{"GET", "/networks", false},
		{"GET", "/", false},
		{"GET", "/v1.41/images/json", false},
		{"GET", "/v1.44/containers/abc/export", false},
		{"GET", "/v1.44/containers/abc/archive", false},

		// Path traversal and encoded bypasses
		{"GET", "/containers/../info", false},
		{"GET", "/v1.44/containers/..%2Finfo", false},
		{"GET", "/v1.44/containers/abc%2farchive", false},
		{"GET", "/v1.44/containers/abc%2Fexport", false},
		{"GET", "//_ping", false},
		{"GET", "/v1.44//version", false},
	}

	for _, tt := range tests {
		req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil)
		got := isAllowed(req)
		if got != tt.want {
			t.Errorf("isAllowed(%s %s) = %v, want %v", tt.method, tt.path, got, tt.want)
		}
	}
}

// TestWireProxyForwardHits verifies that requests are actually forwarded to the upstream
// HTTP daemon only when allowed, and forbidden requests NEVER hit the upstream.
func TestWireProxyForwardHits(t *testing.T) {
	var upstreamHits int64

	// Fake upstream Docker daemon
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&upstreamHits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, `{"status":"ok"}`)
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("failed to parse upstream url: %v", err)
	}

	proxyHandler := newProxyHandler(upstreamURL, upstream.Client().Transport, "alt")
	proxyServer := httptest.NewServer(proxyHandler)
	defer proxyServer.Close()

	client := proxyServer.Client()

	tests := []struct {
		name          string
		method        string
		path          string
		wantStatus    int
		shouldForward bool
	}{
		// Allowed endpoints must forward to upstream (upstream hit count +1)
		{"AllowedPing", "GET", "/_ping", http.StatusOK, true},
		{"AllowedHeadPing", "HEAD", "/_ping", http.StatusOK, true},
		{"AllowedVersionedPing", "GET", "/v1.44/_ping", http.StatusOK, true},
		{"AllowedHeadVersionedPing", "HEAD", "/v1.44/_ping", http.StatusOK, true},
		{"AllowedContainersList", "GET", "/containers/json", http.StatusOK, true},
		{"AllowedVersionedContainersList", "GET", "/v1.45/containers/json", http.StatusOK, true},
		{"AllowedInfo", "GET", "/info", http.StatusOK, true},
		{"AllowedHeadInfo", "HEAD", "/info", http.StatusOK, true},
		{"AllowedVersionedInfo", "GET", "/v1.44/info", http.StatusOK, true},
		{"AllowedVersion", "GET", "/version", http.StatusOK, true},
		{"AllowedHeadVersion", "HEAD", "/version", http.StatusOK, true},
		{"AllowedVersionedVersion", "GET", "/v1.44/version", http.StatusOK, true},

		// Denied short-id inspect and events/exec endpoints (must NOT forward, status 403)
		{"DenyContainerInspect", "GET", "/v1.45/containers/abc/json", http.StatusForbidden, false},
		{"DenyVersionlessContainerInspect", "GET", "/containers/abc/json", http.StatusForbidden, false},
		{"DenyEvents", "GET", "/events", http.StatusForbidden, false},
		{"DenyVersionedEvents", "GET", "/v1.45/events", http.StatusForbidden, false},
		{"DenyVersionedContainerExec", "GET", "/v1.45/containers/abc/exec", http.StatusForbidden, false},
		{"DenyContainerStats", "GET", "/v1.44/containers/test-container/stats", http.StatusForbidden, false},

		// Denied mutating operations (must NOT forward, status 403)
		{"DenyPostStart", "POST", "/v1.44/containers/c123/start", http.StatusForbidden, false},
		{"DenyPostContainers", "POST", "/containers/json", http.StatusForbidden, false},
		{"DenyDeleteContainer", "DELETE", "/containers/c123", http.StatusForbidden, false},
		{"DenyPutInfo", "PUT", "/info", http.StatusForbidden, false},

		// Denied dangerous read/export/archive/exec endpoints (must NOT forward, status 403)
		{"DenyContainerArchive", "GET", "/containers/c123/archive", http.StatusForbidden, false},
		{"DenyHeadContainerArchive", "HEAD", "/containers/c123/archive", http.StatusForbidden, false},
		{"DenyContainerExport", "GET", "/containers/c123/export", http.StatusForbidden, false},
		{"DenyHeadContainerExport", "HEAD", "/containers/c123/export", http.StatusForbidden, false},
		{"DenyContainerExec", "GET", "/containers/c123/exec", http.StatusForbidden, false},
		{"DenyVersionedArchive", "GET", "/v1.44/containers/c123/archive", http.StatusForbidden, false},
		{"DenyVersionedExport", "GET", "/v1.44/containers/c123/export", http.StatusForbidden, false},
		{"DenyImagesList", "GET", "/images/json", http.StatusForbidden, false},
		{"DenyHeadImagesList", "HEAD", "/images/json", http.StatusForbidden, false},
		{"DenyNetworksList", "GET", "/networks", http.StatusForbidden, false},
		{"DenyVolumesList", "GET", "/volumes", http.StatusForbidden, false},

		// Traversal / encoded bypass attempts (must NOT forward, status 403)
		{"DenyDotTraversal", "GET", "/containers/../info", http.StatusForbidden, false},
		{"DenyEncodedSlashArchive", "GET", "/v1.44/containers/c123%2farchive", http.StatusForbidden, false},
		{"DenyDoubleSlash", "GET", "//_ping", http.StatusForbidden, false},
		{"DenyDoubleSlashVersion", "GET", "/v1.44//version", http.StatusForbidden, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hitsBefore := atomic.LoadInt64(&upstreamHits)

			req, err := http.NewRequestWithContext(t.Context(), tt.method, proxyServer.URL+tt.path, nil)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("client request failed: %v", err)
			}
			_ = resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("%s %s got status %d, want %d", tt.method, tt.path, resp.StatusCode, tt.wantStatus)
			}

			hitsAfter := atomic.LoadInt64(&upstreamHits)
			diff := hitsAfter - hitsBefore

			if tt.shouldForward && diff != 1 {
				t.Errorf("%s %s expected 1 upstream forward hit, got %d", tt.method, tt.path, diff)
			} else if !tt.shouldForward && diff != 0 {
				t.Errorf("%s %s expected 0 upstream forward hits (blocked), got %d (LEAKED TO UPSTREAM!)", tt.method, tt.path, diff)
			}
		})
	}
}

const (
	scopedID   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	foreignID  = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	unlabelled = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

type recordedRequest struct {
	path  string
	query url.Values
}

func newScopedFixture(t *testing.T) (*httptest.Server, func() []recordedRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []recordedRequest

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, recordedRequest{path: r.URL.Path, query: r.URL.Query()})
		mu.Unlock()

		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			var f map[string][]string
			_ = json.Unmarshal([]byte(r.URL.Query().Get("filters")), &f)
			hasProject := false
			hasGroup := false
			for _, l := range f["label"] {
				if l == "com.docker.compose.project=alt" {
					hasProject = true
				}
				if l == "rask.group" {
					hasGroup = true
				}
			}
			out := []map[string]string{}
			if hasProject {
				for _, id := range f["id"] {
					if id == scopedID {
						out = append(out, map[string]string{"Id": scopedID})
					} else if id == unlabelled && !hasGroup {
						out = append(out, map[string]string{"Id": unlabelled})
					}
				}
			}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/json") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"Id":%q,"Name":"/test-svc"}`, scopedID)
			return
		}
		_, _ = fmt.Fprint(w, "stream")
	}))
	t.Cleanup(upstream.Close)

	return upstream, func() []recordedRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]recordedRequest(nil), seen...)
	}
}

func TestLogsAreScopedToProjectAndOptedInContainers(t *testing.T) {
	upstream, seen := newScopedFixture(t)
	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
	defer proxy.Close()

	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantLogHit bool
	}{
		{"ScopedContainer", "/containers/" + scopedID + "/logs?stdout=1", http.StatusOK, true},
		{"ScopedContainerVersioned", "/v1.45/containers/" + scopedID + "/logs", http.StatusOK, true},
		{"ForeignContainer", "/containers/" + foreignID + "/logs", http.StatusForbidden, false},
		{"UnlabelledContainer", "/v1.45/containers/" + unlabelled + "/logs", http.StatusForbidden, false},
		{"ContainerNameInsteadOfID", "/containers/alt-backend/logs", http.StatusForbidden, false},
		{"IDPrefix", "/containers/" + scopedID[:12] + "/logs", http.StatusForbidden, false},
		{"UppercaseID", "/containers/" + strings.ToUpper(scopedID) + "/logs", http.StatusForbidden, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(seen())
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			logHit := false
			for _, r := range seen()[before:] {
				if strings.HasSuffix(r.path, "/logs") {
					logHit = true
				}
			}
			if logHit != tt.wantLogHit {
				t.Errorf("logs reached upstream = %v, want %v", logHit, tt.wantLogHit)
			}
		})
	}
}

func TestContainerListIsForcedToProject(t *testing.T) {
	upstream, seen := newScopedFixture(t)
	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
	defer proxy.Close()

	spoof := url.Values{"filters": {`{"label":["com.docker.compose.project=other"]}`}, "all": {"1"}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/containers/json?"+spoof.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	reqs := seen()
	if len(reqs) != 1 {
		t.Fatalf("got %d upstream requests, want 1", len(reqs))
	}
	var f map[string][]string
	if err := json.Unmarshal([]byte(reqs[0].query.Get("filters")), &f); err != nil {
		t.Fatalf("filters not JSON: %v", err)
	}
	labels := strings.Join(f["label"], ",")
	if !strings.Contains(labels, "com.docker.compose.project=alt") {
		t.Errorf("project label filter missing: %v", f)
	}
	if strings.Contains(labels, "project=other") {
		t.Errorf("client-supplied project filter survived: %v", f)
	}
	if reqs[0].query.Get("all") != "1" {
		t.Errorf("other query params must be preserved")
	}
}

func TestHealthcheck(t *testing.T) {
	// 1. Running against an HTTP server that responds 200 OK to /_ping -> exit code 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, "OK")
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	hostPort := strings.TrimPrefix(server.URL, "http://")
	code := runHealthcheck(t.Context(), hostPort)
	if code != 0 {
		t.Errorf("runHealthcheck on healthy server got %d, want 0", code)
	}

	// 2. Running against an unreachable address -> exit code 1
	badCode := runHealthcheck(t.Context(), "127.0.0.1:59999")
	if badCode != 1 {
		t.Errorf("runHealthcheck on unreachable server got %d, want 1", badCode)
	}
}

func TestLogsAllowedFailsClosed(t *testing.T) {
	base := func(h http.HandlerFunc) (*url.URL, *http.Client) {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		u, _ := url.Parse(srv.URL)
		return u, srv.Client()
	}

	closed := httptest.NewServer(http.NotFoundHandler())
	closedURL, _ := url.Parse(closed.URL)
	closed.Close()

	okURL, okClient := base(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"Id":%q}]`, scopedID)
	})
	errURL, errClient := base(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintf(w, `[{"Id":%q}]`, scopedID)
	})
	badURL, badClient := base(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "not json")
	})
	otherURL, otherClient := base(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `[{"Id":%q}]`, foreignID)
	})

	tests := []struct {
		name   string
		base   *url.URL
		client *http.Client
		want   bool
	}{
		{"Match", okURL, okClient, true},
		{"DaemonUnreachable", closedURL, http.DefaultClient, false},
		{"Non200", errURL, errClient, false},
		{"UndecodableBody", badURL, badClient, false},
		{"DifferentIDReturned", otherURL, otherClient, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := logsAllowed(t.Context(), tt.client, tt.base, scopedID, "alt"); got != tt.want {
				t.Errorf("logsAllowed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLogsRefusedWhenLookupFails(t *testing.T) {
	var logHits int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/logs") {
			atomic.AddInt64(&logHits, 1)
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
	defer proxy.Close()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/containers/"+scopedID+"/logs", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || atomic.LoadInt64(&logHits) != 0 {
		t.Errorf("status %d, log hits %d; want 403 and 0", resp.StatusCode, logHits)
	}
}

func TestProjectFromEnv(t *testing.T) {
	tests := []struct {
		value   string
		want    string
		wantErr bool
	}{
		{"alt", "alt", false},
		{"", "", true},
		{"   ", "", true},
	}
	for _, tt := range tests {
		got, err := projectFromEnv(func(string) string { return tt.value })
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("projectFromEnv(%q) = %q, %v", tt.value, got, err)
		}
	}
}

func TestParseDockerHostRejectsBasePath(t *testing.T) {
	tests := []struct {
		value   string
		wantErr bool
	}{
		{"http://127.0.0.1:2375", false},
		{"http://127.0.0.1:2375/", false},
		{"http://127.0.0.1:2375/api", true},
		{"http://127.0.0.1:2375//", true},
	}
	for _, tt := range tests {
		if _, err := parseDockerHost(tt.value); (err != nil) != tt.wantErr {
			t.Errorf("parseDockerHost(%q) error = %v, want error %v", tt.value, err, tt.wantErr)
		}
	}
}

func TestNewServerSetsReadHeaderTimeoutOnly(t *testing.T) {
	srv := newServer(":0", http.NotFoundHandler())
	if srv.ReadHeaderTimeout <= 0 {
		t.Error("ReadHeaderTimeout must be set")
	}
	if srv.WriteTimeout != 0 {
		t.Error("WriteTimeout must stay unset so log follow streams survive")
	}
}

func TestInspectIsScopedToProjectWithoutOptInLabel(t *testing.T) {
	upstream, seen := newScopedFixture(t)
	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
	defer proxy.Close()

	tests := []struct {
		name        string
		method      string
		path        string
		wantStatus  int
		wantInspect bool
		wantLookup  bool
		wantNoOptIn bool
	}{
		{"ScopedWithLabel", http.MethodGet, "/containers/" + scopedID + "/json", http.StatusOK, true, true, true},
		{"ScopedWithoutOptInLabel", http.MethodGet, "/v1.44/containers/" + unlabelled + "/json", http.StatusOK, true, true, true},
		{"ForeignProject", http.MethodGet, "/containers/" + foreignID + "/json", http.StatusForbidden, false, true, true},
		{"ShortID", http.MethodGet, "/containers/" + scopedID[:12] + "/json", http.StatusForbidden, false, false, false},
		{"ContainerName", http.MethodGet, "/containers/alt-backend/json", http.StatusForbidden, false, false, false},
		{"UppercaseID", http.MethodGet, "/containers/" + strings.ToUpper(scopedID) + "/json", http.StatusForbidden, false, false, false},
		{"HeadForbidden", http.MethodHead, "/containers/" + unlabelled + "/json", http.StatusForbidden, false, false, false},
		{"PostForbidden", http.MethodPost, "/containers/" + unlabelled + "/json", http.StatusForbidden, false, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(seen())
			req, err := http.NewRequestWithContext(t.Context(), tt.method, proxy.URL+tt.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status %d, want %d", resp.StatusCode, tt.wantStatus)
			}

			gotInspect := false
			gotLookup := false
			for _, r := range seen()[before:] {
				if strings.HasSuffix(r.path, "/containers/json") {
					gotLookup = true
					if tt.wantNoOptIn && strings.Contains(r.query.Get("filters"), optInLabelKey) {
						t.Errorf("inspect lookup must not require %s: %s", optInLabelKey, r.query.Get("filters"))
					}
				} else if strings.HasSuffix(r.path, "/json") {
					gotInspect = true
				}
			}
			if gotInspect != tt.wantInspect {
				t.Errorf("inspect reached upstream = %v, want %v", gotInspect, tt.wantInspect)
			}
			if gotLookup != tt.wantLookup {
				t.Errorf("scope lookup ran = %v, want %v", gotLookup, tt.wantLookup)
			}
		})
	}
}

func newInspectProxy(t *testing.T, inspectHandler http.HandlerFunc) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/containers/json") {
			_ = json.NewEncoder(w).Encode([]map[string]string{{"Id": unlabelled}})
			return
		}
		inspectHandler(w, r)
	}))
	t.Cleanup(upstream.Close)
	upstreamURL, _ := url.Parse(upstream.URL)
	proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
	t.Cleanup(proxy.Close)
	return proxy
}

func TestInspectFiltersToAllowlist(t *testing.T) {
	payload := `{
		"Id": "` + unlabelled + `",
		"Created": "2026-01-01T00:00:00Z",
		"Name": "/alt-sample",
		"Image": "sha256:img1",
		"Args": ["--secret-flag=secret-arg"],
		"ExecIDs": ["exec-secret-id"],
		"Mounts": [{"Type": "bind", "Source": "/secret/path", "Destination": "/app/secret"}],
		"SecretExtra": "top-secret-extra",
		"State": {
			"Status": "running",
			"Running": true,
			"Paused": false,
			"Restarting": false,
			"OOMKilled": false,
			"Dead": false,
			"Pid": 1234,
			"ExitCode": 0,
			"StartedAt": "2026-01-01T00:00:01Z",
			"FinishedAt": "0001-01-01T00:00:00Z",
			"Error": "secret-state-error",
			"Health": {"Status": "healthy", "Log": [{"Output": "secret-health-output"}]}
		},
		"Config": {
			"Image": "example/sample:1",
			"Env": ["DB_PASSWORD=super-secret-env"],
			"Cmd": ["/bin/app", "--token=secret-cmd"],
			"Entrypoint": ["/bin/entry-secret"],
			"Healthcheck": {"Test": ["CMD-SHELL", "curl -H 'Authorization: secret-hc'"]},
			"OnBuild": ["RUN echo secret-onbuild"],
			"Labels": {
				"com.docker.compose.project": "alt",
				"com.docker.compose.service": "sample",
				"com.docker.compose.container-number": "1",
				"rask.group": "app",
				"com.example.api_key": "secret-label-value"
			}
		},
		"HostConfig": {
			"Binds": ["/host/secret:/container/secret:ro"],
			"ExtraHosts": ["internal:10.0.0.1"],
			"Mounts": [{"Source": "/hc-secret"}],
			"CpuShares": 1024,
			"NanoCpus": 2000000000,
			"CpuPeriod": 100000,
			"CpuQuota": 50000,
			"Memory": 536870912,
			"MemorySwap": 1073741824,
			"NetworkMode": "alt_alt-network",
			"ReadonlyRootfs": true,
			"CgroupParent": "/docker"
		},
		"GraphDriver": {
			"Name": "overlay2",
			"Data": {"LowerDir": "/var/lib/docker/overlay2/a/diff", "MergedDir": "/var/lib/docker/overlay2/m/merged"}
		},
		"NetworkSettings": {
			"Bridge": "",
			"IPAddress": "172.20.0.5",
			"IPPrefixLen": 16,
			"Gateway": "172.20.0.1",
			"MacAddress": "02:42:ac:14:00:05",
			"SandboxKey": "/var/run/docker/netns/secret-ns",
			"Networks": {
				"alt_alt-network": {
					"NetworkID": "net123",
					"EndpointID": "ep123",
					"IPAddress": "172.20.0.5",
					"IPPrefixLen": 16,
					"Gateway": "172.20.0.1",
					"MacAddress": "02:42:ac:14:00:05",
					"DriverOpts": {"secret": "secret-driver-opt"}
				}
			}
		}
	}`

	for _, useGzip := range []bool{false, true} {
		name := "Plain"
		if useGzip {
			name = "Gzip"
		}
		t.Run(name, func(t *testing.T) {
			proxy := newInspectProxy(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if useGzip {
					var buf bytes.Buffer
					gz := gzip.NewWriter(&buf)
					_, _ = gz.Write([]byte(payload))
					_ = gz.Close()
					w.Header().Set("Content-Encoding", "gzip")
					_, _ = w.Write(buf.Bytes())
					return
				}
				_, _ = io.WriteString(w, payload)
			})

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/v1.44/containers/"+unlabelled+"/json", nil)
			if err != nil {
				t.Fatal(err)
			}
			if useGzip {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200 (body=%q)", resp.StatusCode, string(body))
			}

			raw := string(body)
			forbiddenSecrets := []string{
				"super-secret-env",
				"secret-cmd",
				"entry-secret",
				"secret-arg",
				"/secret/path",
				"exec-secret-id",
				"secret-hc",
				"secret-onbuild",
				"secret-label-value",
				"com.example.api_key",
				"/host/secret",
				"10.0.0.1",
				"/hc-secret",
				"secret-state-error",
				"secret-health-output",
				"top-secret-extra",
				"secret-ns",
				"secret-driver-opt",
			}
			for _, s := range forbiddenSecrets {
				if strings.Contains(raw, s) {
					t.Errorf("forbidden secret value %q leaked in inspect response", s)
				}
			}

			var got map[string]any
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatalf("filtered response is not valid JSON: %v", err)
			}
			for _, dropped := range []string{"Args", "Mounts", "ExecIDs", "SecretExtra"} {
				if _, ok := got[dropped]; ok {
					t.Errorf("top-level field %q must be dropped", dropped)
				}
			}
			for _, kept := range []string{"Id", "Created", "Name", "Image", "State", "Config", "HostConfig", "GraphDriver", "NetworkSettings"} {
				if _, ok := got[kept]; !ok {
					t.Errorf("top-level field %q must be kept", kept)
				}
			}

			cfg := got["Config"].(map[string]any)
			for _, dropped := range []string{"Env", "Cmd", "Entrypoint", "Healthcheck", "OnBuild"} {
				if _, ok := cfg[dropped]; ok {
					t.Errorf("Config.%s must be dropped", dropped)
				}
			}
			wantLabels := map[string]any{
				"com.docker.compose.project":          "alt",
				"com.docker.compose.service":          "sample",
				"com.docker.compose.container-number": "1",
				"rask.group":                          "app",
			}
			if !reflect.DeepEqual(cfg["Labels"], wantLabels) {
				t.Errorf("Config.Labels = %#v, want %#v", cfg["Labels"], wantLabels)
			}

			hc := got["HostConfig"].(map[string]any)
			if hc["NetworkMode"] != "alt_alt-network" || hc["ReadonlyRootfs"] != true || hc["Memory"] != float64(536870912) || hc["NanoCpus"] != float64(2000000000) {
				t.Errorf("HostConfig limits missing: %#v", hc)
			}
			for _, dropped := range []string{"Binds", "ExtraHosts", "Mounts"} {
				if _, ok := hc[dropped]; ok {
					t.Errorf("HostConfig.%s must be dropped", dropped)
				}
			}

			gd := got["GraphDriver"].(map[string]any)
			if gd["Name"] != "overlay2" {
				t.Errorf("GraphDriver.Name = %v, want overlay2", gd["Name"])
			}
		})
	}
}

func TestInspectFailsClosedOnBadOrOversizedBody(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		forbidText string
	}{
		{"InvalidJSON", http.StatusOK, "not json", http.StatusBadGateway, "not json"},
		{"NullJSON", http.StatusOK, "null", http.StatusBadGateway, ""},
		{"ArrayJSON", http.StatusOK, "[]", http.StatusBadGateway, ""},
		{"NestedNonObject", http.StatusOK, `{"Config":"oops"}`, http.StatusBadGateway, "oops"},
		{"NestedLabelsArray", http.StatusOK, `{"Config":{"Labels":[]}}`, http.StatusBadGateway, ""},
		{"OversizedBody", http.StatusOK, `{"Id":"` + strings.Repeat("x", 5*1024*1024) + `"}`, http.StatusBadGateway, "xxxx"},
		{"Upstream404HidesBody", http.StatusNotFound, `{"message":"internal-secret-path"}`, http.StatusNotFound, "internal-secret-path"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proxy := newInspectProxy(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/containers/"+unlabelled+"/json", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if tt.forbidText != "" && strings.Contains(string(body), tt.forbidText) {
				t.Errorf("response leaked forbidden text %q", tt.forbidText)
			}
		})
	}
}

func TestInfoFiltersToAllowlistAndFailsClosed(t *testing.T) {
	infoPayload := `{
		"Driver": "overlay2",
		"DriverStatus": [["Backing Filesystem", "extfs"]],
		"DockerRootDir": "/var/lib/docker",
		"ServerVersion": "27.0.0",
		"OSType": "linux",
		"CgroupDriver": "systemd",
		"CgroupVersion": "2",
		"NCPU": 8,
		"MemTotal": 17179869184,
		"Containers": 20,
		"Images": 30,
		"OperatingSystem": "Linux",
		"KernelVersion": "6.8.0",
		"SecurityOptions": ["name=seccomp"],
		"Name": "private-node-name",
		"ID": "private-daemon-id",
		"RegistryConfig": {"IndexConfigs": {"private.registry": {"Name": "private.registry"}}},
		"HttpProxy": "http://user:pass@proxy.internal:8080",
		"HttpsProxy": "http://user:pass@proxy.internal:8443",
		"NoProxy": "internal.local",
		"Swarm": {"LocalNodeState": "inactive"},
		"Warnings": ["warning-secret"]
	}`

	t.Run("AllowlistFields", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, infoPayload)
		}))
		defer upstream.Close()
		upstreamURL, _ := url.Parse(upstream.URL)
		proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
		defer proxy.Close()

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/info", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d, want 200", resp.StatusCode)
		}
		for _, secret := range []string{"private-node-name", "private-daemon-id", "private.registry", "user:pass", "internal.local", "warning-secret"} {
			if strings.Contains(string(body), secret) {
				t.Errorf("secret %q leaked in /info response", secret)
			}
		}
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		wantKeys := []string{
			"Driver", "DriverStatus", "DockerRootDir", "ServerVersion",
			"OSType", "CgroupDriver", "CgroupVersion", "NCPU", "MemTotal",
			"Containers", "Images", "OperatingSystem", "KernelVersion", "SecurityOptions",
		}
		for _, k := range wantKeys {
			if _, ok := got[k]; !ok {
				t.Errorf("/info missing allowed key %q", k)
			}
		}
		for _, k := range []string{"Name", "ID", "RegistryConfig", "HttpProxy", "HttpsProxy", "NoProxy", "Swarm", "Warnings"} {
			if _, ok := got[k]; ok {
				t.Errorf("/info must drop key %q", k)
			}
		}
	})

	t.Run("HeadInfoSkipsBodyParsing", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "9999")
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()
		upstreamURL, _ := url.Parse(upstream.URL)
		proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
		defer proxy.Close()

		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, proxy.URL+"/info", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("HEAD /info status %d, want 200", resp.StatusCode)
		}
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{"InvalidJSON", "not json"},
		{"NullJSON", "null"},
		{"ArrayJSON", "[]"},
		{"OversizedInfo", `{"Driver":"` + strings.Repeat("x", 2*1024*1024) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			defer upstream.Close()
			upstreamURL, _ := url.Parse(upstream.URL)
			proxy := httptest.NewServer(newProxyHandler(upstreamURL, upstream.Client().Transport, "alt"))
			defer proxy.Close()

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, proxy.URL+"/v1.44/info", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("%s status %d, want 502", tc.name, resp.StatusCode)
			}
		})
	}
}
