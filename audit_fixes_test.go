package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRenameOverwritePreservesDestinationAndSourceHistory(t *testing.T) {
	for _, flow := range []string{"copy", "rename"} {
		t.Run(flow, func(t *testing.T) {
			_, h, _ := histTestSetup(t)
			root := t.TempDir()
			source, dest := filepath.Join(root, "source.md"), filepath.Join(root, "dest.md")
			histWriteFile(t, source, "source-old")
			histWriteFile(t, dest, "overwritten")
			if flow == "rename" {
				histSave(t, h, source, "source-current", contentRevision([]byte("source-old")), true)
				rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
					"old_path": source, "new_path": dest, "content": "source-current",
					"expected_revision": contentRevision([]byte("source-current")), "overwrite": true,
				})
				if rec.Code != 200 {
					t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
				}
			} else {
				rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
					"old_path": "", "new_path": dest, "content": "copied", "source_path": source, "overwrite": true,
				})
				if rec.Code != 200 {
					t.Fatalf("copy: %d %s", rec.Code, rec.Body.String())
				}
			}
			got := histContents(t, h, dest)
			contains := func(want string) bool {
				for _, item := range got {
					if item == want {
						return true
					}
				}
				return false
			}
			if !contains("overwritten") {
				t.Fatalf("destination history=%q; overwritten content missing", got)
			}
			if flow == "rename" && (!contains("source-old") || !contains("source-current")) {
				t.Fatalf("renamed history=%q; source history was not merged", got)
			}
		})
	}
}

func TestCopyOverwriteSymlinkDestinationUsesPostReplacementHistoryKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	_, h, _ := histTestSetup(t)
	root := t.TempDir()
	source := filepath.Join(root, "source.md")
	target := filepath.Join(root, "target.md")
	dest := filepath.Join(root, "dest.md")
	histWriteFile(t, source, "source")
	histWriteFile(t, target, "referent")
	if err := os.Symlink(target, dest); err != nil {
		t.Skipf("symlink: %v", err)
	}
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": "", "new_path": dest, "content": "copied", "source_path": source, "overwrite": true,
	})
	if rec.Code != 200 {
		t.Fatalf("copy: %d %s", rec.Code, rec.Body.String())
	}
	if got := histContents(t, h, dest); len(got) != 1 || got[0] != "referent" {
		t.Fatalf("post-replacement history=%q, want [referent]", got)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "referent" {
		t.Fatalf("symlink referent=%q err=%v", got, err)
	}
}

func TestHistoryThrottledReturnPreservesIntermediateVersion(t *testing.T) {
	_, h, cur := histTestSetup(t)
	doc := filepath.Join(t.TempDir(), "return.md")
	histWriteFile(t, doc, "A")
	histSave(t, h, doc, "B", contentRevision([]byte("A")), false)
	*cur = cur.Add(time.Minute)
	histSave(t, h, doc, "A", contentRevision([]byte("B")), false)
	got := histContents(t, h, doc)
	if len(got) != 2 || got[0] != "B" || got[1] != "A" {
		t.Fatalf("return history=%q, want [B A]", got)
	}
}

func TestRenameSameEntryThroughSymlinkedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	_, h, _ := histTestSetup(t)
	root := t.TempDir()
	dir := filepath.Join(root, "real")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "alias")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Skipf("symlink: %v", err)
	}
	oldPath, newPath := filepath.Join(linkDir, "doc.md"), filepath.Join(dir, "doc.md")
	histWriteFile(t, newPath, "before")
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": oldPath, "new_path": newPath, "content": "after",
		"expected_revision": contentRevision([]byte("before")), "overwrite": true,
	})
	if rec.Code != 200 {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if got, err := os.ReadFile(newPath); err != nil || string(got) != "after" {
		t.Fatalf("destination=%q err=%v", got, err)
	}
}

func TestRenameHardLinksAreDistinctEntries(t *testing.T) {
	_, h, _ := histTestSetup(t)
	root := t.TempDir()
	oldPath, newPath := filepath.Join(root, "old.md"), filepath.Join(root, "new.md")
	histWriteFile(t, oldPath, "before")
	if err := os.Link(oldPath, newPath); err != nil {
		t.Skipf("hard links: %v", err)
	}
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": oldPath, "new_path": newPath, "content": "after",
		"expected_revision": contentRevision([]byte("before")), "overwrite": true,
	})
	if rec.Code != 200 {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Lstat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("old hard link remains: %v", err)
	}
	if got, err := os.ReadFile(newPath); err != nil || string(got) != "after" {
		t.Fatalf("destination=%q err=%v", got, err)
	}
}

func TestMoveHistoryDirMergePartialFailureKeepsOldDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	histTestSetup(t)
	oldReal := filepath.Join(t.TempDir(), "old.md")
	newReal := filepath.Join(t.TempDir(), "new.md")
	oldDir, newDir := historyDirFor(oldReal), historyDirFor(newReal)
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "copy.md"), []byte("copy me"), 0o600); err != nil {
		t.Fatal(err)
	}
	uncopied := filepath.Join(oldDir, "dangling.md")
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing-target"), uncopied); err != nil {
		t.Skipf("symlink: %v", err)
	}

	moveHistoryDir(oldReal, newReal, false)

	if _, err := os.Lstat(oldDir); err != nil {
		t.Fatalf("old history dir was removed after a partial merge: %v", err)
	}
	if _, err := os.Lstat(uncopied); err != nil {
		t.Fatalf("uncopied history entry was removed: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(newDir, "copy.md")); err != nil || string(got) != "copy me" {
		t.Fatalf("copied history entry=%q err=%v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(newDir, "meta.json")); err != nil || !strings.Contains(string(got), newReal) {
		t.Fatalf("updated metadata=%q err=%v", got, err)
	}
}

func TestMoveHistoryDirMergeSuccessRemovesOldDir(t *testing.T) {
	histTestSetup(t)
	oldReal := filepath.Join(t.TempDir(), "old.md")
	newReal := filepath.Join(t.TempDir(), "new.md")
	oldDir, newDir := historyDirFor(oldReal), historyDirFor(newReal)
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "snapshot.md"), []byte("snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}

	moveHistoryDir(oldReal, newReal, false)

	if _, err := os.Lstat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("old history dir remains after successful merge: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(newDir, "snapshot.md")); err != nil || string(got) != "snapshot" {
		t.Fatalf("merged history entry=%q err=%v", got, err)
	}
}

func TestRenameSymlinkSourceRemovesLinkOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on windows")
	}
	_, h, _ := histTestSetup(t)
	root := t.TempDir()
	target, link := filepath.Join(root, "target.md"), filepath.Join(root, "link.md")
	histWriteFile(t, target, "before")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	rec := histDo(t, h, "POST", "/api/rename", map[string]interface{}{
		"old_path": link, "new_path": target, "content": "after",
		"expected_revision": contentRevision([]byte("before")), "overwrite": true,
	})
	if rec.Code != 200 {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("source symlink remains: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "after" {
		t.Fatalf("target=%q err=%v", got, err)
	}
}
