//go:build linux

package main

import (
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestPeerBoundaryRejectsEveryRouteBeforeHandlers(t *testing.T) {
	env := newBoundaryTestEnv(t)
	env.boundary.verifyPeer = func(*http.Request) bool { return false }
	cases := []struct {
		method, path string
		headers      map[string]string
	}{
		{"GET", "/api/init", nil},
		{"GET", "/", nil},
		{"GET", "/static/app.js", nil},
		{"GET", "/api/file?path=anything", map[string]string{"X-Rigo-Token": appToken}},
		{"POST", "/api/internal/open", nil},
	}
	for _, tc := range cases {
		resp, body := env.request(tc.method, tc.path, "", tc.headers, nil, strings.NewReader(`{}`))
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", tc.method, tc.path, resp.StatusCode)
		}
		if tc.path == "/api/init" && strings.Contains(string(body), appToken) {
			t.Error("denied /api/init exposed UI token")
		}
	}
}

func TestPeerBoundaryAllowsRealLoopbackClient(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /proc peer ownership check")
	}
	env := newBoundaryTestEnv(t)
	resp, _ := env.request("GET", "/api/init", "", nil, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("same-user loopback request = %d, want 200", resp.StatusCode)
	}
}

func TestParseProcTCPPeerRows(t *testing.T) {
	client := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0x1234}
	server := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0x5678}
	// /proc encodes each IPv4 address as a little-endian 32-bit word; tcp6
	// encodes four little-endian words (including v4-mapped addresses).
	cases := []struct {
		name, data string
		want       int
		found      bool
	}{
		{"other uid", "sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n0: 0100007F:1234 0100007F:5678 01 0:0 0:0 0 1001 0 1\n", 1001, true},
		{"same uid", "sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n0: 0100007F:1234 0100007F:5678 01 0:0 0:0 0 1000 0 1\n", 1000, true},
		{"root", "sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n0: 0100007F:1234 0100007F:5678 01 0:0 0:0 0 0 0 1\n", 0, true},
		{"orphan root socket inode zero", "sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n0: 0100007F:1234 0100007F:5678 06 0:0 0:0 0 0 0 0\n", 0, false},
		{"server row not client", "sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n0: 0100007F:5678 0100007F:1234 01 0:0 0:0 0 1000 0 1\n", 0, false},
		{"absent", "sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseProcTCP(tc.data, client, server)
			if got != tc.want || ok != tc.found {
				t.Fatalf("got (%d,%v), want (%d,%v)", got, ok, tc.want, tc.found)
			}
		})
	}
	mappedClient := &net.TCPAddr{IP: net.ParseIP("::ffff:127.0.0.1"), Port: client.Port}
	mappedServer := &net.TCPAddr{IP: net.ParseIP("::ffff:127.0.0.1"), Port: server.Port}
	mappedLine := "0: 0000000000000000FFFF00000100007F:" + strconv.FormatInt(int64(client.Port), 16) + " 0000000000000000FFFF00000100007F:" + strconv.FormatInt(int64(server.Port), 16) + " 01 0:0 0:0 0 1000 0 1\n"
	if uid, ok := parseProcTCP("header\n"+mappedLine, mappedClient, mappedServer); !ok || uid != 1000 {
		t.Fatalf("v4-mapped tcp6 row = (%d,%v)", uid, ok)
	}
}
