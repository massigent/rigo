package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Saving through a symlink must write the real target (snapshot, revision
// check and write policy on the real file) and leave the link intact; the
// response still reports the path the user asked for (the link).
func TestSaveThroughSymlinkWritesTargetAndKeepsLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation may require privileges on Windows")
	}
	env := newBoundaryTestEnv(t)
	dir := t.TempDir()
	real := filepath.Join(dir, "real.md")
	link := filepath.Join(dir, "link.md")
	const before = "old content\n"
	rev := writeDoc(t, real, before)
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	status, resp := env.save(t, map[string]interface{}{
		"path":              link,
		"content":           "new via link\n",
		"expected_revision": rev,
	})
	if status != http.StatusOK {
		t.Fatalf("save via symlink: status=%d body=%v", status, resp)
	}
	if resp["path"] != link {
		t.Fatalf("response path = %v, want the requested link path %q", resp["path"], link)
	}
	if resp["revision"] != contentRevision([]byte("new via link\n")) {
		t.Fatalf("response revision = %v", resp["revision"])
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a regular file")
	}
	if got := readDoc(t, real); got != "new via link\n" {
		t.Fatalf("real target content = %q, want the saved text", got)
	}

	// The revision precondition applies to the real file: the stale
	// baseline (the pre-save revision) must now conflict.
	status, resp = env.save(t, map[string]interface{}{
		"path":              link,
		"content":           "stale overwrite\n",
		"expected_revision": rev,
	})
	if status != http.StatusConflict || errorCode(resp) != "conflict" {
		t.Fatalf("stale save via symlink: status=%d body=%v", status, resp)
	}
	if got := readDoc(t, real); got != "new via link\n" {
		t.Fatalf("conflicting save changed the target: %q", got)
	}
}

// Files above maxBodyBytes are refused with 413 file_too_large by /api/file
// and /api/init, from the size alone (the sparse fixture is never read).
func TestTooLargeFileRefusedByFileAndInit(t *testing.T) {
	env := newBoundaryTestEnv(t)
	dir := t.TempDir()
	doc := filepath.Join(dir, "huge.md")
	f, err := os.Create(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxBodyBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	status, body := env.file(t, doc)
	if status != http.StatusRequestEntityTooLarge || errorCode(body) != "file_too_large" {
		t.Fatalf("/api/file huge: status=%d body=%v", status, body)
	}

	setActive(t, doc)
	status, body = env.init(t)
	if status != http.StatusRequestEntityTooLarge || errorCode(body) != "file_too_large" {
		t.Fatalf("/api/init huge: status=%d body=%v", status, body)
	}
	if body["token"] == nil || body["token"] == "" {
		t.Fatalf("/api/init 413 must still deliver the session token: %v", body)
	}
}

// The PDF export counters: runes without a WinAnsi byte are dropped and
// images become placeholders; the endpoint surfaces both as headers.
func TestMarkdownToPDFStatsCountsDroppedCharsAndImages(t *testing.T) {
	src := "ciao 🎉🎉 mondo 你好 però ![foto](img.png) e ![alt](x.png)\n"
	_, stats, err := markdownToPDFWithStats(src, "titolo")
	if err != nil {
		t.Fatalf("markdownToPDFWithStats: %v", err)
	}
	// 2 emoji (astral) + 2 CJK runes have no WinAnsi byte; ò does.
	if stats.DroppedChars != 4 {
		t.Fatalf("DroppedChars = %d, want 4", stats.DroppedChars)
	}
	if stats.ReplacedImages != 2 {
		t.Fatalf("ReplacedImages = %d, want 2", stats.ReplacedImages)
	}

	// Clean text: nothing dropped, nothing replaced. Code fences count too.
	_, stats, err = markdownToPDFWithStats("# Titolo\n\nperò àccenti\n\n```\ncodice 🎉\n```\n", "titolo")
	if err != nil {
		t.Fatalf("markdownToPDFWithStats: %v", err)
	}
	if stats.DroppedChars != 1 || stats.ReplacedImages != 0 {
		t.Fatalf("stats = %+v, want 1 dropped char (fence) and 0 images", stats)
	}
}

func TestExportPdfEndpointLossHeaders(t *testing.T) {
	appToken = "test-token-pdf-stats"
	handler := newHTTPHandler(setupMux(), newLoopbackBoundary(8080))

	body, _ := json.Marshal(map[string]string{
		"content":  "ciao 🎉 ![foto](img.png)\n",
		"filename": "Documento.md",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/export/pdf", bytes.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	req.Header.Set("X-Rigo-Token", appToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Rigo-Pdf-Dropped-Chars"); got != "1" {
		t.Fatalf("X-Rigo-Pdf-Dropped-Chars = %q, want 1", got)
	}
	if got := rec.Header().Get("X-Rigo-Pdf-Images"); got != "1" {
		t.Fatalf("X-Rigo-Pdf-Images = %q, want 1", got)
	}
}
