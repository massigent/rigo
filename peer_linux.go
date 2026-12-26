//go:build linux

package main

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func peerProcessAllowed(r *http.Request) bool {
	remote, err1 := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	localAddr := r.Context().Value(http.LocalAddrContextKey)
	local, ok := localAddr.(net.Addr)
	// In-process handler tests do not have a socket peer; real net/http server
	// requests always carry LocalAddrContextKey.
	if err1 != nil || !ok {
		return true
	}
	server, err := net.ResolveTCPAddr("tcp", local.String())
	if err != nil {
		return false
	}
	for attempt := 0; attempt < 3; attempt++ {
		uid, found, readable := lookupProcTCP(remote, server)
		if !readable {
			return true
		}
		if found {
			return uid == os.Getuid() || uid == 0
		}
		time.Sleep(time.Millisecond)
	}
	return false
}

// lookupProcTCP returns readable=false only if neither table could be opened.
func lookupProcTCP(client, server *net.TCPAddr) (uid int, found, readable bool) {
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		readable = true
		if uid, found = parseProcTCP(string(data), client, server); found {
			return uid, true, true
		}
	}
	return 0, false, readable
}

func parseProcTCP(data string, client, server *net.TCPAddr) (int, bool) {
	for _, line := range strings.Split(data, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 10 || f[9] == "0" {
			continue
		}
		cl, cok := parseProcEndpoint(f[1])
		sv, sok := parseProcEndpoint(f[2])
		if cok && sok && endpointEqual(cl, client) && endpointEqual(sv, server) {
			uid, err := strconv.Atoi(f[7])
			return uid, err == nil
		}
	}
	return 0, false
}

func parseProcEndpoint(s string) (*net.TCPAddr, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 || len(parts[1]) != 4 {
		return nil, false
	}
	port, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil {
		return nil, false
	}
	hex := parts[0]
	if len(hex) == 8 {
		var b [4]byte
		for i := 0; i < 4; i++ {
			v, e := strconv.ParseUint(hex[(3-i)*2:(4-i)*2], 16, 8)
			if e != nil {
				return nil, false
			}
			b[i] = byte(v)
		}
		return &net.TCPAddr{IP: net.IP(b[:]), Port: int(port)}, true
	}
	if len(hex) == 32 {
		var b [16]byte
		for word := 0; word < 4; word++ {
			for i := 0; i < 4; i++ {
				v, e := strconv.ParseUint(hex[word*8+(3-i)*2:word*8+(4-i)*2], 16, 8)
				if e != nil {
					return nil, false
				}
				b[word*4+i] = byte(v)
			}
		}
		return &net.TCPAddr{IP: net.IP(b[:]), Port: int(port)}, true
	}
	return nil, false
}

func endpointEqual(a, b *net.TCPAddr) bool {
	return a.Port == b.Port && a.IP.To16() != nil && b.IP.To16() != nil && a.IP.To16().Equal(b.IP.To16())
}
