package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ------------------------------------------------------- Version history
//
// Snapshots live under ~/.rigo/history/<first 16 hex of sha256(real path)>/
// with a meta.json {"path": <real path>} and files named
// "<unixnano>-<first 12 hex of the content revision>.md". The real path is
// the symlink-resolved path, coherent with the /api/save symlink policy
// (saving through a link writes the real target). Directories are 0700 and
// snapshot/meta files are 0600. History is best-effort: failures are logged
// and never fail a save (see maybeSnapshotBeforeSave / AfterSave below).

// historyNowFunc is the clock for history/draft timestamps; tests replace it.
var historyNowFunc = time.Now

var historyIDRe = regexp.MustCompile(`^[0-9]{1,19}-[0-9a-f]{12}$`)
var draftIDRe = regexp.MustCompile(`^[a-z0-9-]{8,64}$`)

const (
	historyMaxPerFile = 300
	historyThrottle   = 5 * time.Minute
)

func historyRootDir() string {
	return filepath.Join(getHomeDir(), ".rigo", "history")
}

func draftsRootDir() string {
	return filepath.Join(getHomeDir(), ".rigo", "drafts")
}

// historyRealPath resolves symlinks for the history key. For a missing path
// it resolves the parent directory instead, so a key computed before a file
// exists matches the key computed after it is created.
func historyRealPath(abs string) string {
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return historyPathAfterReplacement(abs)
}

// historyPathAfterReplacement resolves the parent but not the final entry,
// because atomicWrite replaces that entry (including a symlink) with a file.
func historyPathAfterReplacement(abs string) string {
	dir := filepath.Dir(abs)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Join(resolved, filepath.Base(abs))
	}
	return filepath.Clean(abs)
}

func historyKey(realPath string) string {
	sum := sha256.Sum256([]byte(realPath))
	return hex.EncodeToString(sum[:])[:16]
}

func historyDirFor(realPath string) string {
	return filepath.Join(historyRootDir(), historyKey(realPath))
}

// revisionPrefix12 is the first 12 hex chars of a sha256 disk revision.
func revisionPrefix12(revision string) string {
	h := strings.TrimPrefix(revision, diskRevisionPrefix)
	if len(h) > 12 {
		h = h[:12]
	}
	return h
}

// ensureDir0700 creates dir (and parents) with 0700 on the leaf we own and
// enforces 0700 on it when it already exists. Only our own leaf directories
// (.rigo/history, per-file dirs, .rigo/drafts) are passed here.
func ensureDir0700(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		_ = os.Chmod(dir, 0o700)
	}
	return nil
}

// atomicWrite0600 writes data like atomicWrite but the resulting file is
// always 0600 (history snapshots, meta and drafts hold private content).
func atomicWrite0600(filename string, data []byte) error {
	dir := filepath.Dir(filename)
	tmpFile, err := os.CreateTemp(dir, ".rigo_tmp_*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpName)
	}()
	if _, err := tmpFile.Write(data); err != nil {
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		return err
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, filename); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

type historyMeta struct {
	Path string `json:"path"`
}

type historyEntry struct {
	ID     string // "<unixnano>-<12 hex>"
	Nano   int64
	Prefix string // first 12 hex of the revision
	Size   int64
}

// parseHistoryEntry parses a snapshot filename. ok=false for meta.json and
// any other file that is not a snapshot.
func parseHistoryEntry(name string) (historyEntry, bool) {
	if !strings.HasSuffix(name, ".md") {
		return historyEntry{}, false
	}
	id := strings.TrimSuffix(name, ".md")
	dash := strings.IndexByte(id, '-')
	if dash <= 0 {
		return historyEntry{}, false
	}
	nanoStr, prefix := id[:dash], id[dash+1:]
	if len(prefix) != 12 {
		return historyEntry{}, false
	}
	nano, err := strconv.ParseInt(nanoStr, 10, 64)
	if err != nil {
		return historyEntry{}, false
	}
	return historyEntry{ID: id, Nano: nano, Prefix: prefix}, true
}

// listHistoryEntries returns the snapshots of dir, newest first.
func listHistoryEntries(dir string) ([]historyEntry, error) {
	des, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []historyEntry
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		e, ok := parseHistoryEntry(de.Name())
		if !ok {
			continue
		}
		if info, err := de.Info(); err == nil {
			e.Size = info.Size()
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nano > out[j].Nano })
	return out, nil
}

// selectHistoryKeep is the pure retention policy: given snapshot times (as
// unix nanos) and "now", it reports which indices to keep. Entries newer
// than 24h are all kept; between 1 and 7 days the most recent of each hour
// is kept; between 7 and 30 days the most recent of each day; older entries
// are dropped. Above 300 kept entries the last-24h tier is thinned first
// (newest kept), so the hourly and daily tiers survive a busy day. Input must
// be sorted newest first (any order works: buckets keep the maximum).
func selectHistoryKeep(nanos []int64, now time.Time) []bool {
	keep := make([]bool, len(nanos))
	type bucketBest struct {
		idx  int
		nano int64
	}
	hourBest := map[string]bucketBest{}
	dayBest := map[string]bucketBest{}
	var keptIndices []int
	for i, nano := range nanos {
		t := time.Unix(0, nano)
		age := now.Sub(t)
		switch {
		case age < 24*time.Hour:
			keep[i] = true
			keptIndices = append(keptIndices, i)
		case age < 7*24*time.Hour:
			key := t.UTC().Format("2006-01-02T15")
			if cur, ok := hourBest[key]; !ok || nano > cur.nano {
				hourBest[key] = bucketBest{idx: i, nano: nano}
			}
		case age < 30*24*time.Hour:
			key := t.UTC().Format("2006-01-02")
			if cur, ok := dayBest[key]; !ok || nano > cur.nano {
				dayBest[key] = bucketBest{idx: i, nano: nano}
			}
		default:
			// older than 30 days: drop
		}
	}
	for _, b := range hourBest {
		keep[b.idx] = true
		keptIndices = append(keptIndices, b.idx)
	}
	for _, b := range dayBest {
		keep[b.idx] = true
		keptIndices = append(keptIndices, b.idx)
	}
	if len(keptIndices) > historyMaxPerFile {
		// Over the cap, thin the last 24h (keep its newest entries) before
		// touching the hourly/daily tiers: one busy writing session must not
		// erase days of history.
		older := len(hourBest) + len(dayBest)
		var recent []int
		for _, idx := range keptIndices {
			if now.Sub(time.Unix(0, nanos[idx])) < 24*time.Hour {
				recent = append(recent, idx)
			}
		}
		if room := historyMaxPerFile - older; room >= 0 && room < len(recent) {
			sort.Slice(recent, func(i, j int) bool { return nanos[recent[i]] > nanos[recent[j]] })
			for _, idx := range recent[room:] {
				keep[idx] = false
			}
			return keep
		}
		// Keep the 300 most recent among the kept.
		sort.Slice(keptIndices, func(i, j int) bool { return nanos[keptIndices[i]] > nanos[keptIndices[j]] })
		for _, idx := range keptIndices[historyMaxPerFile:] {
			keep[idx] = false
		}
	}
	return keep
}

// pruneHistoryDir deletes snapshots of dir that the retention policy
// drops, always keeping the newest one. It is called after every snapshot write
// for that file and by the start-up sweep.
func pruneHistoryDir(dir string, now time.Time) error {
	entries, err := listHistoryEntries(dir)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	nanos := make([]int64, len(entries))
	for i, e := range entries {
		nanos[i] = e.Nano
	}
	keep := selectHistoryKeep(nanos, now)
	// The newest snapshot is never dropped, however old: for a file that has
	// not been saved in a month it is the only way back.
	keep[0] = true
	for i, e := range entries {
		if keep[i] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.ID+".md")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// sweepHistory applies the retention policy to every file's history, so that
// files that are no longer being saved also lose their expired snapshots.
func sweepHistory(now time.Time) {
	des, err := os.ReadDir(historyRootDir())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("rigo history: sweep: %v", err)
		}
		return
	}
	for _, de := range des {
		if !de.IsDir() {
			continue
		}
		dir := filepath.Join(historyRootDir(), de.Name())
		diskWriteMu.Lock()
		err := pruneHistoryDir(dir, now)
		diskWriteMu.Unlock()
		if err != nil {
			log.Printf("rigo history: prune failed for %s: %v", dir, err)
		}
	}
}

// writeHistorySnapshot stores content as a snapshot of realPath if it is not
// already the newest snapshot (never two consecutive snapshots with the
// same revision). Returns the written entry (the zero value when deduped)
// and whether a snapshot exists afterwards for this revision.
func writeHistorySnapshot(realPath string, content []byte, revision string, now time.Time) (historyEntry, bool, error) {
	prefix := revisionPrefix12(revision)
	if prefix == "" || len(prefix) != 12 {
		return historyEntry{}, false, fmt.Errorf("invalid revision for history")
	}
	dir := historyDirFor(realPath)
	entries, err := listHistoryEntries(dir)
	if err != nil {
		return historyEntry{}, false, err
	}
	if len(entries) > 0 && entries[0].Prefix == prefix {
		return entries[0], false, nil
	}
	if err := ensureDir0700(historyRootDir()); err != nil {
		return historyEntry{}, false, err
	}
	if err := ensureDir0700(dir); err != nil {
		return historyEntry{}, false, err
	}
	// meta.json is (re)written with the snapshot so it always names the real
	// path of the directory it sits in.
	meta, _ := json.Marshal(historyMeta{Path: realPath})
	if err := atomicWrite0600(filepath.Join(dir, "meta.json"), meta); err != nil {
		return historyEntry{}, false, err
	}
	nano := now.UnixNano()
	if len(entries) > 0 && entries[0].Nano >= nano {
		// A frozen or backwards clock must not collide with (or reorder) the
		// snapshots already stored: keep names strictly increasing per file.
		nano = entries[0].Nano + 1
	}
	id := fmt.Sprintf("%d-%s", nano, prefix)
	if err := atomicWrite0600(filepath.Join(dir, id+".md"), content); err != nil {
		return historyEntry{}, false, err
	}
	entry := historyEntry{ID: id, Nano: nano, Prefix: prefix, Size: int64(len(content))}
	return entry, true, nil
}

// Required snapshots must be readable and byte-exact even when the regular
// history deduplication reused an existing filename based on its hash prefix.
func writeRequiredHistorySnapshot(realPath string, content []byte, revision string, now time.Time) (historyEntry, error) {
	entry, _, err := writeHistorySnapshot(realPath, content, revision, now)
	if err != nil {
		return historyEntry{}, err
	}
	stored, err := os.ReadFile(filepath.Join(historyDirFor(realPath), entry.ID+".md"))
	if err != nil {
		return historyEntry{}, fmt.Errorf("cannot verify history snapshot: %w", err)
	}
	if !bytes.Equal(stored, content) {
		return historyEntry{}, fmt.Errorf("history snapshot does not match verified content")
	}
	return entry, nil
}

// historyLastWritten remembers, per real path, the revision this process
// wrote last. Callers hold diskWriteMu (save/rename), the mutex only guards
// the map itself.
var (
	historyLastWrittenMu sync.Mutex
	historyLastWritten   = map[string]string{}
)

func historyLastWrittenRevision(realPath string) string {
	historyLastWrittenMu.Lock()
	defer historyLastWrittenMu.Unlock()
	return historyLastWritten[realPath]
}

func historySetLastWritten(realPath, revision string) {
	historyLastWrittenMu.Lock()
	defer historyLastWrittenMu.Unlock()
	historyLastWritten[realPath] = revision
}

// newestHistoryEntry returns the newest snapshot of realPath, if any.
func newestHistoryEntry(realPath string) (historyEntry, bool) {
	entries, err := listHistoryEntries(historyDirFor(realPath))
	if err != nil || len(entries) == 0 {
		return historyEntry{}, false
	}
	return entries[0], true
}

// maybeSnapshotBeforeSave captures the on-disk state that a save is about to
// replace when it is not already the newest snapshot: this preserves the
// initial state of a file and any external modification. Best-effort.
func maybeSnapshotBeforeSave(writePath string, snap diskSnapshot, nextRevision string) {
	if !snap.Exists {
		return
	}
	realPath := historyRealPath(writePath)
	entries, err := listHistoryEntries(historyDirFor(realPath))
	if err != nil {
		log.Printf("rigo history: list before save failed for %s: %v", realPath, err)
	} else if len(entries) > 0 && entries[0].Prefix != revisionPrefix12(snap.Revision) {
		for _, entry := range entries {
			if entry.Prefix == revisionPrefix12(nextRevision) {
				// Returning to an older snapshot would otherwise discard the
				// throttled intermediate content written by this process.
				now := historyNowFunc()
				if _, _, err := writeHistorySnapshot(realPath, snap.Content, snap.Revision, now); err != nil {
					log.Printf("rigo history: snapshot before return failed for %s: %v", realPath, err)
					return
				}
				if err := pruneHistoryDir(historyDirFor(realPath), now); err != nil {
					log.Printf("rigo history: prune failed for %s: %v", realPath, err)
				}
				return
			}
		}
	}
	// The disk still holds what this process wrote last: it is not an
	// external change but a throttled autosave, and capturing it here would
	// turn every autosave into a snapshot (the throttle would never apply).
	// Throttled content is captured by the next save past the throttle, or by
	// the first save after a restart (the map is per process).
	if historyLastWrittenRevision(realPath) == snap.Revision {
		return
	}
	if last, ok := newestHistoryEntry(realPath); ok && last.Prefix == revisionPrefix12(snap.Revision) {
		return
	}
	now := historyNowFunc()
	if _, _, err := writeHistorySnapshot(realPath, snap.Content, snap.Revision, now); err != nil {
		log.Printf("rigo history: snapshot before save failed for %s: %v", realPath, err)
		return
	}
	if err := pruneHistoryDir(historyDirFor(realPath), now); err != nil {
		log.Printf("rigo history: prune failed for %s: %v", realPath, err)
	}
}

// snapshotReplacedDestination preserves content that atomicWrite is about to
// replace. It intentionally ignores the autosave throttle and last-written map.
func snapshotReplacedDestination(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", path)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // dangling symlink: there is no content to preserve
		}
		return err
	}
	realPath := historyPathAfterReplacement(path)
	now := historyNowFunc()
	if _, err := writeRequiredHistorySnapshot(realPath, content, contentRevision(content), now); err != nil {
		return err
	}
	if err := pruneHistoryDir(historyDirFor(realPath), now); err != nil {
		log.Printf("rigo history: prune failed for %s: %v", realPath, err)
	}
	return nil
}

// maybeSnapshotAfterSave stores the just-written content when the save is an
// explicit checkpoint or the newest snapshot is older than the throttle.
// Best-effort: errors are logged and never fail the save.
func maybeSnapshotAfterSave(writePath string, content []byte, revision string, checkpoint bool) {
	realPath := historyRealPath(writePath)
	historySetLastWritten(realPath, revision)
	now := historyNowFunc()
	last, hasLast := newestHistoryEntry(realPath)
	if hasLast && last.Prefix == revisionPrefix12(revision) {
		return // dedup: never two consecutive snapshots with the same revision
	}
	if !checkpoint {
		if hasLast {
			lastTime := time.Unix(0, last.Nano)
			if now.Sub(lastTime) <= historyThrottle {
				return
			}
		}
	}
	if _, _, err := writeHistorySnapshot(realPath, content, revision, now); err != nil {
		log.Printf("rigo history: snapshot after save failed for %s: %v", realPath, err)
		return
	}
	if err := pruneHistoryDir(historyDirFor(realPath), now); err != nil {
		log.Printf("rigo history: prune failed for %s: %v", realPath, err)
	}
}

// moveHistoryDir best-effort moves (or merges) the history of oldReal under
// newReal after a successful rename (never for a copy). keepOld copies instead,
// for a renamed symlink whose target stays on disk. Errors are logged.
func moveHistoryDir(oldReal, newReal string, keepOld bool) {
	if oldReal == "" || newReal == "" || oldReal == newReal {
		return
	}
	oldDir := historyDirFor(oldReal)
	newDir := historyDirFor(newReal)
	if oldDir == newDir {
		return
	}
	if _, err := os.Stat(oldDir); err != nil {
		return // no history to move
	}
	if err := ensureDir0700(historyRootDir()); err != nil {
		log.Printf("rigo history: move %s -> %s: %v", oldDir, newDir, err)
		return
	}
	if _, err := os.Stat(newDir); os.IsNotExist(err) && !keepOld {
		if err := os.Rename(oldDir, newDir); err != nil {
			log.Printf("rigo history: move %s -> %s: %v", oldDir, newDir, err)
			return
		}
	} else {
		// Destination history already exists (e.g. an overwritten file):
		// merge snapshots that are not already there, then drop the old dir.
		if err := ensureDir0700(newDir); err != nil {
			log.Printf("rigo history: move %s -> %s: %v", oldDir, newDir, err)
			return
		}
		des, err := os.ReadDir(oldDir)
		if err != nil {
			log.Printf("rigo history: move %s -> %s: %v", oldDir, newDir, err)
			return
		}
		mergeFailed := false
		for _, de := range des {
			if de.IsDir() {
				continue
			}
			src := filepath.Join(oldDir, de.Name())
			dst := filepath.Join(newDir, de.Name())
			if _, err := os.Stat(dst); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				log.Printf("rigo history: check merge destination %s: %v", dst, err)
				mergeFailed = true
				continue
			}
			data, err := os.ReadFile(src)
			if err != nil {
				log.Printf("rigo history: read merge source %s: %v", src, err)
				mergeFailed = true
				continue
			}
			if err := atomicWrite0600(dst, data); err != nil {
				log.Printf("rigo history: write merge destination %s: %v", dst, err)
				mergeFailed = true
			}
		}
		if !mergeFailed && !keepOld {
			_ = os.RemoveAll(oldDir)
		}
	}
	// The moved/merged history now belongs to the new path.
	meta, _ := json.Marshal(historyMeta{Path: newReal})
	_ = ensureDir0700(newDir)
	if err := atomicWrite0600(filepath.Join(newDir, "meta.json"), meta); err != nil {
		log.Printf("rigo history: update meta for %s: %v", newReal, err)
	}
}

// ------------------------------------------------------- Drafts
//
// Drafts live in ~/.rigo/drafts/<id>.json (0600, dir 0700) with
// {id, title, path, content, updated}. `updated` is unix milliseconds when
// stamped by the server; a client-supplied value is kept (the UI sends
// Date.now()) so an old draft can also be recognised as stale.

type draftRecord struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Path    string `json:"path"`
	Content string `json:"content"`
	Updated int64  `json:"updated"`
}

type draftSummary struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Path    string `json:"path"`
	Updated int64  `json:"updated"`
}

const draftMaxAge = 30 * 24 * time.Hour

func draftFilePath(id string) string {
	return filepath.Join(draftsRootDir(), id+".json")
}

// Draft requests travel on separate connections and may be handled out of
// order: a late PUT could bring back a deleted draft, a late DELETE could drop
// a newer one. The UI numbers them and the older ones are ignored.
var (
	draftOrderMu sync.Mutex
	draftOrder   = map[string]int64{} // draft file -> newest sequence applied
)

// draftSuperseded reports whether a newer request for this draft was already
// applied, and records seq otherwise. Unnumbered requests (0) always apply.
// The caller holds draftOrderMu until its file operation is done.
func draftSuperseded(id string, seq int64) bool {
	if seq <= 0 {
		return false
	}
	key := draftFilePath(id)
	if seq < draftOrder[key] {
		return true
	}
	draftOrder[key] = seq
	return false
}

func saveDraftRecord(rec draftRecord) error {
	if err := ensureDir0700(draftsRootDir()); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return atomicWrite0600(draftFilePath(rec.ID), data)
}

func readDraftRecord(id string) (draftRecord, error) {
	var rec draftRecord
	data, err := os.ReadFile(draftFilePath(id))
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, err
	}
	return rec, nil
}

func draftRecordRevision(rec draftRecord) string {
	data, _ := json.Marshal(rec)
	return contentRevision(data)
}

// listDraftRecords reads every valid draft, deleting those older than 30
// days (by `updated`, falling back to the file mtime). Sorted newest first.
func listDraftRecords(now time.Time) []draftRecord {
	dir := draftsRootDir()
	des, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []draftRecord
	for _, de := range des {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(de.Name(), ".json")
		if !draftIDRe.MatchString(id) {
			continue
		}
		rec, err := readDraftRecord(id)
		if err != nil {
			continue
		}
		updated := rec.Updated
		if updated == 0 {
			if info, err := de.Info(); err == nil {
				updated = info.ModTime().UnixMilli()
				rec.Updated = updated
			}
		}
		if updated > 0 && now.Sub(time.UnixMilli(updated)) > draftMaxAge {
			_ = os.Remove(draftFilePath(id))
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	return out
}

// ------------------------------------------------------- HTTP endpoints

type historyVersionOut struct {
	ID       string `json:"id"`
	Time     int64  `json:"time"` // unix milliseconds
	Size     int64  `json:"size"`
	Revision string `json:"revision"`
}

func registerHistoryDraftRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/history", authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := r.URL.Query().Get("path")
		if p == "" {
			http.Error(w, "missing path", http.StatusBadRequest)
			return
		}
		cleanPath, err := cleanAbs(p)
		if err != nil || !isSafeMarkdownPath(cleanPath) {
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		realPath := historyRealPath(cleanPath)
		dir := historyDirFor(realPath)
		entries, err := listHistoryEntries(dir)
		if err != nil {
			http.Error(w, "cannot read history", http.StatusInternalServerError)
			return
		}
		versions := []historyVersionOut{}
		for _, e := range entries {
			revision := ""
			if data, err := os.ReadFile(filepath.Join(dir, e.ID+".md")); err == nil {
				revision = contentRevision(data)
			}
			versions = append(versions, historyVersionOut{
				ID:       e.ID,
				Time:     e.Nano / int64(time.Millisecond),
				Size:     e.Size,
				Revision: revision,
			})
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"path":     cleanPath,
			"versions": versions,
		})
	}))

	mux.HandleFunc("/api/history/version", authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := r.URL.Query().Get("path")
		id := r.URL.Query().Get("id")
		if p == "" {
			http.Error(w, "missing path", http.StatusBadRequest)
			return
		}
		cleanPath, err := cleanAbs(p)
		if err != nil || !isSafeMarkdownPath(cleanPath) {
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		if !historyIDRe.MatchString(id) {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		// The id is strictly validated above, so joining it can never escape
		// the history directory of this file.
		realPath := historyRealPath(cleanPath)
		filePath := filepath.Join(historyDirFor(realPath), id+".md")
		data, err := os.ReadFile(filePath)
		if err != nil {
			if os.IsNotExist(err) {
				http.Error(w, "version not found", http.StatusNotFound)
				return
			}
			http.Error(w, "cannot read version", http.StatusInternalServerError)
			return
		}
		e, _ := parseHistoryEntry(id + ".md")
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"id":       id,
			"time":     e.Nano / int64(time.Millisecond),
			"revision": contentRevision(data),
			"content":  string(data),
		})
	}))

	mux.HandleFunc("/api/draft", authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut, http.MethodPost:
			var body struct {
				draftRecord
				Seq int64 `json:"seq"`
			}
			if err := decodeJSONBody(w, r, &body); err != nil {
				return
			}
			rec := body.draftRecord
			if !draftIDRe.MatchString(rec.ID) {
				http.Error(w, "invalid draft id", http.StatusBadRequest)
				return
			}
			if rec.Path != "" {
				cleanPath, err := cleanAbs(rec.Path)
				if err != nil || !isSafeMarkdownPath(cleanPath) {
					http.Error(w, "invalid path", http.StatusBadRequest)
					return
				}
				rec.Path = cleanPath
			}
			if rec.Updated == 0 {
				rec.Updated = historyNowFunc().UnixMilli()
			}
			draftOrderMu.Lock()
			defer draftOrderMu.Unlock()
			if draftSuperseded(rec.ID, body.Seq) {
				writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "id": rec.ID, "superseded": true})
				return
			}
			if err := saveDraftRecord(rec); err != nil {
				http.Error(w, "cannot save draft: "+err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{
				"success": true,
				"id":      rec.ID,
				"updated": rec.Updated,
			})
		case http.MethodGet:
			id := r.URL.Query().Get("id")
			if !draftIDRe.MatchString(id) {
				http.Error(w, "invalid draft id", http.StatusBadRequest)
				return
			}
			rec, err := readDraftRecord(id)
			if err != nil {
				if os.IsNotExist(err) {
					http.Error(w, "draft not found", http.StatusNotFound)
					return
				}
				http.Error(w, "cannot read draft", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, struct {
				draftRecord
				Revision string `json:"revision"`
			}{rec, draftRecordRevision(rec)})
		case http.MethodDelete:
			id := r.URL.Query().Get("id")
			if !draftIDRe.MatchString(id) {
				http.Error(w, "invalid draft id", http.StatusBadRequest)
				return
			}
			seq, _ := strconv.ParseInt(r.URL.Query().Get("seq"), 10, 64)
			draftOrderMu.Lock()
			defer draftOrderMu.Unlock()
			if expected := r.URL.Query().Get("if_revision"); expected != "" {
				if !validDiskRevision(expected) {
					http.Error(w, "invalid draft revision", http.StatusBadRequest)
					return
				}
				current, err := readDraftRecord(id)
				if err != nil && !os.IsNotExist(err) {
					http.Error(w, "cannot read draft", http.StatusInternalServerError)
					return
				}
				if err == nil && draftRecordRevision(current) != expected {
					writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "id": id, "superseded": true})
					return
				}
			}
			if draftSuperseded(id, seq) {
				writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "id": id, "superseded": true})
				return
			}
			if err := os.Remove(draftFilePath(id)); err != nil && !os.IsNotExist(err) {
				http.Error(w, "cannot delete draft", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]interface{}{"success": true, "id": id})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))

	mux.HandleFunc("/api/drafts", authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		draftOrderMu.Lock()
		defer draftOrderMu.Unlock()
		recs := listDraftRecords(historyNowFunc())
		drafts := []draftSummary{}
		for _, rec := range recs {
			drafts = append(drafts, draftSummary{ID: rec.ID, Title: rec.Title, Path: rec.Path, Updated: rec.Updated})
		}
		writeJSON(w, http.StatusOK, map[string]interface{}{"drafts": drafts})
	}))
}
