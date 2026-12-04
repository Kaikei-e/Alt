package portcheck

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// Conflict records a published compose port blocked by a non-project host listener.
type Conflict struct {
	Published PublishedPort
	Listener  Listener
}

// FindConflicts checks every published port against host listeners, ignoring
// listeners already owned by running containers of the same compose project.
// A port published on all interfaces (empty, 0.0.0.0, ::) conflicts with any
// listener on that port; a port published on a specific IP conflicts with a
// listener on that exact IP or on a wildcard address.
func FindConflicts(published []PublishedPort, listeners []Listener, projectOwned []Listener) []Conflict {
	external := make([]Listener, 0, len(listeners))
	for _, l := range listeners {
		if listenerOwnedByProject(l, projectOwned) {
			continue
		}
		external = append(external, l)
	}

	var conflicts []Conflict
	for _, pub := range published {
		pubAddr := parsePublishedHostIP(pub.HostIP)
		for _, lis := range external {
			if pub.Port != lis.Port {
				continue
			}
			if addressesConflict(pubAddr, lis.Addr) {
				conflicts = append(conflicts, Conflict{
					Published: pub,
					Listener:  lis,
				})
				break
			}
		}
	}

	sort.Slice(conflicts, func(i, j int) bool {
		if conflicts[i].Published.Port != conflicts[j].Published.Port {
			return conflicts[i].Published.Port < conflicts[j].Published.Port
		}
		if conflicts[i].Published.Service != conflicts[j].Published.Service {
			return conflicts[i].Published.Service < conflicts[j].Published.Service
		}
		return conflicts[i].Published.HostIP < conflicts[j].Published.HostIP
	})
	return conflicts
}

// SelectFreeAdminPort checks whether 127.0.0.1:8080 is blocked by a non-project
// listener. When blocked, it returns the first port in [startPort, endPort]
// that has no host listener in listeners.
func SelectFreeAdminPort(listeners []Listener, projectOwned []Listener, startPort, endPort uint16) (uint16, bool, error) {
	defaultAdmin := PublishedPort{
		Service: PlectoServiceName,
		HostIP:  "127.0.0.1",
		Port:    PlectoAdminDefaultHostPort,
		Target:  PlectoAdminContainerPort,
	}
	conflicts := FindConflicts([]PublishedPort{defaultAdmin}, listeners, projectOwned)
	if len(conflicts) == 0 {
		return 0, false, nil
	}

	usedPorts := make(map[uint16]struct{}, len(listeners))
	for _, l := range listeners {
		usedPorts[l.Port] = struct{}{}
	}
	for p := startPort; startPort <= endPort; p++ {
		if _, busy := usedPorts[p]; !busy {
			return p, true, nil
		}
		if p == endPort {
			break
		}
	}
	return 0, true, fmt.Errorf("no free port available in range %d-%d", startPort, endPort)
}

func isWildcardAddr(addr netip.Addr) bool {
	return !addr.IsValid() || addr.IsUnspecified()
}

func parsePublishedHostIP(hostIP string) netip.Addr {
	trimmed := strings.TrimSpace(hostIP)
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	if trimmed == "" || trimmed == "*" {
		return netip.Addr{}
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}

func addressesConflict(pubAddr, lisAddr netip.Addr) bool {
	if isWildcardAddr(pubAddr) || isWildcardAddr(lisAddr) {
		return true
	}
	return pubAddr == lisAddr
}

func listenerOwnedByProject(listener Listener, projectOwned []Listener) bool {
	for _, owned := range projectOwned {
		if owned.Port != listener.Port {
			continue
		}
		if owned.Addr == listener.Addr {
			return true
		}
		if isWildcardAddr(owned.Addr) && isWildcardAddr(listener.Addr) {
			return true
		}
	}
	return false
}
