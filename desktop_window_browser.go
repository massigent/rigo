//go:build !webview || (!linux && !windows && !darwin) || (linux && !cgo)

package main

import (
	"net"
	"net/http"
)

func nativeDesktopEnabled(bool) bool { return false }

func serveApplication(server *http.Server, listener net.Listener, url string, launch, forceApp bool, _ func()) error {
	return serveBrowser(server, listener, url, launch, forceApp)
}
