package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	pathpkg "path"
	"readonly-proxy/internal/httpserver"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var allowedPathRegex = regexp.MustCompile(`^/(v[0-9]+\.[0-9]+/)?(containers/json|containers/[a-zA-Z0-9_.-]+/logs|containers/[0-9a-f]{64}/json|info|version|_ping)$`)

func sanitizeLogValue(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\n", ""), "\r", "")
}

func isAllowed(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}

	path := r.URL.Path

	// Reject if there is any path traversal or dot-dot bypass
	if strings.Contains(path, "..") || strings.Contains(r.URL.RawPath, "..") {
		return false
	}

	// Reject encoded bypasses (%2e for ., %2f for /) which might bypass regex or reverse proxy
	lowerReqURI := strings.ToLower(r.RequestURI)
	lowerRawPath := strings.ToLower(r.URL.RawPath)
	if strings.Contains(lowerReqURI, "%2e") || strings.Contains(lowerRawPath, "%2e") {
		return false
	}
	if strings.Contains(lowerReqURI, "%2f") || strings.Contains(lowerRawPath, "%2f") {
		return false
	}
	if strings.Contains(lowerReqURI, "%00") || strings.Contains(lowerRawPath, "%00") {
		return false
	}

	// Reject double slashes
	if strings.Contains(path, "//") || strings.Contains(r.RequestURI, "//") {
		return false
	}

	// Strict clean path consistency check: no trailing dots or unexpected transformations
	if pathpkg.Clean(path) != path {
		return false
	}

	if !allowedPathRegex.MatchString(path) {
		return false
	}

	// Container inspect is GET only.
	if containerInspectRegex.MatchString(path) && r.Method != http.MethodGet {
		return false
	}

	return true
}

const (
	projectLabelKey = "com.docker.compose.project"
	optInLabelKey   = "rask.group"

	maxScopeLookupBytes int64 = 1 * 1024 * 1024
	maxInfoBodyBytes    int64 = 1 * 1024 * 1024
	maxInspectBodyBytes int64 = 4 * 1024 * 1024
)

var (
	containerListRegex    = regexp.MustCompile(`^/(v[0-9]+\.[0-9]+/)?containers/json$`)
	fullContainerIDRegex  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	containerLogsRegex    = regexp.MustCompile(`^/(v[0-9]+\.[0-9]+/)?containers/([a-zA-Z0-9_.-]+)/logs$`)
	containerInspectRegex = regexp.MustCompile(`^/(v[0-9]+\.[0-9]+/)?containers/([0-9a-f]{64})/json$`)
	infoPathRegex         = regexp.MustCompile(`^/(v[0-9]+\.[0-9]+/)?info$`)

	allowedInfoFields = []string{
		"Driver", "DriverStatus", "DockerRootDir", "ServerVersion",
		"OSType", "CgroupDriver", "CgroupVersion", "NCPU", "MemTotal",
		"Containers", "Images", "OperatingSystem", "KernelVersion", "SecurityOptions",
	}
	allowedInspectTopScalars = []string{"Id", "Created", "Name", "Image"}
	allowedStateFields       = []string{
		"Status", "Running", "Paused", "Restarting", "OOMKilled",
		"Dead", "Pid", "ExitCode", "StartedAt", "FinishedAt",
	}
	allowedInspectLabelKeys = []string{
		"com.docker.compose.project",
		"com.docker.compose.service",
		"com.docker.compose.container-number",
		"rask.group",
	}
	allowedHostConfigFields = []string{
		"CpuShares", "NanoCpus", "CpuPeriod", "CpuQuota",
		"CpuRealtimePeriod", "CpuRealtimeRuntime", "CpusetCpus", "CpusetMems",
		"Memory", "MemoryReservation", "MemorySwap", "MemorySwappiness",
		"KernelMemory", "KernelMemoryTCP", "NetworkMode", "ReadonlyRootfs", "CgroupParent",
	}
	allowedGraphDriverFields     = []string{"Name", "Data"}
	allowedNetworkSettingsFields = []string{"Bridge", "IPAddress", "IPPrefixLen", "Gateway", "MacAddress"}
	allowedNetworkFields         = []string{"NetworkID", "EndpointID", "IPAddress", "IPPrefixLen", "Gateway", "MacAddress"}
)

// scopedListQuery rewrites a container-list query so only containers of the
// given compose project are returned; client-supplied project filters are dropped.
func scopedListQuery(q url.Values, project string) url.Values {
	filters := map[string][]string{}
	if raw := q.Get("filters"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &filters)
	}
	labels := []string{projectLabelKey + "=" + project}
	for _, l := range filters["label"] {
		if l != projectLabelKey && !strings.HasPrefix(l, projectLabelKey+"=") {
			labels = append(labels, l)
		}
	}
	filters["label"] = labels
	encoded, _ := json.Marshal(filters)
	out := url.Values{}
	for k, v := range q {
		out[k] = v
	}
	out.Set("filters", string(encoded))
	return out
}

// containerInProject requires a full container id so the daemon cannot resolve the
// segment to a different container by name or id prefix than the one checked.
func containerInProject(ctx context.Context, client *http.Client, base *url.URL, id, project string, requireOptIn bool) bool {
	if !fullContainerIDRegex.MatchString(id) {
		return false
	}
	labels := []string{projectLabelKey + "=" + project}
	if requireOptIn {
		labels = append(labels, optInLabelKey)
	}
	filters, _ := json.Marshal(map[string][]string{
		"id":    {id},
		"label": labels,
	})
	u := *base
	u.Path = "/containers/json"
	u.RawQuery = url.Values{"all": {"1"}, "filters": {string(filters)}}.Encode()
	// #nosec G704 -- base URL is operator-configured DOCKER_HOST_URL, path is fixed to /containers/json, and id is validated as 64 hex chars.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		log.Printf("Scope lookup request build failed: %v", err)
		return false
	}
	// #nosec G704 -- base URL is operator-configured DOCKER_HOST_URL, path is fixed to /containers/json, and id is validated as 64 hex chars.
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Scope lookup failed: %v", err)
		return false
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.Printf("Failed to close scope lookup response body: %v", err)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var found []struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxScopeLookupBytes)).Decode(&found); err != nil {
		return false
	}
	for _, c := range found {
		if c.ID == id {
			return true
		}
	}
	return false
}

func logsAllowed(ctx context.Context, client *http.Client, base *url.URL, id, project string) bool {
	return containerInProject(ctx, client, base, id, project, true)
}

func inspectAllowed(ctx context.Context, client *http.Client, base *url.URL, id, project string) bool {
	return containerInProject(ctx, client, base, id, project, false)
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func decodeJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("expected JSON object")
	}
	return obj, nil
}

func copyAllowed(src map[string]json.RawMessage, allowed []string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(allowed))
	for _, key := range allowed {
		if val, ok := src[key]; ok {
			out[key] = val
		}
	}
	return out
}

func filterSubObject(src map[string]json.RawMessage, key string, allowed []string) (map[string]json.RawMessage, bool, error) {
	raw, ok := src[key]
	if !ok || isJSONNull(raw) {
		return nil, false, nil
	}
	sub, err := decodeJSONObject(raw)
	if err != nil {
		return nil, false, err
	}
	return copyAllowed(sub, allowed), true, nil
}

func filterInfoJSON(raw []byte) ([]byte, error) {
	src, err := decodeJSONObject(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(copyAllowed(src, allowedInfoFields))
}

func filterInspectJSON(raw []byte) ([]byte, error) {
	src, err := decodeJSONObject(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, 9)
	for _, key := range allowedInspectTopScalars {
		if val, ok := src[key]; ok {
			out[key] = val
		}
	}

	if state, ok, err := filterSubObject(src, "State", allowedStateFields); err != nil {
		return nil, err
	} else if ok {
		b, err := json.Marshal(state)
		if err != nil {
			return nil, err
		}
		out["State"] = b
	}

	if rawCfg, ok := src["Config"]; ok && !isJSONNull(rawCfg) {
		cfg, err := decodeJSONObject(rawCfg)
		if err != nil {
			return nil, err
		}
		filteredCfg := copyAllowed(cfg, []string{"Image"})
		if labels, ok, err := filterSubObject(cfg, "Labels", allowedInspectLabelKeys); err != nil {
			return nil, err
		} else if ok {
			b, err := json.Marshal(labels)
			if err != nil {
				return nil, err
			}
			filteredCfg["Labels"] = b
		}
		b, err := json.Marshal(filteredCfg)
		if err != nil {
			return nil, err
		}
		out["Config"] = b
	}

	if hc, ok, err := filterSubObject(src, "HostConfig", allowedHostConfigFields); err != nil {
		return nil, err
	} else if ok {
		b, err := json.Marshal(hc)
		if err != nil {
			return nil, err
		}
		out["HostConfig"] = b
	}

	if gd, ok, err := filterSubObject(src, "GraphDriver", allowedGraphDriverFields); err != nil {
		return nil, err
	} else if ok {
		b, err := json.Marshal(gd)
		if err != nil {
			return nil, err
		}
		out["GraphDriver"] = b
	}

	if rawNS, ok := src["NetworkSettings"]; ok && !isJSONNull(rawNS) {
		ns, err := decodeJSONObject(rawNS)
		if err != nil {
			return nil, err
		}
		filteredNS := copyAllowed(ns, allowedNetworkSettingsFields)
		if rawNets, ok := ns["Networks"]; ok && !isJSONNull(rawNets) {
			nets, err := decodeJSONObject(rawNets)
			if err != nil {
				return nil, err
			}
			filteredNets := make(map[string]map[string]json.RawMessage, len(nets))
			for name, rawNet := range nets {
				if isJSONNull(rawNet) {
					continue
				}
				netObj, err := decodeJSONObject(rawNet)
				if err != nil {
					return nil, err
				}
				filteredNets[name] = copyAllowed(netObj, allowedNetworkFields)
			}
			b, err := json.Marshal(filteredNets)
			if err != nil {
				return nil, err
			}
			filteredNS["Networks"] = b
		}
		b, err := json.Marshal(filteredNS)
		if err != nil {
			return nil, err
		}
		out["NetworkSettings"] = b
	}

	return json.Marshal(out)
}

func readBoundedBody(body io.ReadCloser, limitBytes int64) ([]byte, error) {
	defer func() {
		if err := body.Close(); err != nil {
			log.Printf("Failed to close upstream response body: %v", err)
		}
	}()
	data, err := io.ReadAll(io.LimitReader(body, limitBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limitBytes {
		return nil, errors.New("upstream response exceeds size limit")
	}
	return data, nil
}

func replaceResponseBody(resp *http.Response, body []byte) {
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.Header.Set("Content-Type", "application/json")
	resp.Header.Del("Content-Encoding")
	resp.Header.Del("Etag")
}

func modifyFilteredResponse(resp *http.Response) error {
	if resp.Request == nil {
		return nil
	}
	path := resp.Request.URL.Path
	var (
		limitBytes int64
		filterFn   func([]byte) ([]byte, error)
	)
	switch {
	case infoPathRegex.MatchString(path):
		limitBytes = maxInfoBodyBytes
		filterFn = filterInfoJSON
	case containerInspectRegex.MatchString(path):
		limitBytes = maxInspectBodyBytes
		filterFn = filterInspectJSON
	default:
		return nil
	}

	if resp.Request.Method == http.MethodHead {
		resp.Header.Del("Content-Length")
		return nil
	}

	if resp.StatusCode != http.StatusOK {
		if err := resp.Body.Close(); err != nil {
			log.Printf("Failed to close upstream error response body: %v", err)
		}
		safeErr, err := json.Marshal(map[string]string{"message": http.StatusText(resp.StatusCode)})
		if err != nil {
			return err
		}
		replaceResponseBody(resp, safeErr)
		return nil
	}

	raw, err := readBoundedBody(resp.Body, limitBytes)
	if err != nil {
		return err
	}
	filtered, err := filterFn(raw)
	if err != nil {
		return err
	}
	replaceResponseBody(resp, filtered)
	return nil
}

func newProxyHandler(parsedURL *url.URL, transport http.RoundTripper, project string) http.Handler {
	// #nosec G704 -- parsedURL is operator-configured DOCKER_HOST_URL at startup, not derived from incoming requests.
	proxy := httputil.NewSingleHostReverseProxy(parsedURL)
	proxy.Transport = transport
	proxy.ModifyResponse = modifyFilteredResponse
	lookupClient := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowed(r) {
			slog.Warn("Denied request", "method", sanitizeLogValue(r.Method), "path", sanitizeLogValue(r.URL.Path))
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}

		// Normalize forwarded path: wipe RawPath to prevent rawpath bypasses upstream
		r.URL.RawPath = ""
		r.URL.Path = pathpkg.Clean(r.URL.Path)

		if containerListRegex.MatchString(r.URL.Path) {
			r.URL.RawQuery = scopedListQuery(r.URL.Query(), project).Encode()
		} else if m := containerLogsRegex.FindStringSubmatch(r.URL.Path); m != nil {
			if !logsAllowed(r.Context(), lookupClient, parsedURL, m[2], project) {
				slog.Warn("Denied out-of-scope logs request", "path", sanitizeLogValue(r.URL.Path))
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		} else if m := containerInspectRegex.FindStringSubmatch(r.URL.Path); m != nil {
			if !inspectAllowed(r.Context(), lookupClient, parsedURL, m[2], project) {
				slog.Warn("Denied out-of-scope inspect request", "path", sanitizeLogValue(r.URL.Path))
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			// Let http.Transport transparently decompress gzip before ModifyResponse parses JSON.
			r.Header.Del("Accept-Encoding")
		} else if infoPathRegex.MatchString(r.URL.Path) && r.Method == http.MethodGet {
			r.Header.Del("Accept-Encoding")
		}

		slog.Info("Allowed request", "method", sanitizeLogValue(r.Method), "path", sanitizeLogValue(r.URL.Path))
		proxy.ServeHTTP(w, r)
	})
}

// runHealthcheck performs a native binary healthcheck by querying GET /_ping
func runHealthcheck(ctx context.Context, addr string) int {
	target := addr
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = "http://" + target
	}
	targetURL := strings.TrimRight(target, "/") + "/_ping"

	client := &http.Client{
		Timeout: 2 * time.Second,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		log.Printf("Healthcheck request failed: %v", err)
		return 1
	}

	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Healthcheck failed: %v", err)
		return 1
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.Printf("Failed to close healthcheck response body: %v", err)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		log.Printf("Healthcheck returned status: %d", resp.StatusCode)
		return 1
	}

	return 0
}

// parseDockerHost refuses a base path: the response filter matches the path sent upstream, so a prefix would disable it.
func parseDockerHost(target string) (*url.URL, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	if u.Path != "" && u.Path != "/" {
		return nil, errors.New("must not have a path")
	}
	return u, nil
}

func projectFromEnv(getenv func(string) string) (string, error) {
	project := strings.TrimSpace(getenv("ALLOWED_COMPOSE_PROJECT"))
	if project == "" {
		return "", errors.New("ALLOWED_COMPOSE_PROJECT is required")
	}
	return project, nil
}

// Only the header read is bounded: a write timeout would cut long-lived log follow streams.
func newServer(addr string, handler http.Handler) *http.Server {
	return httpserver.New(httpserver.Config{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second})
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(runHealthcheck(context.Background(), "127.0.0.1:2375"))
	}

	targetURL := os.Getenv("DOCKER_HOST_URL")
	if targetURL == "" {
		targetURL = "unix:///var/run/docker.sock"
	}

	var transport http.RoundTripper
	var parsedURL *url.URL
	var err error

	if strings.HasPrefix(targetURL, "unix://") {
		socketPath := strings.TrimPrefix(targetURL, "unix://")
		transport = &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				// #nosec G704 -- socketPath is derived from operator-configured DOCKER_HOST_URL, not user requests.
				return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
			},
		}
		parsedURL, _ = url.Parse("http://localhost") // Dummy host for http requests
	} else {
		parsedURL, err = parseDockerHost(targetURL)
		if err != nil {
			log.Fatalf("Invalid DOCKER_HOST_URL: %v", err)
		}
		transport = http.DefaultTransport
	}

	project, err := projectFromEnv(os.Getenv)
	if err != nil {
		log.Fatal(err)
	}

	handler := newProxyHandler(parsedURL, transport, project)

	addr := ":2375"
	slog.Info("Starting read-only proxy", "addr", addr, "target_url", targetURL, "compose_project", project)
	if err := newServer(addr, handler).ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}
