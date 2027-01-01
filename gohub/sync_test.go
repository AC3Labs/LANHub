package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
)

// fileAgent is a pretend agent holding files in memory.
type fileAgent struct {
	mu         sync.Mutex
	files      map[string]string // "/src/a" -> contents
	unreadable string            // a folder whose listing fails
	shortCopy  bool              // copies arrive cut off
	noReplace  bool              // an agent older than 1.7.2
}

func (a *fileAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var in struct {
		Path        string `json:"path"`
		NewName     string `json:"new_name"`
		Source      string `json:"source"`
		Destination string `json:"destination"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	switch r.URL.Path {
	case "/api/health":
		features := []string{"replace"}
		if a.noReplace {
			features = nil
		}
		writeJSON(w, 200, map[string]any{"version": "1.7.2", "features": features})
	case "/api/list":
		dir := r.URL.Query().Get("path")
		if dir == a.unreadable {
			writeJSON(w, 403, map[string]string{"message": "Permission denied."})
			return
		}
		entries := []Entry{}
		seen := map[string]bool{}
		exists := false
		for p, body := range a.files {
			rest, ok := strings.CutPrefix(p, dir+"/")
			if !ok {
				continue
			}
			exists = true
			name, _, deeper := strings.Cut(rest, "/")
			if seen[name] {
				continue
			}
			seen[name] = true
			e := Entry{Name: name, Path: dir + "/" + name, Type: "dir"}
			if !deeper {
				size := int64(len(body))
				e.Type, e.Size, e.Modified = "file", &size, "same"
			}
			entries = append(entries, e)
		}
		if !exists {
			writeJSON(w, 404, map[string]string{"message": "not a directory"})
			return
		}
		writeJSON(w, 200, map[string]any{"entries": entries})
	case "/api/copy":
		body := a.files[in.Source]
		if a.shortCopy {
			body = body[:len(body)/2]
		}
		a.files[in.Destination] = body
		writeJSON(w, 200, map[string]any{})
	case "/api/delete":
		delete(a.files, in.Path)
		writeJSON(w, 200, map[string]any{})
	case "/api/rename", "/api/replace":
		from, to := in.Path, path.Join(path.Dir(in.Path), in.NewName)
		if r.URL.Path == "/api/replace" {
			from, to = in.Source, in.Destination
		} else if _, taken := a.files[to]; taken {
			writeJSON(w, 409, map[string]string{"message": "exists"})
			return
		}
		a.files[to] = a.files[from]
		delete(a.files, from)
		writeJSON(w, 200, map[string]any{})
	default:
		writeJSON(w, 200, map[string]any{})
	}
}

func syncRig(t *testing.T, a *fileAgent) (*testHub, int64, int64) {
	h := newTestHub(t)
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	uid := h.user("a@b.c", false)
	m := h.machine("Box", srv, "linux")
	h.grant(uid, m, "full")
	return h, uid, m
}

func TestMirrorDeletesNothingWhenAScanIsIncomplete(t *testing.T) {
	for name, unreadable := range map[string]string{"source folder": "/src/sub", "source root": "/src", "destination folder": "/dst/sub"} {
		a := &fileAgent{unreadable: unreadable, files: map[string]string{"/src/a": "new", "/src/sub/b": "b", "/dst/a": "old!", "/dst/sub/b": "b", "/dst/extra": "x"}}
		h, _, m := syncRig(t, a)
		if _, err := h.app.runRule(context.Background(), m, m, "/src", "/dst", "mirror"); err == nil {
			t.Fatalf("%s: no error", name)
		}
		if len(a.files) != 5 || a.files["/dst/a"] != "old!" {
			t.Fatalf("%s: changed the destination: %v", name, a.files)
		}
	}
	was := maxSyncFiles
	maxSyncFiles = 2
	defer func() { maxSyncFiles = was }()
	a := &fileAgent{files: map[string]string{"/src/a": "1", "/src/b": "2", "/src/c": "3", "/dst/c": "3"}}
	h, _, m := syncRig(t, a)
	if _, err := h.app.runRule(context.Background(), m, m, "/src", "/dst", "mirror"); err == nil || len(a.files) != 4 {
		t.Fatal("ran on a list cut short", err, a.files)
	}
}

func TestSyncReplacesOnlyWithAWholeCopy(t *testing.T) {
	for _, old := range []bool{false, true} {
		a := &fileAgent{noReplace: old, shortCopy: true, files: map[string]string{"/src/a": "the new one", "/dst/a": "old", "/dst/extra": "x"}}
		h, _, m := syncRig(t, a)
		if _, err := h.app.runRule(context.Background(), m, m, "/src", "/dst", "mirror"); err == nil {
			t.Fatal("no error for a cut-off copy")
		}
		if a.files["/dst/a"] != "old" || len(a.files) != 3 {
			t.Fatalf("old=%v: the good file didn't survive: %v", old, a.files)
		}
		a.shortCopy = false
		if _, err := h.app.runRule(context.Background(), m, m, "/src", "/dst", "mirror"); err != nil {
			t.Fatal(err)
		}
		if a.files["/dst/a"] != "the new one" || len(a.files) != 2 {
			t.Fatalf("old=%v: %v", old, a.files)
		}
	}
}

func TestSyncRuleStopsWhenItsOwnerLosesAccess(t *testing.T) {
	a := &fileAgent{files: map[string]string{"/src/a": "1", "/dst/b": "2"}}
	h, uid, m := syncRig(t, a)
	add := func(owner any) {
		h.exec(`INSERT INTO sync_rules (name, source_machine_id, source_path, destination_machine_id, destination_path, direction,
			interval_minutes, enabled, has_conflict, created_by, created_at, updated_at) VALUES ('r', ?, '/src', ?, '/dst', 'mirror', 5, 1, 0, ?, ?, ?)`,
			m, m, owner, nowDB(), nowDB())
	}
	add(uid)
	add(nil) // its owner was deleted
	h.exec(`UPDATE machine_user SET role = 'read_only' WHERE user_id = ?`, uid)
	h.app.runSyncRules(context.Background())
	var on int
	h.store.db.QueryRow(`SELECT count(*) FROM sync_rules WHERE enabled = 1`).Scan(&on)
	if on != 0 || len(a.files) != 2 || a.files["/dst/b"] != "2" {
		t.Fatal("rules still ran:", on, a.files)
	}
}
