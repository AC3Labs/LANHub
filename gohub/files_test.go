package main

import (
	"fmt"
	"testing"
)

func TestDeleteNeverFallsBackToPermanentOnAnOldAgent(t *testing.T) {
	h := newTestHub(t)
	agent := newFakeAgent(t, "tok-Old")
	agent.files["/a.txt"] = []byte("x")
	uid := h.user("full@example.com", false)
	mid := h.machine("Old", agent.srv, "linux")
	h.grant(uid, mid, "full")
	c := h.client()
	c.login("full@example.com")

	resp, body := c.postJSON(fmt.Sprintf("/api/machines/%d/delete", mid), map[string]any{"path": "/a.txt"})
	if resp.StatusCode != 409 || body["needs_permanent"] != true {
		t.Fatalf("got %d %v", resp.StatusCode, body)
	}
	if len(agent.deleted) != 0 {
		t.Fatal("deleted without being asked")
	}
	resp, _ = c.postJSON(fmt.Sprintf("/api/machines/%d/delete", mid), map[string]any{"path": "/a.txt", "permanent": true})
	if resp.StatusCode != 200 || len(agent.deleted) != 1 {
		t.Fatalf("permanent delete: %d %v", resp.StatusCode, agent.deleted)
	}
}

func TestReadOnlyUsersCannotUseTheBinOrChangeZips(t *testing.T) {
	h := newTestHub(t)
	agent := newFakeAgent(t, "tok-M")
	uid := h.user("ro@example.com", false)
	mid := h.machine("M", agent.srv, "linux")
	h.grant(uid, mid, "read_only")
	c := h.client()
	c.login("ro@example.com")
	base := fmt.Sprintf("/api/machines/%d", mid)

	for _, p := range []string{"/delete", "/trash/restore", "/trash/purge", "/zip/create", "/zip/extract"} {
		resp, _ := c.postJSON(base+p, map[string]any{"path": "/a", "id": "x", "all": true, "dest": "/b", "paths": []string{"/a"}})
		if resp.StatusCode != 403 {
			t.Errorf("%s: got %d, want 403", p, resp.StatusCode)
		}
	}
	if resp, _ := c.get(base + "/trash"); resp.StatusCode != 403 {
		t.Errorf("bin listing: got %d, want 403", resp.StatusCode)
	}
}

func TestRenameRefusesPaths(t *testing.T) {
	h := newTestHub(t)
	agent := newFakeAgent(t, "tok-M")
	uid := h.user("full@example.com", false)
	mid := h.machine("M", agent.srv, "linux")
	h.grant(uid, mid, "full")
	c := h.client()
	c.login("full@example.com")
	for _, name := range []string{"../x", "a/b", `a\b`, ".."} {
		resp, _ := c.postJSON(fmt.Sprintf("/api/machines/%d/rename", mid), map[string]any{"path": "/a", "new_name": name})
		if resp.StatusCode != 400 {
			t.Errorf("%q: got %d, want 400", name, resp.StatusCode)
		}
	}
}
