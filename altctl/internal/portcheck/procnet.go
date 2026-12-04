// Package portcheck inspects Linux /proc/net/tcp{,6} host listeners and
// Docker Compose published ports to detect host port conflicts before
// starting containers.
package portcheck

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	// DefaultProcTCPPath is the Linux kernel IPv4 TCP socket table.
	DefaultProcTCPPath = "/proc/net/tcp"
	// DefaultProcTCP6Path is the Linux kernel IPv6 TCP socket table.
	DefaultProcTCP6Path = "/proc/net/tcp6"

	tcpListenState = "0A"
)

// ErrProcUnreadable indicates that /proc/net/tcp could not be read (for example
// on non-Linux hosts or restricted environments).
var ErrProcUnreadable = errors.New("proc net tcp table unreadable")

// Listener represents a listening TCP socket on the host.
type Listener struct {
	Addr netip.Addr
	Port uint16
}

// String formats the listener as host:port (bracketing IPv6 addresses).
func (l Listener) String() string {
	host := "0.0.0.0"
	if l.Addr.IsValid() {
		host = l.Addr.String()
	}
	return net.JoinHostPort(host, strconv.Itoa(int(l.Port)))
}

// ReadListeners reads listening TCP sockets from tcpPath and tcp6Path.
// An unreadable tcpPath returns an error wrapping ErrProcUnreadable.
// A missing tcp6Path is ignored so IPv6-disabled Linux hosts still work.
func ReadListeners(tcpPath, tcp6Path string) ([]Listener, error) {
	v4Data, err := readFileUnderParent(tcpPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrProcUnreadable, err)
	}
	listeners, err := ParseProcNetTCP(v4Data)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", tcpPath, err)
	}

	if tcp6Path != "" {
		v6Data, err := readFileUnderParent(tcp6Path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%w: %w", ErrProcUnreadable, err)
			}
		} else {
			v6Listeners, err := ParseProcNetTCP(v6Data)
			if err != nil {
				return nil, fmt.Errorf("parsing %s: %w", tcp6Path, err)
			}
			listeners = append(listeners, v6Listeners...)
		}
	}

	return dedupAndSortListeners(listeners), nil
}

func readFileUnderParent(path string) ([]byte, error) {
	if path == "" {
		return nil, os.ErrNotExist
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(base)
}

// ParseProcNetTCP parses Linux /proc/net/tcp or /proc/net/tcp6 contents and
// returns all sockets in LISTEN state (0A).
func ParseProcNetTCP(data []byte) ([]Listener, error) {
	var listeners []Listener
	lines := strings.Split(string(data), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "sl") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if !strings.EqualFold(fields[3], tcpListenState) {
			continue
		}
		addrHex, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			return nil, fmt.Errorf("malformed local address %q", fields[1])
		}
		portVal, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			return nil, fmt.Errorf("parsing port %q: %w", portHex, err)
		}
		addr, err := parseProcHexAddr(addrHex)
		if err != nil {
			return nil, fmt.Errorf("parsing address %q: %w", addrHex, err)
		}
		listeners = append(listeners, Listener{
			Addr: addr,
			Port: uint16(portVal),
		})
	}
	return dedupAndSortListeners(listeners), nil
}

// parseProcHexAddr decodes the hex IP representation used by Linux procfs.
// The kernel formats each 32-bit word in host byte order (%08X), so putting
// each parsed word with NativeEndian reproduces the original network-order bytes.
func parseProcHexAddr(hexStr string) (netip.Addr, error) {
	switch len(hexStr) {
	case 8:
		word, err := strconv.ParseUint(hexStr, 16, 32)
		if err != nil {
			return netip.Addr{}, err
		}
		var b [4]byte
		binary.NativeEndian.PutUint32(b[:], uint32(word))
		return netip.AddrFrom4(b), nil
	case 32:
		var b [16]byte
		for i := 0; i < 4; i++ {
			word, err := strconv.ParseUint(hexStr[i*8:(i+1)*8], 16, 32)
			if err != nil {
				return netip.Addr{}, err
			}
			binary.NativeEndian.PutUint32(b[i*4:(i+1)*4], uint32(word))
		}
		return netip.AddrFrom16(b).Unmap(), nil
	default:
		return netip.Addr{}, fmt.Errorf("unexpected hex address length %d", len(hexStr))
	}
}

func dedupAndSortListeners(in []Listener) []Listener {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[Listener]struct{}, len(in))
	out := make([]Listener, 0, len(in))
	for _, l := range in {
		if _, ok := seen[l]; ok {
			continue
		}
		seen[l] = struct{}{}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Addr.Compare(out[j].Addr) < 0
	})
	return out
}
