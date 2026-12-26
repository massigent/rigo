//go:build darwin

package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func peerProcessAllowed(r *http.Request) bool {
	if os.Getuid() == 0 {
		return true
	}
	remote, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if err != nil {
		return true // in-process handler tests have no socket peer
	}
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return true // real net/http server requests always carry LocalAddrContextKey
	}
	server, err := net.ResolveTCPAddr("tcp", local.String())
	if err != nil {
		return false
	}
	cache := cachedPeerConnection(r)
	if cache != nil {
		cache.mu.Lock()
		cached := cache.positiveUser
		cache.mu.Unlock()
		if cached {
			return true
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-a", "-u", strconv.Itoa(os.Getuid()), "-nP", "-iTCP:"+strconv.Itoa(remote.Port), "-Fn")
	out, err := cmd.Output()
	if err != nil {
		if _, statErr := os.Stat("/usr/sbin/lsof"); statErr != nil {
			return true
		}
		return false
	}
	// lsof emits p/f/n records; match a client-side endpoint pointing at our server.
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.HasPrefix(line, "n") {
			continue
		}
		name := strings.TrimPrefix(line, "n")
		sep := strings.LastIndex(name, "->")
		if sep < 0 {
			continue
		}
		left, right := name[:sep], name[sep+2:]
		if endpointTextHasPort(left, remote.Port) && endpointTextHasPort(right, server.Port) {
			if cache != nil {
				cache.mu.Lock()
				cache.positiveUser = true
				cache.mu.Unlock()
			}
			return true
		}
	}
	return false
}

func endpointTextHasPort(s string, port int) bool {
	return strings.HasSuffix(s, ":"+strconv.Itoa(port))
}
