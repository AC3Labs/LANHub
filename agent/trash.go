package main

// The LANHub recycle bin. Deleting from the Explorer moves the item into a
// ".lanhub-trash" folder on the same drive, so it's instant and nothing is
// copied. A small registry next to config.json remembers where it came from.
// /api/delete is still permanent: moves between machines and sync rely on it.

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const trashDirName = ".lanhub-trash"
const defaultTrashDays = 30

type TrashItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Original string `json:"original"`
	Stored   string `json:"stored"`
	Type     string `json:"type"`
	Size     *int64 `json:"size"`
	Deleted  string `json:"deleted"`
}

type trashStore struct {
	mu    sync.Mutex
	file  string
	items []TrashItem
}

func openTrash(file string) (*trashStore, error) {
	t := &trashStore{file: file}
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &t.items); err != nil {
		// Keep the unreadable registry for a person to look at; the items
		// themselves are still on disk under .lanhub-trash.
		os.Rename(file, file+".bad")
		t.items = nil
	}
	return t, nil
}

// save writes the registry through a temporary file, so a crash leaves
// either the old one or the new one.
func (t *trashStore) save() error {
	raw, err := json.Marshal(t.items)
	if err != nil {
		return err
	}
	if err := os.WriteFile(t.file+".tmp", raw, 0600); err != nil {
		return err
	}
	return os.Rename(t.file+".tmp", t.file)
}

// resolveEntry is resolvePath for the item itself: links in the folders
// above it are followed, but a link being deleted stays a link.
func resolveEntry(raw string) (string, error) {
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", newError(400, "invalid path %s", raw)
	}
	parent, err := resolvePath(filepath.Dir(abs))
	if err != nil {
		return "", err
	}
	if filepath.Dir(abs) == abs {
		return parent, nil
	}
	return filepath.Join(parent, filepath.Base(abs)), nil
}

func inTrash(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == trashDirName {
			return true
		}
	}
	return false
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// trashBases are the folders that could hold the bin for path, best first:
// the top of its drive, then each folder below that down to its parent (an
// agent without admin rights can't always write at the top).
func trashBases(path string) []string {
	top := volumeTop(path)
	var bases []string
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		ok := len(allowedRoots) == 0
		for _, root := range allowedRoots {
			ok = ok || within(dir, root)
		}
		if ok {
			bases = append([]string{dir}, bases...)
		}
		if dir == top || filepath.Dir(dir) == dir {
			return bases
		}
	}
}

func (t *trashStore) Move(path string) (*TrashItem, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, newError(404, "%s does not exist.", path)
	}
	if filepath.Dir(path) == path || path == volumeTop(path) {
		return nil, newError(400, "A whole drive can't be deleted.")
	}
	if inTrash(path) {
		return nil, newError(400, "%s is already in the recycle bin.", path)
	}
	for _, root := range allowedRoots {
		if path == root {
			return nil, newError(400, "%s is a shared folder itself and can't be deleted.", path)
		}
	}

	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	item := TrashItem{ID: hex.EncodeToString(buf), Name: filepath.Base(path), Original: path, Type: "file", Deleted: time.Now().UTC().Format(time.RFC3339)}
	if info.IsDir() {
		item.Type = "dir"
	} else if info.Mode().IsRegular() {
		size := info.Size()
		item.Size = &size
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	var last error
	for _, base := range trashBases(path) {
		bin := filepath.Join(base, trashDirName)
		if within(bin, path) {
			continue
		}
		_, statErr := os.Lstat(bin)
		created := statErr != nil
		holder := filepath.Join(bin, item.ID)
		if err := prepareBin(bin); err != nil {
			last = err
			continue
		}
		if err := os.Mkdir(holder, 0700); err != nil {
			last = err
			continue
		}
		item.Stored = filepath.Join(holder, item.Name)
		if err := os.Rename(path, item.Stored); err != nil {
			last = err
			os.Remove(holder)
			if created {
				os.Remove(bin)
			}
			continue
		}
		before := append([]TrashItem(nil), t.items...)
		t.relocate(path, item.Stored) // bins inside a deleted folder move with it
		t.items = append(t.items, item)
		if err := t.save(); err != nil {
			// Without a record it couldn't be restored: put it back.
			t.items = before
			os.Rename(item.Stored, path)
			os.Remove(holder)
			return nil, newError(500, "Couldn't record the deletion, so nothing was deleted: %s", err)
		}
		return &item, nil
	}
	return nil, newError(409, "Couldn't move %s to the recycle bin (%v). Nothing was deleted.", item.Name, last)
}

// relocate rewrites where binned items are kept when a folder holding a
// bin is itself moved. The caller holds the lock.
func (t *trashStore) relocate(from, to string) {
	for i := range t.items {
		if t.items[i].Stored != from && within(t.items[i].Stored, from) {
			t.items[i].Stored = to + strings.TrimPrefix(t.items[i].Stored, from)
		}
	}
}

func (t *trashStore) find(id string) int {
	for i := range t.items {
		if t.items[i].ID == id {
			return i
		}
	}
	return -1
}

func (t *trashStore) Restore(id string) (*TrashItem, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	i := t.find(id)
	if i < 0 {
		return nil, newError(404, "That item is no longer in the recycle bin.")
	}
	item := t.items[i]
	target, err := resolveEntry(item.Original)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(target); err == nil {
		return nil, newError(409, "%s already exists, so the deleted one wasn't restored. Rename or move it first.", target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return nil, newError(500, "%s", err)
	}
	if err := os.Rename(item.Stored, target); err != nil {
		return nil, newError(500, "Couldn't restore %s: %s", item.Name, err)
	}
	t.items = append(t.items[:i], t.items[i+1:]...)
	t.relocate(item.Stored, target)
	t.removeHolder(item.Stored)
	if err := t.save(); err != nil {
		return nil, newError(500, "Restored, but the recycle bin list couldn't be saved: %s", err)
	}
	return &item, nil
}

// removeHolder tidies the item's numbered folder, and the bin once empty.
func (t *trashStore) removeHolder(stored string) {
	holder := filepath.Dir(stored)
	os.Remove(holder)
	os.Remove(filepath.Dir(holder))
}

// Purge permanently removes the items pick chooses.
func (t *trashStore) Purge(pick func(TrashItem) bool) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var keep []TrashItem
	var failed error
	n := 0
	for _, item := range t.items {
		if !pick(item) {
			keep = append(keep, item)
			continue
		}
		// Only ever delete from inside a bin, whatever the registry says.
		if !inTrash(item.Stored) {
			continue
		}
		if err := os.RemoveAll(filepath.Dir(item.Stored)); err != nil {
			failed = err
			keep = append(keep, item)
			continue
		}
		os.Remove(filepath.Dir(filepath.Dir(item.Stored)))
		n++
	}
	t.items = keep
	if err := t.save(); err != nil {
		return n, err
	}
	return n, failed
}

// List returns the newest first, dropping records whose files are gone.
func (t *trashStore) List() []TrashItem {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []TrashItem{}
	for _, item := range t.items {
		if _, err := os.Lstat(item.Stored); err == nil {
			out = append(out, item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Deleted > out[j].Deleted })
	return out
}

// expire empties items older than days; a negative number keeps everything.
func (t *trashStore) expire(days int, now time.Time) {
	if days < 0 {
		return
	}
	if days == 0 {
		days = defaultTrashDays
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	t.Purge(func(i TrashItem) bool {
		when, err := time.Parse(time.RFC3339, i.Deleted)
		return err == nil && when.Before(cutoff)
	})
}

// ---- endpoints ----

func (t *trashStore) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/trash", func(w http.ResponseWriter, r *http.Request) {
		var body pathBody
		if err := decodeBody(r, &body); err != nil || body.Path == "" {
			writeError(w, 400, "path is required.")
			return
		}
		path, err := resolveEntry(body.Path)
		if err != nil {
			handleErr(w, err)
			return
		}
		item, err := t.Move(path)
		if err != nil {
			handleErr(w, err)
			return
		}
		writeJSON(w, 200, item)
	})
	mux.HandleFunc("GET /api/trash", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"items": t.List()})
	})
	mux.HandleFunc("POST /api/trash/restore", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ ID string }
		if err := decodeBody(r, &body); err != nil || body.ID == "" {
			writeError(w, 400, "id is required.")
			return
		}
		item, err := t.Restore(body.ID)
		if err != nil {
			handleErr(w, err)
			return
		}
		writeJSON(w, 200, item)
	})
	mux.HandleFunc("POST /api/trash/purge", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID  string
			All bool
		}
		if err := decodeBody(r, &body); err != nil || (body.ID == "" && !body.All) {
			writeError(w, 400, "id or all is required.")
			return
		}
		n, err := t.Purge(func(i TrashItem) bool { return body.All || i.ID == body.ID })
		if err != nil {
			writeError(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]int{"purged": n})
	})
}
