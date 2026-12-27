package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDraftConditionalDeletePreservesChangedOriginal(t *testing.T) {
	_, h, _ := histTestSetup(t)
	id := "conditional-draft-1"
	histDo(t, h, "PUT", "/api/draft", map[string]interface{}{"id": id, "title": "a", "content": "old", "updated": 42, "seq": 1})
	rec := histDo(t, h, "GET", "/api/draft?id="+id, nil)
	var offered struct {
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &offered); err != nil || !validDiskRevision(offered.Revision) {
		t.Fatalf("invalid revision: %s %v", rec.Body.String(), err)
	}
	histDo(t, h, "PUT", "/api/draft", map[string]interface{}{"id": id, "title": "a", "content": "new", "updated": 42, "seq": 2})
	rec = histDo(t, h, "DELETE", "/api/draft?id="+id+"&seq=3&if_revision="+url.QueryEscape(offered.Revision), nil)
	var out map[string]interface{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out["superseded"] != true {
		t.Fatalf("conditional delete: %d %s", rec.Code, rec.Body.String())
	}
	rec = histDo(t, h, "GET", "/api/draft?id="+id, nil)
	var got draftRecord
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got.Content != "new" {
		t.Fatalf("original lost: %d %s", rec.Code, rec.Body.String())
	}
	// The failed conditional delete did not advance the sequence watermark.
	histDo(t, h, "PUT", "/api/draft", map[string]interface{}{"id": id, "content": "later", "seq": 2})
	rec = histDo(t, h, "GET", "/api/draft?id="+id, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Content != "later" {
		t.Fatalf("mismatch advanced seq: %s", rec.Body.String())
	}
}

func TestDraftConditionalDeleteAndExpiryWithoutLeases(t *testing.T) {
	home, h, now := histTestSetup(t)
	id := "offered-draft-1"
	histDo(t, h, "PUT", "/api/draft", map[string]interface{}{"id": id, "content": "old", "seq": 1})
	for i := 0; i < 2; i++ {
		rec := histDo(t, h, "GET", "/api/drafts", nil)
		if rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
	}
	if entries, err := os.ReadDir(filepath.Join(home, ".rigo", "drafts")); err != nil || len(entries) != 1 {
		t.Fatalf("offer created extra files: %v %v", entries, err)
	}
	rec := histDo(t, h, "GET", "/api/draft?id="+id, nil)
	var data struct {
		Revision string `json:"revision"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &data)
	rec = histDo(t, h, "DELETE", "/api/draft?id="+id+"&seq=2&if_revision="+url.QueryEscape(data.Revision), nil)
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	if got := histDo(t, h, "GET", "/api/draft?id="+id, nil); got.Code != 404 {
		t.Fatalf("draft remains: %d", got.Code)
	}
	histDo(t, h, "PUT", "/api/draft", map[string]interface{}{"id": "expired-draft-1", "content": "old", "updated": now.Add(-31 * 24 * time.Hour).UnixMilli()})
	histDo(t, h, "GET", "/api/drafts", nil)
	if got := histDo(t, h, "GET", "/api/draft?id=expired-draft-1", nil); got.Code != 404 {
		t.Fatalf("expired draft remains: %d", got.Code)
	}
}
