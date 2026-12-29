//go:build (windows || darwin) && webview

package main

import (
	"fmt"
	"net"
	"net/http"
	"runtime"

	"github.com/crgimenes/glaze"
)

func nativeDesktopEnabled(forceApp bool) bool { return forceApp }

func serveApplication(server *http.Server, listener net.Listener, url string, launch, forceApp bool, shutdown func()) error {
	if !launch || !forceApp {
		return serveBrowser(server, listener, url, launch, forceApp)
	}
	w, err := glaze.NewWithOptions(glaze.Options{Ephemeral: runtime.GOOS == "darwin"})
	if err != nil {
		return fmt.Errorf("impossibile inizializzare la finestra WebView nativa: %w", err)
	}
	defer w.Destroy()
	w.SetTitle("Rigo")
	w.SetSize(1200, 800, glaze.HintNone)
	// The preview keeps external links from opening extra windows, matching
	// the Linux WebKit policy that refuses new-window decisions.
	w.Init("window.open = function () { return null; };")
	served := make(chan error, 1)
	runDone := make(chan struct{})
	go func() {
		err := server.Serve(listener)
		select {
		case <-runDone:
		default:
			w.Terminate()
		}
		served <- err
	}()
	w.Navigate(url)
	w.Run()
	close(runDone)
	shutdown()
	err = <-served
	return err
}
