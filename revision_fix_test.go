package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestRenameSnapshotsVerifiedSourceWithoutHistory(t *testing.T) {
	for _, mode := range []string{"move", "same", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			_, h, _ := histTestSetup(t)
			dir := t.TempDir()
			source := filepath.Join(dir, "source.md")
			dest := filepath.Join(dir, "dest.md")
			histWriteFile(t, source, "original")
			if mode == "same" {
				dest = source
			}
			if mode == "symlink" {
				if runtime.GOOS == "windows" {
					t.Skip("symlink permissions")
				}
				link := filepath.Join(dir, "link.md")
				if err := os.Symlink(source, link); err != nil {
					t.Skip(err)
				}
				source, dest = link, link
			}
			rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{"old_path": source, "new_path": dest, "content": "edited", "expected_revision": contentRevision([]byte("original"))})
			if rec.Code != 200 {
				t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
			}
			got := histContents(t, h, dest)
			if len(got) != 1 || got[0] != "original" {
				t.Fatalf("history = %q", got)
			}
		})
	}
}

func TestRenameRefusesWhenSnapshotFails(t *testing.T) {
	for _, overwrite := range []bool{false, true} {
		t.Run(strconv.FormatBool(overwrite), func(t *testing.T) {
			home, h, _ := histTestSetup(t)
			dir := t.TempDir()
			src, dst := filepath.Join(dir, "src.md"), filepath.Join(dir, "dst.md")
			histWriteFile(t, src, "source")
			if overwrite {
				histWriteFile(t, dst, "destination")
			}
			if err := os.MkdirAll(filepath.Join(home, ".rigo"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".rigo", "history"), []byte("blocked"), 0600); err != nil {
				t.Fatal(err)
			}
			rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{"old_path": src, "new_path": dst, "content": "edited", "expected_revision": contentRevision([]byte("source")), "overwrite": overwrite})
			if rec.Code == 200 {
				t.Fatal("rename succeeded without backup")
			}
			b, _ := os.ReadFile(src)
			if string(b) != "source" {
				t.Fatalf("source=%q", b)
			}
			b, err := os.ReadFile(dst)
			if overwrite && (err != nil || string(b) != "destination") {
				t.Fatalf("destination=%q err=%v", b, err)
			}
			if !overwrite && !os.IsNotExist(err) {
				t.Fatalf("destination created: %v", err)
			}
		})
	}
}

func TestForwardRejectsUnrelatedServerWithoutSendingSecret(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sentSecret := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Rigo-Control") != "" {
			sentSecret = true
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	os.MkdirAll(filepath.Join(home, ".rigo"), 0700)
	b, _ := json.Marshal(instanceInfo{Port: port, Control: "secret"})
	os.WriteFile(instanceLockPath(), b, 0600)
	if forwardToPrimary(nil) {
		t.Fatal("unrelated service accepted")
	}
	if sentSecret {
		t.Fatal("secret disclosed")
	}
	if _, err := os.Stat(instanceLockPath()); !os.IsNotExist(err) {
		t.Fatalf("stale lock remains: %v", err)
	}
}

func TestForwardRemovesLockForLiveRigoWithWrongSecret(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := controlToken
	controlToken = "actual-secret"
	t.Cleanup(func() { controlToken = old })
	server := httptest.NewServer(http.HandlerFunc(handleInternalOpen))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	if err := os.MkdirAll(filepath.Join(home, ".rigo"), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(instanceInfo{Port: port, Control: "stale-secret"})
	if err := os.WriteFile(instanceLockPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if forwardToPrimary(nil) {
		t.Fatal("wrong secret identified live Rigo as the lock owner")
	}
	if _, err := os.Stat(instanceLockPath()); !os.IsNotExist(err) {
		t.Fatalf("stale lock remains: %v", err)
	}
}

func TestCopyRefusesCorruptedDestinationSnapshot(t *testing.T) {
	_, h, now := histTestSetup(t)
	root := t.TempDir()
	source, destination := filepath.Join(root, "source.md"), filepath.Join(root, "destination.md")
	histWriteFile(t, source, "source")
	histWriteFile(t, destination, "destination")
	real := historyPathAfterReplacement(destination)
	entry, _, err := writeHistorySnapshot(real, []byte("destination"), contentRevision([]byte("destination")), *now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(historyDirFor(real), entry.ID+".md"), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{"old_path": "", "source_path": source, "new_path": destination, "content": "copy", "overwrite": true})
	if rec.Code == 200 {
		t.Fatal("copy succeeded without a valid overwritten-destination snapshot")
	}
	for path, want := range map[string]string{source: "source", destination: "destination"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("%s=%q err=%v", path, got, err)
		}
	}
	if got := histContents(t, h, source); len(got) != 0 {
		t.Fatalf("copy changed source history: %q", got)
	}
}

func TestForwardAfterValidProofAcceptsAnyPostResponse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	secret := "test-secret"
	sawPost := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.Header.Get("X-Rigo-Control") != "" {
				t.Error("secret sent in probe")
			}
			challenge, err := hex.DecodeString(r.Header.Get("X-Rigo-Challenge"))
			if err != nil {
				t.Error(err)
				return
			}
			mac := hmac.New(sha256.New, []byte(secret))
			_, _ = mac.Write(challenge)
			w.Header().Set("X-Rigo-Proof", hex.EncodeToString(mac.Sum(nil)))
			http.Error(w, "probe", 405)
			return
		}
		sawPost = true
		if r.Header.Get("X-Rigo-Control") != secret {
			t.Error("missing control secret")
		}
		http.Error(w, "refused", 403)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	if err := os.MkdirAll(filepath.Join(home, ".rigo"), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(instanceInfo{Port: port, Control: secret})
	if err := os.WriteFile(instanceLockPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if !forwardToPrimary(nil) || !sawPost {
		t.Fatal("valid owner refusal must count as forwarding")
	}
	if _, err := os.Stat(instanceLockPath()); err != nil {
		t.Fatalf("valid lock removed: %v", err)
	}
}

func TestRenameSnapshotFailureDoesNotCreateDestinationDirectory(t *testing.T) {
	home, h, _ := histTestSetup(t)
	root := t.TempDir()
	source := filepath.Join(root, "source.md")
	destination := filepath.Join(root, "new", "dest.md")
	histWriteFile(t, source, "original")
	if err := os.MkdirAll(filepath.Join(home, ".rigo"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".rigo", "history"), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{"old_path": source, "new_path": destination, "content": "edited", "expected_revision": contentRevision([]byte("original"))})
	if rec.Code == 200 {
		t.Fatal("rename without snapshot succeeded")
	}
	if _, err := os.Stat(filepath.Dir(destination)); !os.IsNotExist(err) {
		t.Fatalf("destination directory created: %v", err)
	}
}
