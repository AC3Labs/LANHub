package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestCopyToAnotherMachineNeverOverwrites(t *testing.T) {
	h, c, src, dst, sid, did := relaySetup(t)
	_ = h
	src.files["/data/a.txt"] = []byte("new")
	dst.dirs["/in"] = true
	dst.files["/in/a.txt"] = []byte("old")
	resp, _ := c.postJSON("/api/drop", map[string]any{"source_machine": sid, "source_path": "/data/a.txt", "name": "a.txt",
		"target_machine": did, "target_dir": "/in", "copy": true})
	if resp.StatusCode != http.StatusConflict || string(dst.files["/in/a.txt"]) != "old" {
		t.Fatalf("got %d, file %q", resp.StatusCode, dst.files["/in/a.txt"])
	}
}

func TestCancelStopsARelayAndKeepsTheSource(t *testing.T) {
	h, c, src, dst, sid, did := relaySetup(t)
	src.files["/data/a.txt"] = []byte("x")
	dst.dirs["/in"] = true
	m1, _ := h.store.Machine(sid)
	m2, _ := h.store.Machine(did)
	// Cancelled while still queued: register, cancel, then run.
	now := nowDB()
	id := h.exec(`INSERT INTO relay_transfers (source_machine_id, destination_machine_id, source_path, destination_path, kind, status, created_at, updated_at)
		VALUES (?, ?, '/data/a.txt', '/in/a.txt', 'move', 'queued', ?, ?)`, sid, did, now, now)
	ctx := h.app.relays.register(id)
	resp, _ := c.postJSON(fmt.Sprintf("/api/transfers/%d/cancel", id), map[string]any{})
	if resp.StatusCode != 200 || ctx.Err() != context.Canceled {
		t.Fatalf("cancel: %d %v", resp.StatusCode, ctx.Err())
	}
	h.app.relays.run(ctx, id, m1, "/data/a.txt", m2, "/in/a.txt", "move", false)
	status, msg, _ := waitRelay(t, h, id)
	if status != "error" || msg[:9] != "Cancelled" || len(src.deleted) != 0 || src.files["/data/a.txt"] == nil {
		t.Fatalf("%s %q deleted=%v", status, msg, src.deleted)
	}
	resp, _ = c.postJSON(fmt.Sprintf("/api/transfers/%d/cancel", id), map[string]any{})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second cancel: %d", resp.StatusCode)
	}
}

func TestDuplicateSearchNeedsAccessAndScanningAgents(t *testing.T) {
	h := newTestHub(t)
	agent := newFakeAgent(t, "tok-M")
	uid := h.user("u@example.com", false)
	mid := h.machine("M", agent.srv, "linux")
	other := h.machine("Secret", agent.srv, "linux")
	h.exec(`UPDATE machines SET agent_token = (SELECT agent_token FROM machines WHERE id = ?) WHERE id = ?`, mid, other)
	h.grant(uid, mid, "read_only")
	c := h.client()
	c.login("u@example.com")
	resp, _ := c.postJSON("/api/duplicates", map[string]any{"targets": []map[string]any{{"machine": other, "path": "/"}}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("someone else's machine: %d", resp.StatusCode)
	}
	resp, _ = c.postJSON(fmt.Sprintf("/api/machines/%d/scans", mid), map[string]any{"path": "/"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("old agent: %d", resp.StatusCode)
	}
	resp, body := c.postJSON("/api/duplicates", map[string]any{"targets": []map[string]any{{"machine": mid, "path": "/"}}})
	if resp.StatusCode != 200 || body["id"] == "" {
		t.Fatalf("start: %d %v", resp.StatusCode, body)
	}
}
