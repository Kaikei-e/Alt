package portcheck

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
)

const (
	// PlectoServiceName is the compose service owning the configurable admin port.
	PlectoServiceName = "plecto-proxy"
	// PlectoAdminContainerPort is the container port for the Plecto admin listener.
	PlectoAdminContainerPort uint16 = 8080
	// PlectoAdminDefaultHostPort is the default host port for the Plecto admin listener.
	PlectoAdminDefaultHostPort uint16 = 8080
	// PlectoAdminEnvKey is the environment/.env key configuring the Plecto admin port.
	PlectoAdminEnvKey = "PLECTO_ADMIN_HOST_PORT"
	// AdminPortRangeStart is the first candidate port for admin port auto-selection.
	AdminPortRangeStart uint16 = 18080
	// AdminPortRangeEnd is the last candidate port for admin port auto-selection.
	AdminPortRangeEnd uint16 = 18179
)

// PublishedPort represents a TCP host port published by a compose service.
type PublishedPort struct {
	Service string
	HostIP  string
	Port    uint16
	Target  uint16
}

// DisplayHostPort formats the published host address and port for diagnostics.
func (p PublishedPort) DisplayHostPort() string {
	host := p.HostIP
	if host == "" {
		host = "0.0.0.0"
	}
	return net.JoinHostPort(host, strconv.Itoa(int(p.Port)))
}

// IsPlectoAdmin reports whether this port mapping is Plecto's configurable admin port.
func (p PublishedPort) IsPlectoAdmin() bool {
	if p.Service != PlectoServiceName {
		return false
	}
	return p.Target == PlectoAdminContainerPort || (p.Target == 0 && p.Port == PlectoAdminDefaultHostPort)
}

type composeConfigDoc struct {
	Name     string                          `json:"name"`
	Services map[string]composeServiceConfig `json:"services"`
}

type composeServiceConfig struct {
	DependsOn json.RawMessage     `json:"depends_on,omitempty"`
	Ports     []composePortConfig `json:"ports,omitempty"`
}

type composePortConfig struct {
	HostIP    string          `json:"host_ip"`
	Target    uint16          `json:"target"`
	Published json.RawMessage `json:"published"`
	Protocol  string          `json:"protocol"`
}

// ParseComposeConfigPorts extracts published TCP host ports from
// `docker compose config --format json` output for requestedServices and their
// transitive depends_on closure. When requestedServices is empty, all services
// in the document are included.
func ParseComposeConfigPorts(configJSON []byte, requestedServices []string) (string, []PublishedPort, error) {
	var doc composeConfigDoc
	if err := json.Unmarshal(configJSON, &doc); err != nil {
		return "", nil, fmt.Errorf("parsing compose config JSON: %w", err)
	}

	targetServices := resolveServiceClosure(doc.Services, requestedServices)
	var ports []PublishedPort
	seen := make(map[PublishedPort]struct{})

	for svcName := range targetServices {
		svc, ok := doc.Services[svcName]
		if !ok {
			continue
		}
		for _, p := range svc.Ports {
			if p.Protocol != "" && !strings.EqualFold(p.Protocol, "tcp") {
				continue
			}
			hostPorts, err := parsePublishedPortSpec(p.Published)
			if err != nil {
				return "", nil, fmt.Errorf("service %s published port: %w", svcName, err)
			}
			for i, hp := range hostPorts {
				target := p.Target
				if target > 0 && i > 0 {
					target += hp - hostPorts[0]
				}
				entry := PublishedPort{
					Service: svcName,
					HostIP:  strings.TrimSpace(p.HostIP),
					Port:    hp,
					Target:  target,
				}
				if _, dup := seen[entry]; dup {
					continue
				}
				seen[entry] = struct{}{}
				ports = append(ports, entry)
			}
		}
	}

	sort.Slice(ports, func(i, j int) bool {
		if ports[i].Port != ports[j].Port {
			return ports[i].Port < ports[j].Port
		}
		if ports[i].Service != ports[j].Service {
			return ports[i].Service < ports[j].Service
		}
		if ports[i].HostIP != ports[j].HostIP {
			return ports[i].HostIP < ports[j].HostIP
		}
		return ports[i].Target < ports[j].Target
	})

	return strings.TrimSpace(doc.Name), ports, nil
}

func resolveServiceClosure(services map[string]composeServiceConfig, requested []string) map[string]struct{} {
	selected := make(map[string]struct{})
	if len(requested) == 0 {
		for name := range services {
			selected[name] = struct{}{}
		}
		return selected
	}

	queue := make([]string, 0, len(requested))
	for _, name := range requested {
		if _, ok := selected[name]; ok {
			continue
		}
		selected[name] = struct{}{}
		queue = append(queue, name)
	}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		svc, ok := services[cur]
		if !ok {
			continue
		}
		for _, dep := range parseDependsOnNames(svc.DependsOn) {
			if _, ok := selected[dep]; ok {
				continue
			}
			selected[dep] = struct{}{}
			queue = append(queue, dep)
		}
	}
	return selected
}

func parseDependsOnNames(raw json.RawMessage) []string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil
		}
		names := make([]string, 0, len(obj))
		for k := range obj {
			names = append(names, k)
		}
		return names
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []string
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil
		}
		return list
	}
	return nil
}

func parsePublishedPortSpec(raw json.RawMessage) ([]uint16, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}

	var spec string
	if strings.HasPrefix(trimmed, "\"") {
		if err := json.Unmarshal(raw, &spec); err != nil {
			return nil, err
		}
	} else {
		var num uint16
		if err := json.Unmarshal(raw, &num); err != nil {
			return nil, err
		}
		if num == 0 {
			return nil, nil
		}
		return []uint16{num}, nil
	}

	return parsePortRange(spec)
}

func parsePortRange(spec string) ([]uint16, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	startStr, endStr, hasRange := strings.Cut(spec, "-")
	startVal, err := strconv.ParseUint(strings.TrimSpace(startStr), 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid port %q: %w", spec, err)
	}
	if !hasRange {
		if startVal == 0 {
			return nil, nil
		}
		return []uint16{uint16(startVal)}, nil
	}
	endVal, err := strconv.ParseUint(strings.TrimSpace(endStr), 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid port range %q: %w", spec, err)
	}
	if endVal < startVal {
		return nil, fmt.Errorf("invalid port range %q: end < start", spec)
	}
	start, end := uint16(startVal), uint16(endVal)
	ports := make([]uint16, 0, int(end-start)+1)
	for p := start; ; p++ {
		ports = append(ports, p)
		if p == end {
			break
		}
	}
	return ports, nil
}

// ParseDockerPSPorts parses the output of `docker ps --format {{.Ports}}` and
// returns every published TCP host address and port.
func ParseDockerPSPorts(output []byte) []Listener {
	var listeners []Listener
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, entry := range strings.Split(line, ",") {
			entry = strings.TrimSpace(entry)
			hostPart, containerPart, ok := strings.Cut(entry, "->")
			if !ok {
				continue
			}
			if _, proto, hasProto := strings.Cut(containerPart, "/"); hasProto && !strings.EqualFold(strings.TrimSpace(proto), "tcp") {
				continue
			}
			idx := strings.LastIndex(hostPart, ":")
			if idx < 0 {
				continue
			}
			ipStr := strings.TrimSpace(hostPart[:idx])
			ipStr = strings.TrimPrefix(ipStr, "[")
			ipStr = strings.TrimSuffix(ipStr, "]")
			portSpec := strings.TrimSpace(hostPart[idx+1:])

			ports, err := parsePortRange(portSpec)
			if err != nil || len(ports) == 0 {
				continue
			}

			var addr netip.Addr
			if ipStr != "" && ipStr != "*" {
				parsed, err := netip.ParseAddr(ipStr)
				if err != nil {
					continue
				}
				addr = parsed.Unmap()
			}
			for _, p := range ports {
				listeners = append(listeners, Listener{Addr: addr, Port: p})
			}
		}
	}
	return dedupAndSortListeners(listeners)
}
