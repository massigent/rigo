package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPreviewStateIsolation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	previous := stateDirectoryName
	t.Cleanup(func() { stateDirectoryName = previous })
	stateDirectoryName = ".rigo-webview-preview"
	preview := filepath.Join(home, stateDirectoryName)
	for name, got := range map[string]string{
		"state": stateDir(), "lock": instanceLockPath(), "port": instancePortPath(),
		"profile": browserProfileDir(), "history": historyRootDir(), "drafts": draftsRootDir(),
	} {
		want := preview
		switch name {
		case "lock":
			want = filepath.Join(preview, "instance.lock")
		case "port":
			want = filepath.Join(preview, "port")
		case "profile":
			want = filepath.Join(preview, "browser-profile")
		case "history", "drafts":
			want = filepath.Join(preview, name)
		}
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	legacyProfile := filepath.Join(home, ".typecraft", "browser-profile")
	if err := os.MkdirAll(legacyProfile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".typecraft", "recents.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	stable := filepath.Join(home, ".rigo")
	if err := os.MkdirAll(stable, 0700); err != nil {
		t.Fatal(err)
	}
	stableLock := filepath.Join(stable, "instance.lock")
	if err := os.WriteFile(stableLock, []byte("invalid stable lock"), 0600); err != nil {
		t.Fatal(err)
	}
	migrateLegacyConfig()
	if forwardToPrimary(nil) {
		t.Fatal("preview forwarded to stable instance")
	}
	for _, path := range []string{legacyProfile, filepath.Join(home, ".typecraft", "recents.json"), stableLock} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("state changed at %s: %v", path, err)
		}
	}
	if _, err := os.Stat(preview); !os.IsNotExist(err) {
		t.Fatalf("unexpected preview migration: %v", err)
	}
}
