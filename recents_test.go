package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestAddRecentSkipsUnchangedDurableListAndRetriesFailedWrite(t *testing.T) {
	tmp := t.TempDir()
	oldPath, oldList, oldPersisted := recentsPath, recentsList, recentsPersisted
	t.Cleanup(func() {
		recentsPath, recentsList, recentsPersisted = oldPath, oldList, oldPersisted
	})
	dir := filepath.Join(tmp, "config")
	recentsPath, recentsList, recentsPersisted = filepath.Join(dir, "recents.json"), nil, false
	a, b := filepath.Join(tmp, "a.md"), filepath.Join(tmp, "b.md")
	if err := os.WriteFile(a, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	addRecent(a) // No config dir yet; the persistence failure must be retryable.
	if recentsPersisted {
		t.Fatal("unexpected successful persistence without a config directory")
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	addRecent(a)
	if !recentsPersisted {
		t.Fatal("same path must be retried if the previous write failed")
	}

	sentinel := time.Unix(1000000000, 0)
	if err := os.Chtimes(recentsPath, sentinel, sentinel); err != nil {
		t.Fatal(err)
	}
	addRecent(a)
	info, err := os.Stat(recentsPath)
	if err != nil || !info.ModTime().Equal(sentinel) {
		t.Fatalf("an unchanged durable list was rewritten: %v, %v", info, err)
	}
	addRecent(b)
	if !recentsPersisted || !slices.Equal(recentsList, []string{b, a}) {
		t.Fatalf("opening another file must still reorder and persist the list: %v", recentsList)
	}
}
