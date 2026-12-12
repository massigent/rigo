package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDesktopBrowserArgsKeepTheAppProfileSeparate(t *testing.T) {
	const url = "http://127.0.0.1:7134"
	profile := filepath.Join(t.TempDir(), "Rigo User Data", "browser-profile")
	for _, tt := range []struct {
		os, browser string
		brave       bool
	}{
		{"linux", "brave-browser", true},
		{"linux", "chromium", false},
		{"darwin", "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser", true},
		{"darwin", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", false},
		{"windows", "brave.exe", true},
		{"windows", "msedge.exe", false},
	} {
		t.Run(tt.os+"/"+filepath.Base(tt.browser), func(t *testing.T) {
			args := desktopBrowserArgs(tt.os, tt.browser, profile, url)
			for _, arg := range []string{"--user-data-dir=" + profile, "--app=" + url, "--no-first-run", "--no-default-browser-check", "--disable-background-mode", "--disable-sync"} {
				if !slices.Contains(args, arg) {
					t.Errorf("missing %q: %q", arg, args)
				}
			}
			for _, arg := range args {
				if strings.Contains(arg, "token=") {
					t.Errorf("browser arguments must not carry a UI token: %q", args)
				}
			}
			if slices.Contains(args, "--disable-features=BraveSync") != tt.brave {
				t.Errorf("incorrect browser-specific sync flags: %q", args)
			}
			if slices.Contains(args, "--class=Rigo") != (tt.os == "linux") || slices.Contains(args, "--name=Rigo") != (tt.os == "linux") {
				t.Errorf("incorrect desktop integration flags: %q", args)
			}
		})
	}
}
