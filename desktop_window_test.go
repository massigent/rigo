package main

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServeApplicationWithoutWindow(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ready")
	})}
	done := make(chan error, 1)
	go func() {
		done <- serveApplication(server, listener, "http://"+listener.Addr().String(), false, true, func() {})
	}()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + listener.Addr().String())
	if err != nil {
		_ = server.Close()
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || string(body) != "ready" {
		t.Errorf("response = %q, %v", body, err)
	}
	_ = server.Close()
	if err := <-done; err != http.ErrServerClosed {
		t.Errorf("Serve returned %v, want ErrServerClosed", err)
	}
}
