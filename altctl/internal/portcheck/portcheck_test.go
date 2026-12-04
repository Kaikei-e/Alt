package portcheck

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/alt-project/altctl/internal/fsperm"
	"github.com/stretchr/testify/require"
)

const fixtureProcTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 10001 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 10002 1 0000000000000000 100 0 0 10 0
   2: 0A01A8C0:1538 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 10003 1 0000000000000000 100 0 0 10 0
   3: 0100007F:2328 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 10004 1 0000000000000000 100 0 0 10 0
   4: 0100007F:2422 0100007F:D432 06 00000000:00000000 00:00000000 00000000  1000        0 10005 1 0000000000000000 100 0 0 10 0
`

const fixtureProcTCP6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:1F90 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 20001 1 0000000000000000 100 0 0 10 0
   1: 00000000000000000000000001000000:1538 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 20002 1 0000000000000000 100 0 0 10 0
   2: 0000000000000000FFFF00000100007F:1E14 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 20003 1 0000000000000000 100 0 0 10 0
   3: 00000000000000000000000001000000:2328 00000000000000000000000001000000:C350 01 00000000:00000000 00:00000000 00000000  1000        0 20004 1 0000000000000000 100 0 0 10 0
`

func TestParseProcNetTCP_IPv4AndIPv6(t *testing.T) {
	v4, err := ParseProcNetTCP([]byte(fixtureProcTCP))
	require.NoError(t, err)
	require.ElementsMatch(t, []Listener{
		{Addr: netip.MustParseAddr("0.0.0.0"), Port: 80},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
		{Addr: netip.MustParseAddr("192.168.1.10"), Port: 5432},
	}, v4)

	v6, err := ParseProcNetTCP([]byte(fixtureProcTCP6))
	require.NoError(t, err)
	require.ElementsMatch(t, []Listener{
		{Addr: netip.MustParseAddr("::"), Port: 8080},
		{Addr: netip.MustParseAddr("::1"), Port: 5432},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 7700},
	}, v6)
}

func TestReadListeners_CombinesFilesAndHandlesMissingTCP6(t *testing.T) {
	dir := t.TempDir()
	tcpPath := filepath.Join(dir, "tcp")
	tcp6Path := filepath.Join(dir, "tcp6")
	require.NoError(t, os.WriteFile(tcpPath, []byte(fixtureProcTCP), fsperm.GeneratedFile))
	require.NoError(t, os.WriteFile(tcp6Path, []byte(fixtureProcTCP6), fsperm.GeneratedFile))

	listeners, err := ReadListeners(tcpPath, tcp6Path)
	require.NoError(t, err)
	require.ElementsMatch(t, []Listener{
		{Addr: netip.MustParseAddr("0.0.0.0"), Port: 80},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
		{Addr: netip.MustParseAddr("192.168.1.10"), Port: 5432},
		{Addr: netip.MustParseAddr("::"), Port: 8080},
		{Addr: netip.MustParseAddr("::1"), Port: 5432},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 7700},
	}, listeners)

	// Missing tcp6 is valid on IPv6-disabled Linux hosts.
	v4Only, err := ReadListeners(tcpPath, filepath.Join(dir, "missing-tcp6"))
	require.NoError(t, err)
	require.Len(t, v4Only, 3)
}

func TestReadListeners_UnreadableTCPReturnsSentinel(t *testing.T) {
	dir := t.TempDir()
	_, err := ReadListeners(filepath.Join(dir, "no-such-tcp"), filepath.Join(dir, "no-such-tcp6"))
	require.Error(t, err)
	require.ErrorIs(t, err, ErrProcUnreadable)
}

func TestParseComposeConfigPorts_ScopesToRequestedServicesAndTransitiveDeps(t *testing.T) {
	configJSON := []byte(`{
		"name": "alt",
		"services": {
			"plecto-proxy": {
				"depends_on": {
					"alt-backend": {"condition": "service_healthy"}
				},
				"ports": [
					{"mode": "ingress", "target": 8443, "published": "80", "protocol": "tcp"},
					{"mode": "ingress", "host_ip": "127.0.0.1", "target": 8080, "published": "8080", "protocol": "tcp"}
				]
			},
			"alt-backend": {
				"depends_on": {
					"db": {"condition": "service_healthy"}
				},
				"ports": [
					{"host_ip": "127.0.0.1", "target": 9000, "published": 9000, "protocol": "tcp"},
					{"host_ip": "127.0.0.1", "target": 9101, "published": "9101-9102", "protocol": "tcp"},
					{"host_ip": "127.0.0.1", "target": 53, "published": "5353", "protocol": "udp"},
					{"target": 9999, "published": "", "protocol": "tcp"}
				]
			},
			"db": {
				"ports": [
					{"host_ip": "127.0.0.1", "target": 5432, "published": "5432", "protocol": "tcp"}
				]
			},
			"clickhouse": {
				"ports": [
					{"host_ip": "127.0.0.1", "target": 8123, "published": "8123", "protocol": "tcp"}
				]
			}
		}
	}`)

	project, ports, err := ParseComposeConfigPorts(configJSON, []string{"plecto-proxy"})
	require.NoError(t, err)
	require.Equal(t, "alt", project)
	require.Equal(t, []PublishedPort{
		{Service: "plecto-proxy", HostIP: "", Port: 80, Target: 8443},
		{Service: "db", HostIP: "127.0.0.1", Port: 5432, Target: 5432},
		{Service: "plecto-proxy", HostIP: "127.0.0.1", Port: 8080, Target: 8080},
		{Service: "alt-backend", HostIP: "127.0.0.1", Port: 9000, Target: 9000},
		{Service: "alt-backend", HostIP: "127.0.0.1", Port: 9101, Target: 9101},
		{Service: "alt-backend", HostIP: "127.0.0.1", Port: 9102, Target: 9102},
	}, ports)
}

func TestParseDockerPSPorts(t *testing.T) {
	raw := []byte(
		"0.0.0.0:80->8443/tcp, [::]:80->8443/tcp, 127.0.0.1:8080->8080/tcp\n" +
			":::4433->4433/tcp, [::1]:5432->5432/tcp, 127.0.0.1:9101-9102->9101-9102/tcp\n" +
			"0.0.0.0:53->53/udp, 5432/tcp\n",
	)
	got := ParseDockerPSPorts(raw)
	require.ElementsMatch(t, []Listener{
		{Addr: netip.MustParseAddr("0.0.0.0"), Port: 80},
		{Addr: netip.MustParseAddr("::"), Port: 80},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
		{Addr: netip.MustParseAddr("::"), Port: 4433},
		{Addr: netip.MustParseAddr("::1"), Port: 5432},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 9101},
		{Addr: netip.MustParseAddr("127.0.0.1"), Port: 9102},
	}, got)
}

func TestFindConflicts_WildcardAndSpecificIPRules(t *testing.T) {
	t.Run("wildcard published conflicts with any listener on that port", func(t *testing.T) {
		published := []PublishedPort{
			{Service: "plecto-proxy", HostIP: "", Port: 80, Target: 8443},
			{Service: "svc-v4", HostIP: "0.0.0.0", Port: 81, Target: 81},
			{Service: "svc-v6", HostIP: "::", Port: 82, Target: 82},
		}
		listeners := []Listener{
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 80},
			{Addr: netip.MustParseAddr("::1"), Port: 81},
			{Addr: netip.MustParseAddr("192.168.1.5"), Port: 82},
		}
		conflicts := FindConflicts(published, listeners, nil)
		require.Len(t, conflicts, 3)
	})

	t.Run("specific IP conflicts with same IP or wildcard, not other specific IP", func(t *testing.T) {
		published := []PublishedPort{
			{Service: "same-ip", HostIP: "127.0.0.1", Port: 8080, Target: 8080},
			{Service: "vs-v4-wild", HostIP: "127.0.0.1", Port: 8081, Target: 8081},
			{Service: "vs-v6-wild", HostIP: "127.0.0.1", Port: 8082, Target: 8082},
			{Service: "vs-other-v4", HostIP: "127.0.0.1", Port: 8083, Target: 8083},
			{Service: "vs-v6-loopback", HostIP: "127.0.0.1", Port: 8084, Target: 8084},
		}
		listeners := []Listener{
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
			{Addr: netip.MustParseAddr("0.0.0.0"), Port: 8081},
			{Addr: netip.MustParseAddr("::"), Port: 8082},
			{Addr: netip.MustParseAddr("192.168.1.10"), Port: 8083},
			{Addr: netip.MustParseAddr("::1"), Port: 8084},
		}
		conflicts := FindConflicts(published, listeners, nil)
		require.Len(t, conflicts, 3)
		require.Equal(t, "same-ip", conflicts[0].Published.Service)
		require.Equal(t, "vs-v4-wild", conflicts[1].Published.Service)
		require.Equal(t, "vs-v6-wild", conflicts[2].Published.Service)
	})

	t.Run("project-owned ports are excluded while external listeners still conflict", func(t *testing.T) {
		published := []PublishedPort{
			{Service: "plecto-proxy", HostIP: "", Port: 80, Target: 8443},
			{Service: "plecto-proxy", HostIP: "127.0.0.1", Port: 8080, Target: 8080},
			{Service: "db", HostIP: "127.0.0.1", Port: 5432, Target: 5432},
		}
		listeners := []Listener{
			{Addr: netip.MustParseAddr("0.0.0.0"), Port: 80},
			{Addr: netip.MustParseAddr("::"), Port: 80},
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 5432},
		}
		projectOwned := []Listener{
			{Addr: netip.MustParseAddr("0.0.0.0"), Port: 80},
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
		}
		conflicts := FindConflicts(published, listeners, projectOwned)
		require.Len(t, conflicts, 1)
		require.Equal(t, "db", conflicts[0].Published.Service)
		require.Equal(t, uint16(5432), conflicts[0].Published.Port)
	})
}

func TestSelectFreeAdminPort(t *testing.T) {
	t.Run("returns no selection when 8080 is free", func(t *testing.T) {
		port, needed, err := SelectFreeAdminPort(nil, nil, AdminPortRangeStart, AdminPortRangeEnd)
		require.NoError(t, err)
		require.False(t, needed)
		require.Equal(t, uint16(0), port)
	})

	t.Run("returns no selection when 8080 is owned by the project", func(t *testing.T) {
		listeners := []Listener{{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080}}
		owned := []Listener{{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080}}
		port, needed, err := SelectFreeAdminPort(listeners, owned, AdminPortRangeStart, AdminPortRangeEnd)
		require.NoError(t, err)
		require.False(t, needed)
		require.Equal(t, uint16(0), port)
	})

	t.Run("picks 18080 when 8080 is taken by external IPv6 wildcard listener", func(t *testing.T) {
		listeners := []Listener{{Addr: netip.MustParseAddr("::"), Port: 8080}}
		port, needed, err := SelectFreeAdminPort(listeners, nil, AdminPortRangeStart, AdminPortRangeEnd)
		require.NoError(t, err)
		require.True(t, needed)
		require.Equal(t, uint16(18080), port)
	})

	t.Run("picks 18081 when 8080 and 18080 are taken", func(t *testing.T) {
		listeners := []Listener{
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 18080},
		}
		port, needed, err := SelectFreeAdminPort(listeners, nil, AdminPortRangeStart, AdminPortRangeEnd)
		require.NoError(t, err)
		require.True(t, needed)
		require.Equal(t, uint16(18081), port)
	})

	t.Run("errors when entire range is occupied", func(t *testing.T) {
		listeners := []Listener{
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 8080},
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 18080},
			{Addr: netip.MustParseAddr("127.0.0.1"), Port: 18081},
		}
		_, needed, err := SelectFreeAdminPort(listeners, nil, 18080, 18081)
		require.True(t, needed)
		require.Error(t, err)
	})
}
