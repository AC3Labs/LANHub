package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSetupNeedsTheCodeAndHasOneWinner(t *testing.T) {
	h := newTestHub(t)
	form := func(email, code string) url.Values {
		return url.Values{"setup_code": {code}, "name": {"A"}, "email": {email}, "password": {"long-enough-1"}, "password_confirmation": {"long-enough-1"}}
	}
	c := h.client()
	c.get("/setup")
	if res, _ := c.postForm("/setup", form("a@b.c", "WRONG")); res.StatusCode != 422 || h.store.UserCount() != 0 {
		t.Fatal("made an account without the code", res.StatusCode)
	}
	if _, ok, err := h.app.createFirstAdmin("A", "a@b.c", "x"); !ok || err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := h.app.createFirstAdmin("B", "b@b.c", "x"); ok || h.store.UserCount() != 1 {
		t.Fatal("two first accounts")
	}
}

func TestCookiesAreSecureOverHTTPS(t *testing.T) {
	h := newTestHub(t)
	h.user("a@b.c", false)
	for proto, want := range map[string]bool{"https": true, "": false} {
		req := httptest.NewRequest(http.MethodGet, "/login", nil)
		req.Header.Set("X-Forwarded-Proto", proto)
		rec := httptest.NewRecorder()
		h.app.routes().ServeHTTP(rec, req)
		got := rec.Header().Get("Set-Cookie")
		if got == "" || strings.Contains(got, "Secure") != want {
			t.Errorf("proto %q: %q", proto, got)
		}
	}
}

func TestOrdinaryUsersCannotAimTheHubAtItself(t *testing.T) {
	h := newTestHub(t)
	user, _ := h.store.UserByID(h.user("u@b.c", false))
	admin, _ := h.store.UserByID(h.user("a@b.c", true))
	ctx := context.Background()
	for _, host := range []string{"127.0.0.1", "localhost", "::1", "169.254.169.254", "0.0.0.0", "x@127.0.0.1"} {
		if computerAddressAllowed(ctx, user, host) {
			t.Errorf("user allowed %s", host)
		}
	}
	if !computerAddressAllowed(ctx, user, "192.168.1.5") || !computerAddressAllowed(ctx, admin, "127.0.0.1") {
		t.Error("refused a home computer, or an administrator")
	}
	if h.app.clientFor(h.app.forUser(ctx, user.ID)) != h.app.publicOnly || h.app.clientFor(ctx) != h.app.publicOnly ||
		h.app.clientFor(h.app.forUser(ctx, admin.ID)) != h.app.selfHosted {
		t.Error("wrong client for the person")
	}
}

func TestReenrollingDoesNotTakeOverAWorkingComputer(t *testing.T) {
	h := newTestHub(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"version": "1.7.2"}) }))
	defer up.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	defer down.Close()
	uid := h.user("u@b.c", false)
	working, dead := h.machine("Laptop", up, "windows"), h.machine("Tower", down, "windows")
	h.grant(uid, working, "full")
	h.grant(uid, dead, "full")
	mine, _ := h.store.AccessibleMachines(uid, "name")
	other := strings.Repeat("n", 40)
	if got := h.app.replacedBy(context.Background(), mine, enrollRequest{Name: "laptop", Token: other}); got != nil {
		t.Error("a computer that still answers was replaced by its name")
	}
	if got := h.app.replacedBy(context.Background(), mine, enrollRequest{Name: "Tower", Token: other}); got == nil || got.ID != dead {
		t.Error("a reinstalled computer wasn't recognised")
	}
	if got := h.app.replacedBy(context.Background(), mine, enrollRequest{Name: "x", Token: "tok-Laptop"}); got == nil || got.ID != working {
		t.Error("its token wasn't recognised")
	}
	if name := h.app.freeName("Laptop"); name != "Laptop (2)" {
		t.Error(name)
	}
}
