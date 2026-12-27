//go:build !windows

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestFIFORejectsWritesWithoutBlockingLaterSaves(t *testing.T) {
	for _, operation := range []string{"save", "rename", "copy"} {
		t.Run(operation, func(t *testing.T) {
			env := newBoundaryTestEnv(t)
			dir := t.TempDir()
			fifo := filepath.Join(dir, "fifo.md")
			if err := syscall.Mkfifo(fifo, 0o600); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(dir, "source.md")
			revision := writeDoc(t, source, "original")
			endpoint := "/api/rename"
			body := map[string]interface{}{"new_path": fifo, "content": "replacement", "overwrite": true}
			switch operation {
			case "save":
				endpoint = "/api/save"
				body = map[string]interface{}{"path": fifo, "content": "replacement", "force": true}
			case "rename":
				body["old_path"] = source
				body["expected_revision"] = revision
			case "copy":
				body["source_path"] = source
			}
			request, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			type result struct {
				status int
				body   []byte
				err    error
			}
			done := make(chan result, 1)
			go func() {
				status, data, err := env.do("POST", endpoint, string(request))
				done <- result{status, data, err}
			}()
			select {
			case res := <-done:
				if res.err != nil || res.status < 400 {
					t.Fatalf("FIFO write: status=%d body=%s err=%v", res.status, res.body, res.err)
				}
			case <-time.After(2 * time.Second):
				// Release an old implementation blocked opening or reading the FIFO,
				// so the HTTP server can shut down even on regression.
				fd, err := syscall.Open(fifo, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
				if err == nil {
					_ = syscall.Close(fd)
				}
				t.Fatal("FIFO write did not respond within the timeout")
			}
			info, err := os.Lstat(fifo)
			if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Fatalf("FIFO was changed: info=%v err=%v", info, err)
			}
			if got := readDoc(t, source); got != "original" {
				t.Fatalf("source changed: %q", got)
			}
			status, response := env.save(t, map[string]interface{}{"path": filepath.Join(dir, "normal.md"), "content": "saved"})
			if status != http.StatusOK {
				t.Fatalf("subsequent save: status=%d body=%v", status, response)
			}
			if got := readDoc(t, filepath.Join(dir, "normal.md")); got != "saved" {
				t.Fatalf("subsequent save content: %q", got)
			}
		})
	}
}
