package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// --------------------------------------------------------------- helpers

func histTestSetup(t *testing.T) (string, http.Handler, *time.Time) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	base := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	cur := base
	oldNow := historyNowFunc
	historyNowFunc = func() time.Time { return cur }
	t.Cleanup(func() { historyNowFunc = oldNow })
	appToken = "test-history-token"
	return home, setupMux(), &cur
}

func histDo(t *testing.T, h http.Handler, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rd = bytes.NewReader(data)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("X-Rigo-Token", "test-history-token")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func histSave(t *testing.T, h http.Handler, path, content string, expectedRev string, checkpoint bool) {
	t.Helper()
	rec := histDo(t, h, "POST", "/api/save", map[string]interface{}{
		"path":              path,
		"content":           content,
		"expected_revision": expectedRev,
		"checkpoint":        checkpoint,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("save %s -> %q: got %d: %s", content, path, rec.Code, rec.Body.String())
	}
}

type histVersionList struct {
	Path     string `json:"path"`
	Versions []struct {
		ID       string `json:"id"`
		Time     int64  `json:"time"`
		Size     int64  `json:"size"`
		Revision string `json:"revision"`
	} `json:"versions"`
}

func histList(t *testing.T, h http.Handler, path string) histVersionList {
	t.Helper()
	rec := histDo(t, h, "GET", "/api/history?path="+url.QueryEscape(path), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("history list %s: got %d: %s", path, rec.Code, rec.Body.String())
	}
	var out histVersionList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("history list decode: %v (%s)", err, rec.Body.String())
	}
	return out
}

func histContents(t *testing.T, h http.Handler, path string) []string {
	t.Helper()
	list := histList(t, h, path)
	out := []string{}
	for _, v := range list.Versions {
		rec := histDo(t, h, "GET", "/api/history/version?path="+url.QueryEscape(path)+"&id="+url.QueryEscape(v.ID), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("history version %s: got %d: %s", v.ID, rec.Code, rec.Body.String())
		}
		var body struct {
			ID       string `json:"id"`
			Revision string `json:"revision"`
			Content  string `json:"content"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("version decode: %v", err)
		}
		if body.Revision != contentRevision([]byte(body.Content)) {
			t.Fatalf("version %s revision %s does not match its content", v.ID, body.Revision)
		}
		out = append(out, body.Content)
	}
	return out
}

func histWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// --------------------------------------------------------------- pruning

func TestHistoryPruneBuckets(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) int64 { return now.Add(-d).UnixNano() }
	hour := time.Hour
	// newest first
	entries := []struct {
		nano int64
		keep bool
		name string
	}{
		{at(1 * hour), true, "within 24h #1"},
		{at(2 * hour), true, "within 24h #2"},
		{at(25*time.Hour + 30*time.Minute), true, "1-7d most recent of its hour"},
		{at(25*time.Hour + 55*time.Minute), false, "1-7d same hour, older"},
		{at(27 * hour), true, "1-7d another hour"},
		{at(3*24*hour + 90*time.Minute), true, "3d most recent of hour (13:30 Jan12? same hour as next)"},
		{at(3*24*hour + 105*time.Minute), false, "3d same hour, older - wait order check below"},
	}
	// The two 3d entries above are intentionally ordered by construction:
	// 13:30 is later than 13:15 at now-3d-90m vs now-3d-105m, so the first is
	// the hour's most recent. Good.
	entries = append(entries,
		struct {
			nano int64
			keep bool
			name string
		}{at(8*24*hour + 3*hour), true, "7-30d most recent of its day (09:00)"},
		struct {
			nano int64
			keep bool
			name string
		}{at(8*24*hour + 9*hour), false, "7-30d same day but earlier that day (03:00)"},
		struct {
			nano int64
			keep bool
			name string
		}{at(9 * 24 * hour), true, "7-30d another day"},
		struct {
			nano int64
			keep bool
			name string
		}{at(31 * 24 * hour), false, "over 30d"},
		struct {
			nano int64
			keep bool
			name string
		}{at(90 * 24 * hour), false, "far over 30d"},
	)
	nanos := make([]int64, len(entries))
	for i, e := range entries {
		nanos[i] = e.nano
	}
	keep := selectHistoryKeep(nanos, now)
	for i, e := range entries {
		if keep[i] != e.keep {
			t.Errorf("%s: keep=%v want %v (nano %d, age %s)", e.name, keep[i], e.keep, e.nano, now.Sub(time.Unix(0, e.nano)))
		}
	}
}

func TestHistoryPruneMax300(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	nanos := make([]int64, 400)
	for i := range nanos {
		nanos[i] = now.Add(-time.Duration(i) * time.Second).UnixNano()
	}
	keep := selectHistoryKeep(nanos, now)
	count := 0
	for i, k := range keep {
		if k {
			count++
		}
		if i < 300 && !k {
			t.Fatalf("entry %d (among 300 most recent) dropped", i)
		}
		if i >= 300 && k {
			t.Fatalf("entry %d beyond the 300 cap kept", i)
		}
	}
	if count != 300 {
		t.Fatalf("kept %d, want 300", count)
	}
}

func TestHistoryPruneOnDisk(t *testing.T) {
	_, _, _ = histTestSetup(t)
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	realPath := "/somewhere/doc.md"
	old := now.Add(-31 * 24 * time.Hour)
	if _, _, err := writeHistorySnapshot(realPath, []byte("ancient"), contentRevision([]byte("ancient")), old); err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeHistorySnapshot(realPath, []byte("fresh"), contentRevision([]byte("fresh")), now); err != nil {
		t.Fatal(err)
	}
	if err := pruneHistoryDir(historyDirFor(realPath), now); err != nil {
		t.Fatal(err)
	}
	entries, err := listHistoryEntries(historyDirFor(realPath))
	if err != nil || len(entries) != 1 {
		t.Fatalf("after prune: entries=%v err=%v, want exactly the fresh one", entries, err)
	}
	if entries[0].Prefix != revisionPrefix12(contentRevision([]byte("fresh"))) {
		t.Fatalf("wrong survivor: %s", entries[0].ID)
	}
}

// --------------------------------------------------------------- snapshots on save

func TestHistorySnapshotOnSaveFlow(t *testing.T) {
	home, h, cur := histTestSetup(t)
	_ = home
	doc := filepath.Join(t.TempDir(), "doc.md")
	histWriteFile(t, doc, "initial")
	rev := func(s string) string { return contentRevision([]byte(s)) }
	realPath := historyRealPath(doc)

	expect := func(step string, want ...string) {
		t.Helper()
		got := histContents(t, h, doc)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s: versions=%q, want %q", step, got, want)
		}
	}

	// Save 1 (autosave): captures the initial on-disk state; the new content
	// is throttled (the last snapshot was just taken).
	histSave(t, h, doc, "second", rev("initial"), false)
	expect("save1", "initial")

	// Save 2, autosave within the throttle: the disk holds what Rigo itself
	// wrote ("second"), which is not an external change: no snapshot at all.
	*cur = cur.Add(1 * time.Minute)
	histSave(t, h, doc, "third", rev("second"), false)
	expect("save2 throttled", "initial")

	// Save 3, past the throttle: the new content is snapshotted; the
	// throttled "third" (Rigo's own write) is not captured as a pre-state.
	*cur = cur.Add(5 * time.Minute)
	histSave(t, h, doc, "fourth", rev("third"), false)
	expect("save3 past throttle", "fourth", "initial")

	// Save 4, manual checkpoint within the throttle: always snapshotted.
	histSave(t, h, doc, "fifth", rev("fourth"), true)
	expect("checkpoint", "fifth", "fourth", "initial")

	// Save 5: same content + checkpoint = dedup, no new snapshot.
	histSave(t, h, doc, "fifth", rev("fifth"), true)
	expect("dedup", "fifth", "fourth", "initial")

	// An external program changes the file: the next save captures it.
	*cur = cur.Add(1 * time.Minute)
	histWriteFile(t, doc, "external")
	histSave(t, h, doc, "sixth", rev("external"), false)
	expect("external change", "external", "fifth", "fourth", "initial")

	// After a restart (per-process memory gone) the last throttled autosave
	// of the previous session ("sixth") is captured by the first save.
	historyLastWrittenMu.Lock()
	historyLastWritten = map[string]string{}
	historyLastWrittenMu.Unlock()
	*cur = cur.Add(1 * time.Minute)
	histSave(t, h, doc, "seventh", rev("sixth"), false)
	expect("after restart", "sixth", "external", "fifth", "fourth", "initial")

	// meta.json names the real path; permissions are private.
	dir := historyDirFor(realPath)
	metaData, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta historyMeta
	if err := json.Unmarshal(metaData, &meta); err != nil || meta.Path != realPath {
		t.Fatalf("meta=%+v err=%v, want path=%s", meta, err, realPath)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("history dir perm=%v err=%v, want 0700", fi.Mode().Perm(), err)
		}
		entries, _ := listHistoryEntries(dir)
		if len(entries) == 0 {
			t.Fatal("no entries for perm check")
		}
		if fi, err := os.Stat(filepath.Join(dir, entries[0].ID+".md")); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("snapshot perm=%v err=%v, want 0600", fi.Mode().Perm(), err)
		}
		if fi, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("meta perm=%v err=%v, want 0600", fi.Mode().Perm(), err)
		}
	}
}

func TestHistoryKeyUsesSymlinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	_, h, _ := histTestSetup(t)
	dir := t.TempDir()
	real := filepath.Join(dir, "real.md")
	link := filepath.Join(dir, "link.md")
	histWriteFile(t, real, "real1")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	histSave(t, h, link, "real2", contentRevision([]byte("real1")), true)
	// The save wrote the target, not the link entry.
	if data, _ := os.ReadFile(real); string(data) != "real2" {
		t.Fatalf("target content=%q, want real2", data)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link itself was replaced: mode=%v err=%v", fi.Mode(), err)
	}
	viaLink := histContents(t, h, link)
	viaReal := histContents(t, h, real)
	if len(viaLink) != 2 || fmt.Sprint(viaLink) != fmt.Sprint(viaReal) {
		t.Fatalf("link history=%q real history=%q, want the same 2 snapshots under the target key", viaLink, viaReal)
	}
}

func TestHistoryRenameMovesAndCopyDoesNot(t *testing.T) {
	_, h, _ := histTestSetup(t)
	dir := t.TempDir()
	doc := filepath.Join(dir, "doc.md")
	histWriteFile(t, doc, "one")
	rev := func(s string) string { return contentRevision([]byte(s)) }
	histSave(t, h, doc, "two", rev("one"), true)
	if got := histContents(t, h, doc); len(got) != 2 {
		t.Fatalf("pre-rename versions=%q, want 2", got)
	}

	moved := filepath.Join(dir, "moved.md")
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": doc, "new_path": moved, "content": "two", "expected_revision": rev("two"),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: got %d: %s", rec.Code, rec.Body.String())
	}
	if got := histContents(t, h, doc); len(got) != 0 {
		t.Fatalf("old path still has history: %q", got)
	}
	if got := histContents(t, h, moved); len(got) != 2 || got[0] != "two" || got[1] != "one" {
		t.Fatalf("moved history=%q, want [two one]", got)
	}

	// A copy (Save As) must not move the source history.
	copyDest := filepath.Join(dir, "copy.md")
	rec = histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": "", "new_path": copyDest, "content": "two", "source_path": moved,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("copy: got %d: %s", rec.Code, rec.Body.String())
	}
	if got := histContents(t, h, moved); len(got) != 2 {
		t.Fatalf("copy moved the source history away: %q", got)
	}
	if got := histContents(t, h, copyDest); len(got) != 0 {
		t.Fatalf("copy inherited history: %q", got)
	}
}

// --------------------------------------------------------------- endpoint validation

func TestHistoryEndpointValidation(t *testing.T) {
	_, h, _ := histTestSetup(t)
	dir := t.TempDir()
	doc := filepath.Join(dir, "doc.md")
	histWriteFile(t, doc, "v1")
	histSave(t, h, doc, "v2", contentRevision([]byte("v1")), true)
	list := histList(t, h, doc)
	if len(list.Versions) == 0 {
		t.Fatal("expected at least one version")
	}
	validID := list.Versions[0].ID

	cases := []struct {
		name string
		path string
		code int
	}{
		{"non-markdown path", "/api/history?path=" + url.QueryEscape("/tmp/x.png"), 400},
		{"traversal to non-markdown", "/api/history?path=" + url.QueryEscape("../../etc/passwd"), 400},
		{"missing path", "/api/history", 400},
		{"id with traversal", "/api/history/version?path=" + url.QueryEscape(doc) + "&id=" + url.QueryEscape("../../etc/passwd"), 400},
		{"id with slash", "/api/history/version?path=" + url.QueryEscape(doc) + "&id=" + url.QueryEscape("123/abcdef012345"), 400},
		{"id with dotdot prefix", "/api/history/version?path=" + url.QueryEscape(doc) + "&id=" + url.QueryEscape("../123-abcdef012345"), 400},
		{"id short hex", "/api/history/version?path=" + url.QueryEscape(doc) + "&id=123-abcdef", 400},
		{"id uppercase hex", "/api/history/version?path=" + url.QueryEscape(doc) + "&id=123-ABCDEF012345", 400},
		{"id missing version", "/api/history/version?path=" + url.QueryEscape(doc) + "&id=1234567890-abcdef012345", 404},
		{"version non-markdown path", "/api/history/version?path=" + url.QueryEscape("/tmp/x.exe") + "&id=" + url.QueryEscape(validID), 400},
	}
	for _, c := range cases {
		rec := histDo(t, h, "GET", c.path, nil)
		if rec.Code != c.code {
			t.Errorf("%s: got %d want %d (%s)", c.name, rec.Code, c.code, rec.Body.String())
		}
	}
	// No token, no access.
	req := httptest.NewRequest("GET", "/api/history?path="+url.QueryEscape(doc), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated history: got %d, want 401", rec.Code)
	}
	// A valid id still works after all the rejections.
	rec = histDo(t, h, "GET", "/api/history/version?path="+url.QueryEscape(doc)+"&id="+url.QueryEscape(validID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid version: got %d: %s", rec.Code, rec.Body.String())
	}
}

// --------------------------------------------------------------- drafts

func TestDraftCRUDAndValidation(t *testing.T) {
	_, h, cur := histTestSetup(t)
	docPath := filepath.Join(t.TempDir(), "note.md")

	// Invalid ids are refused.
	for _, bad := range []string{"", "short", "../evil-path", "UPPERCASE1", "has/slash-123", "has.dot-12345", "sp ace-12345"} {
		rec := histDo(t, h, "PUT", "/api/draft", map[string]interface{}{
			"id": bad, "title": "x", "path": "", "content": "c",
		})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("draft id %q: got %d, want 400", bad, rec.Code)
		}
	}
	// A non-markdown draft path is refused.
	rec := histDo(t, h, "PUT", "/api/draft", map[string]interface{}{
		"id": "draft-path-123", "title": "x", "path": "/tmp/x.png", "content": "c",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-markdown draft path: got %d, want 400", rec.Code)
	}

	const id = "draft-test-1234"
	rec = histDo(t, h, "PUT", "/api/draft", map[string]interface{}{
		"id": id, "title": "Note", "path": docPath, "content": "hello draft",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("put draft: got %d: %s", rec.Code, rec.Body.String())
	}
	// Permissions: dir 0700, file 0600.
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(draftsRootDir()); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("drafts dir perm=%v err=%v, want 0700", fi.Mode().Perm(), err)
		}
		if fi, err := os.Stat(draftFilePath(id)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("draft file perm=%v err=%v, want 0600", fi.Mode().Perm(), err)
		}
	}
	// Server-stamped `updated`.
	stored, err := readDraftRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Updated != cur.UnixMilli() || stored.Content != "hello draft" || stored.Path != docPath {
		t.Fatalf("stored draft=%+v, want updated=%d content=hello draft path=%s", stored, cur.UnixMilli(), docPath)
	}

	// POST updates the same draft.
	rec = histDo(t, h, "POST", "/api/draft", map[string]interface{}{
		"id": id, "title": "Note", "path": docPath, "content": "edited",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("post draft: got %d: %s", rec.Code, rec.Body.String())
	}

	// The list carries no content and is newest first.
	rec = histDo(t, h, "PUT", "/api/draft", map[string]interface{}{
		"id": "draft-newer-999", "title": "Newer", "path": "", "content": "n",
		"updated": cur.Add(time.Hour).UnixMilli(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("put newer draft: %d %s", rec.Code, rec.Body.String())
	}
	raw := histDo(t, h, "GET", "/api/drafts", nil)
	if raw.Code != http.StatusOK {
		t.Fatalf("list drafts: %d %s", raw.Code, raw.Body.String())
	}
	var listed struct {
		Drafts []map[string]interface{} `json:"drafts"`
	}
	if err := json.Unmarshal(raw.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Drafts) != 2 || listed.Drafts[0]["id"] != "draft-newer-999" {
		t.Fatalf("drafts=%v, want newer first", listed.Drafts)
	}
	for _, d := range listed.Drafts {
		if _, leaked := d["content"]; leaked {
			t.Fatalf("draft list leaked content: %v", d)
		}
	}

	// A draft older than 30 days is deleted during listing.
	oldID := "draft-old-12345"
	rec = histDo(t, h, "PUT", "/api/draft", map[string]interface{}{
		"id": oldID, "title": "Old", "path": "", "content": "ancient",
		"updated": cur.Add(-31 * 24 * time.Hour).UnixMilli(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("put old draft: %d %s", rec.Code, rec.Body.String())
	}
	raw = histDo(t, h, "GET", "/api/drafts", nil)
	if bytes.Contains(raw.Body.Bytes(), []byte(oldID)) {
		t.Fatalf("stale draft still listed: %s", raw.Body.String())
	}
	if _, err := os.Stat(draftFilePath(oldID)); !os.IsNotExist(err) {
		t.Fatalf("stale draft file still exists (err=%v)", err)
	}

	// Single fetch returns the content (used by recovery).
	rec = histDo(t, h, "GET", "/api/draft?id="+id, nil)
	var single draftRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &single); err != nil || single.Content != "edited" {
		t.Fatalf("single draft=%+v err=%v code=%d", single, err, rec.Code)
	}
	rec = histDo(t, h, "GET", "/api/draft?id=../evil", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("single draft bad id: got %d, want 400", rec.Code)
	}

	// Delete (idempotent) and invalid-id rejection.
	rec = histDo(t, h, "DELETE", "/api/draft?id="+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete draft: %d %s", rec.Code, rec.Body.String())
	}
	rec = histDo(t, h, "GET", "/api/draft?id="+id, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("deleted draft still readable: %d", rec.Code)
	}
	rec = histDo(t, h, "DELETE", "/api/draft?id="+id, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second delete (idempotent): %d %s", rec.Code, rec.Body.String())
	}
	rec = histDo(t, h, "DELETE", "/api/draft?id=bad/../id", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete bad id: got %d, want 400", rec.Code)
	}
}

// Frequent autosaves must not each become a snapshot (the throttle applies
// to Rigo's own writes; regression: every autosave used to be captured as
// the "pre-state" of the next one).
func TestHistoryAutosaveBurstIsThrottled(t *testing.T) {
	_, h, cur := histTestSetup(t)
	doc := filepath.Join(t.TempDir(), "burst.md")
	histWriteFile(t, doc, "v0")
	prev := "v0"
	for i := 1; i <= 30; i++ {
		*cur = cur.Add(10 * time.Second) // 5 minutes in total
		next := fmt.Sprintf("v%d", i)
		histSave(t, h, doc, next, contentRevision([]byte(prev)), false)
		prev = next
	}
	if got := histContents(t, h, doc); len(got) != 1 || got[0] != "v0" {
		t.Fatalf("30 autosaves within 5 minutes produced %d snapshots (%q), want just the initial state", len(got), got)
	}
	*cur = cur.Add(time.Minute)
	histSave(t, h, doc, "final", contentRevision([]byte(prev)), false)
	if got := histContents(t, h, doc); len(got) != 2 || got[0] != "final" {
		t.Fatalf("save past the throttle: %q, want [final v0]", got)
	}
}

// Over the cap, the recent tier is thinned and older days survive.
func TestHistoryCapKeepsOlderTiers(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	var nanos []int64
	for i := 0; i < 400; i++ { // a very busy last hour
		nanos = append(nanos, now.Add(-time.Duration(i)*time.Second).UnixNano())
	}
	for d := 8; d < 28; d++ { // 20 daily-tier snapshots
		nanos = append(nanos, now.Add(-time.Duration(d)*24*time.Hour).UnixNano())
	}
	keep := selectHistoryKeep(nanos, now)
	kept := 0
	for i, k := range keep {
		if k {
			kept++
		}
		if i >= 400 && !k {
			t.Fatalf("daily-tier entry %d dropped by the cap", i)
		}
		if i < 280 && !k {
			t.Fatalf("recent entry %d (among the newest) dropped", i)
		}
	}
	if kept != historyMaxPerFile {
		t.Fatalf("kept %d, want %d", kept, historyMaxPerFile)
	}
}

func TestDraftRequestsOutOfOrder(t *testing.T) {
	_, h, _ := histTestSetup(t)
	const id = "d-outoforder-0001"
	put := func(content string, seq int) {
		rec := histDo(t, h, "PUT", "/api/draft", map[string]interface{}{"id": id, "content": content, "seq": seq})
		if rec.Code != http.StatusOK {
			t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
		}
	}
	del := func(seq int) {
		rec := histDo(t, h, "DELETE", fmt.Sprintf("/api/draft?id=%s&seq=%d", id, seq), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
		}
	}

	put("newer", 20)
	put("older", 10)
	if got, err := readDraftRecord(id); err != nil || got.Content != "newer" {
		t.Fatalf("late PUT replaced a newer draft: %q %v", got.Content, err)
	}
	del(15)
	if _, err := readDraftRecord(id); err != nil {
		t.Fatalf("late DELETE removed a newer draft: %v", err)
	}
	del(30)
	put("late", 25)
	if _, err := readDraftRecord(id); !os.IsNotExist(err) {
		t.Fatalf("late PUT brought back a deleted draft: %v", err)
	}
}

func TestHistorySweepExpiresIdleFilesKeepingTheNewest(t *testing.T) {
	_, _, now := histTestSetup(t)
	doc := filepath.Join(t.TempDir(), "idle.md")
	for i, content := range []string{"first", "second", "third"} {
		at := now.Add(time.Duration(i) * time.Hour)
		if _, _, err := writeHistorySnapshot(doc, []byte(content), contentRevision([]byte(content)), at); err != nil {
			t.Fatal(err)
		}
	}
	sweepHistory(now.Add(40 * 24 * time.Hour))
	entries, err := listHistoryEntries(historyDirFor(doc))
	if err != nil || len(entries) != 1 || entries[0].Prefix != revisionPrefix12(contentRevision([]byte("third"))) {
		t.Fatalf("entries after sweep=%+v err=%v, want only the newest", entries, err)
	}
}

func TestHistoryRenameOfSymlinkKeepsTargetHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	_, h, _ := histTestSetup(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "target.md")
	link := filepath.Join(dir, "link.md")
	moved := filepath.Join(dir, "moved.md")
	histWriteFile(t, target, "one")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	histSave(t, h, link, "two", contentRevision([]byte("one")), true)
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": link, "new_path": moved, "content": "two", "expected_revision": contentRevision([]byte("two")),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename: got %d: %s", rec.Code, rec.Body.String())
	}
	if got := histContents(t, h, target); len(got) != 2 {
		t.Fatalf("target lost its history: %q", got)
	}
	if got := histContents(t, h, moved); len(got) != 2 {
		t.Fatalf("renamed document has history %q, want 2 snapshots", got)
	}
}
