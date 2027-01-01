package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestNtfyConnectAndDeliver(t *testing.T) {
	t.Setenv("LANHUB_ALLOW_USER_PRIVATE", "true") // the pretend server is on loopback
	h := newTestHub(t)
	var mu sync.Mutex
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tk_secret" {
			w.WriteHeader(403)
			return
		}
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		defer mu.Unlock()
		got = append(got, m)
	}))
	t.Cleanup(srv.Close)
	ann := h.user("ann@example.com", false)
	c := h.client()
	c.login("ann@example.com")
	connect := func(topic, token string) int {
		resp, _ := c.postJSON("/api/ntfy/connect", map[string]string{"url": srv.URL, "topic": topic, "token": token})
		return resp.StatusCode
	}
	if code := connect("../etc", "tk_secret"); code != 422 {
		t.Fatalf("bad topic: %d", code)
	}
	if code := connect("alerts", "wrong"); code != 502 {
		t.Fatalf("refused token: %d", code)
	}
	if _, ok := h.app.ntfyLink(ann); ok {
		t.Fatal("saved a connection that didn't work")
	}
	if code := connect("alerts", "tk_secret"); code != 200 {
		t.Fatalf("connect: %d", code)
	}
	var stored string
	h.store.db.QueryRow(`SELECT token FROM ntfy_links WHERE user_id = ?`, ann).Scan(&stored)
	if strings.Contains(stored, "tk_secret") {
		t.Fatal("token stored in the clear")
	}
	if _, page := c.get("/notifications"); !strings.Contains(page, "alerts") || strings.Contains(page, "tk_secret") {
		t.Fatal("page should show the topic and never the token")
	}
	h.app.notifyUsers([]int64{ann}, alert{Kind: "offline", Title: "box went offline"})
	h.app.sending.Wait()
	if len(got) != 2 || got[1]["topic"] != "alerts" || got[1]["title"] != "box went offline" || got[1]["priority"] != float64(4) {
		t.Fatalf("delivered: %v", got)
	}
	c.postJSON("/api/ntfy/disconnect", map[string]string{})
	h.app.notifyUsers([]int64{ann}, alert{Kind: "offline", Title: "again"})
	h.app.sending.Wait()
	if len(got) != 2 {
		t.Fatal("sent after disconnecting")
	}
}
