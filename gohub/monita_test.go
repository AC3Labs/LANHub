package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeMonita follows the parts of Monita's API that LANHub uses.
type fakeMonita struct {
	mu        sync.Mutex
	mfaCode   string
	signedOut bool
	messages  []map[string]any
}

func (f *fakeMonita) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "POST /monita/auth/local/login":
		if u, p, _ := r.BasicAuth(); u != "ann" || p != "secret-pass" {
			w.WriteHeader(401)
			return
		}
		if f.mfaCode != "" && r.Header.Get("X-Monita-MFA-Code") != f.mfaCode {
			w.WriteHeader(428)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: monitaCookie, Value: "session-1"})
		w.Write([]byte("{}"))
	case "POST /monita/application":
		if r.Header.Get("Authorization") != "Bearer session-1" {
			w.WriteHeader(401)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"token": "chan-token", "name": "LANHub"})
	case "POST /monita/auth/logout":
		f.signedOut = true
	case "GET /monita/application/current", "POST /monita/message":
		if r.Header.Get("X-Monita-Key") != "chan-token" {
			w.WriteHeader(401)
			return
		}
		if r.Method == "POST" {
			var m map[string]any
			json.NewDecoder(r.Body).Decode(&m)
			f.messages = append(f.messages, m)
		}
		w.Write([]byte(`{"name":"House alerts"}`))
	default:
		w.WriteHeader(404)
	}
}

func TestMonitaConnectAndDeliver(t *testing.T) {
	t.Setenv("LANHUB_ALLOW_USER_PRIVATE", "true") // the pretend server is on loopback
	h := newTestHub(t)
	fm := &fakeMonita{mfaCode: "123456"}
	srv := httptest.NewServer(fm)
	t.Cleanup(srv.Close)
	ann := h.user("ann@example.com", false)
	c := h.client()
	c.login("ann@example.com")
	connect := func(in map[string]string) (int, map[string]any) {
		resp, out := c.postJSON("/api/monita/connect", in)
		return resp.StatusCode, out
	}
	base := srv.URL + "/monita/"

	if code, out := connect(map[string]string{"url": base, "username": "ann", "password": "secret-pass"}); code != 422 || out["mfa"] != true {
		t.Fatalf("mfa prompt: %d %v", code, out)
	}
	if code, out := connect(map[string]string{"url": base, "username": "ann", "password": "secret-pass", "code": "123456"}); code != 200 {
		t.Fatalf("connect: %d %v", code, out)
	}
	if !fm.signedOut || len(fm.messages) != 1 {
		t.Fatalf("signed out %v, messages %d", fm.signedOut, len(fm.messages))
	}
	// Only the channel token is stored, and not in the clear.
	var row string
	h.store.db.QueryRow(`SELECT url || ' ' || token || ' ' || channel FROM monita_links WHERE user_id = ?`, ann).Scan(&row)
	if strings.Contains(row, "secret-pass") || strings.Contains(row, "session-1") || strings.Contains(row, "chan-token") {
		t.Fatalf("stored: %s", row)
	}
	if _, page := c.get("/notifications"); !strings.Contains(page, "Connected") || strings.Contains(page, "chan-token") {
		t.Fatal("page should show the connection and never the token")
	}

	h.app.notifyUsers([]int64{ann}, alert{Kind: "offline", Title: "box went offline", URL: "/dashboard"})
	h.app.sending.Wait()
	if len(fm.messages) != 2 || fm.messages[1]["title"] != "box went offline" || fm.messages[1]["priority"] != float64(8) || fm.messages[1]["message"] == "" {
		t.Fatalf("delivered: %v", fm.messages)
	}
	// A muted kind isn't sent.
	c.postForm("/notifications", map[string][]string{"kind": {"online"}})
	h.app.notifyUsers([]int64{ann}, alert{Kind: "offline", Title: "again"})
	h.app.sending.Wait()
	if len(fm.messages) != 2 {
		t.Fatal("muted alert was sent")
	}

	c.postJSON("/api/monita/disconnect", map[string]string{})
	if _, ok := h.app.monitaLink(ann); ok {
		t.Fatal("still connected")
	}
	if code, _ := connect(map[string]string{"url": base, "token": "chan-token"}); code != 200 {
		t.Fatalf("token connect: %d", code)
	}
	if l, _ := h.app.monitaLink(ann); l.Channel != "House alerts" {
		t.Fatalf("channel %q", l.Channel)
	}
}

func TestMonitaRefusesBadAddressesAndSignIns(t *testing.T) {
	h := newTestHub(t)
	srv := httptest.NewServer(&fakeMonita{})
	t.Cleanup(srv.Close)
	h.user("ann@example.com", false)
	c := h.client()
	c.login("ann@example.com")
	for _, bad := range []string{"monita.local", "file:///etc/passwd", "http://user:pw@host", "http://169.254.169.254"} {
		resp, _ := c.postJSON("/api/monita/connect", map[string]string{"url": bad, "token": "x"})
		if resp.StatusCode == 200 {
			t.Fatalf("accepted %s", bad)
		}
	}
	h.app.limiter.Clear("monita:1")
	// Guessing passwords through the hub is cut off.
	last := 0
	for range 6 {
		resp, _ := c.postJSON("/api/monita/connect", map[string]string{"url": srv.URL + "/monita", "username": "ann", "password": "nope"})
		last = resp.StatusCode
	}
	if last != 429 {
		t.Fatalf("sixth try: %d", last)
	}
}
