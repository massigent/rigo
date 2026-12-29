package main

import (
	"net"
	"net/http"
)

// reopenDesktopWindow retains the existing browser behaviour except when the
// primary owns a native window, which must never spawn a second window.
func reopenDesktopWindow(url string, forceApp bool) {
	if !nativeDesktopEnabled(forceApp) {
		go openDesktopWindow(url, forceApp)
	}
}

func serveBrowser(server *http.Server, listener net.Listener, url string, launch, forceApp bool) error {
	if launch {
		go openDesktopWindow(url, forceApp)
	}
	return server.Serve(listener)
}
