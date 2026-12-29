package main

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func mustKey(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeKey(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The worked example in RFC 8291, section 5.
func TestPushEncryptionMatchesRFC8291(t *testing.T) {
	sender, err := ecdh.P256().NewPrivateKey(mustKey(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encryptPush([]byte("When I grow up, I want to be a watermelon"),
		mustKey(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		mustKey(t, "BTBZMqHH6r4Tts7J_aSIgg"), sender, mustKey(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27ml" +
		"mlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPT" +
		"pK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64url.EncodeToString(got) != want {
		t.Fatalf("got %s", b64url.EncodeToString(got))
	}
}

type pushService struct {
	mu     sync.Mutex
	status int
	seen   []*http.Request
	srv    *httptest.Server
}

func newPushService(t *testing.T) *pushService {
	p := &pushService{status: 201}
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.seen = append(p.seen, r.Clone(r.Context()))
		w.WriteHeader(p.status)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pushService) count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.seen) }

func subscribeBody(endpoint string) map[string]any {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	return map[string]any{"endpoint": endpoint, "keys": map[string]string{
		"p256dh": b64url.EncodeToString(k.PublicKey().Bytes()), "auth": b64url.EncodeToString(make([]byte, 16))}}
}

func (h *testHub) notificationCount(userID int64) (n int) {
	h.store.db.QueryRow(`SELECT count(*) FROM notifications WHERE user_id = ?`, userID).Scan(&n)
	return n
}

func TestMachineAlertsReachOnlyPeopleWithAccess(t *testing.T) {
	h := newTestHub(t)
	ps := newPushService(t)
	h.app.push = ps.srv.Client()
	ann, bob := h.user("ann@example.com", false), h.user("bob@example.com", true)
	agent := newFakeAgent(t, "tok-box")
	box := h.machine("box", agent.srv, "linux")
	h.grant(ann, box, "read_only")

	a, b := h.client(), h.client()
	a.login("ann@example.com")
	b.login("bob@example.com")
	if resp, out := a.postJSON("/api/push/subscribe", subscribeBody(ps.srv.URL+"/ann")); resp.StatusCode != 200 {
		t.Fatalf("subscribe: %d %v", resp.StatusCode, out)
	}
	b.postJSON("/api/push/subscribe", subscribeBody(ps.srv.URL+"/bob"))

	h.app.notifyMachine(box, alert{Kind: "offline", Title: "box went offline", URL: "/dashboard"})
	h.app.sending.Wait()
	if h.notificationCount(ann) != 1 || h.notificationCount(bob) != 0 {
		t.Fatalf("ann %d, bob %d: only people with access should hear", h.notificationCount(ann), h.notificationCount(bob))
	}
	if ps.count() != 1 || ps.seen[0].URL.Path != "/ann" || ps.seen[0].Header.Get("Content-Encoding") != "aes128gcm" || ps.seen[0].Header.Get("Urgency") != "high" {
		t.Fatalf("pushes: %d", ps.count())
	}
	checkVAPID(t, h, ps.seen[0])

	// Muted: still under the bell, not pushed.
	a.postForm("/notifications", map[string][]string{"kind": {"online"}})
	h.app.notifyMachine(box, alert{Kind: "offline", Title: "again"})
	h.app.sending.Wait()
	if h.notificationCount(ann) != 2 || ps.count() != 1 {
		t.Fatalf("muted kinds: %d stored, %d pushed", h.notificationCount(ann), ps.count())
	}

	// Bob can't read or clear Ann's.
	_, body := b.get("/api/notifications")
	if strings.Contains(body, "box went offline") {
		t.Fatal("bob saw ann's alert")
	}
	b.postJSON("/api/notifications/read", map[string]int{"up_to": 1000})
	if _, body = a.get("/api/notifications"); !strings.Contains(body, `"unread":2`) {
		t.Fatalf("unread: %s", body)
	}
	a.get("/notifications")
	a.postJSON("/api/notifications/read", map[string]int{"up_to": 1000})
	if _, body = a.get("/api/notifications"); !strings.Contains(body, `"unread":0`) {
		t.Fatalf("after read: %s", body)
	}
	if resp, page := a.get("/notifications"); resp.StatusCode != 200 || !strings.Contains(page, "box went offline") {
		t.Fatalf("page: %d", resp.StatusCode)
	}

	// A subscription the browser dropped is forgotten.
	ps.mu.Lock()
	ps.status = 410
	ps.mu.Unlock()
	h.app.notifyMachine(box, alert{Kind: "online", Title: "back"})
	h.app.sending.Wait()
	if n := len(h.app.subscriptions(ann)); n != 0 {
		t.Fatalf("%d subscriptions left after 410", n)
	}
}

func checkVAPID(t *testing.T, h *testHub, r *http.Request) {
	t.Helper()
	token, key, ok := strings.Cut(strings.TrimPrefix(r.Header.Get("Authorization"), "vapid t="), ", k=")
	if !ok {
		t.Fatalf("authorization: %q", r.Header.Get("Authorization"))
	}
	parts := strings.Split(token, ".")
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), mustKey(t, key))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig := mustKey(t, parts[2])
	if !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("bad VAPID signature")
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	json.Unmarshal(mustKey(t, parts[1]), &claims)
	if !strings.HasPrefix(claims.Aud, "https://127.0.0.1") || claims.Exp < time.Now().Unix() || claims.Sub == "" {
		t.Fatalf("claims %+v", claims)
	}
	// The key stays the same, or every subscription would break.
	_, again, _ := h.app.vapidKey()
	if b64url.EncodeToString(again) != key {
		t.Fatal("signing key changed")
	}
}

func TestPushWontCallPrivateAddressesOrPlainHTTP(t *testing.T) {
	h := newTestHub(t)
	ps := newPushService(t) // listens on 127.0.0.1
	ann := h.user("ann@example.com", false)
	c := h.client()
	c.login("ann@example.com")
	if resp, _ := c.postJSON("/api/push/subscribe", subscribeBody("http://push.example.net/x")); resp.StatusCode != 422 {
		t.Fatalf("plain http accepted: %d", resp.StatusCode)
	}
	c.postJSON("/api/push/subscribe", subscribeBody(ps.srv.URL+"/x"))
	sent, err := h.app.pushToUser(ann, alert{Title: "t"})
	if sent != 0 || err == nil || !strings.Contains(err.Error(), "public push service") || ps.count() != 0 {
		t.Fatalf("sent %d err %v calls %d", sent, err, ps.count())
	}
}

func TestHealthCheckAlertsOnChangeOnly(t *testing.T) {
	h := newTestHub(t)
	ann := h.user("ann@example.com", false)
	agent := newFakeAgent(t, "tok-box")
	box := h.machine("box", agent.srv, "linux")
	h.grant(ann, box, "full")
	ctx := t.Context()
	h.app.checkHealth(ctx) // first sight: nothing to announce
	if h.notificationCount(ann) != 0 {
		t.Fatal("a new machine isn't 'back online'")
	}
	agent.srv.Close()
	h.app.checkHealth(ctx)
	h.app.checkHealth(ctx)
	h.app.sending.Wait()
	if h.notificationCount(ann) != 1 {
		t.Fatalf("offline alerts: %d", h.notificationCount(ann))
	}
}

func TestTransferAlerts(t *testing.T) {
	h, _, _, _, src, dst := relaySetup(t)
	var user int64
	h.store.db.QueryRow(`SELECT id FROM users LIMIT 1`).Scan(&user)
	add := func(status string, started time.Time) int64 {
		return h.exec(`INSERT INTO relay_transfers (source_machine_id, destination_machine_id, source_path, destination_path, kind, status, user_id, error, started_at, created_at, updated_at)
			VALUES (?, ?, '/a/film.mkv', '/b/film.mkv', 'copy', ?, ?, 'disk full', ?, ?, ?)`, src, dst, status, user, started.UTC().Format(dbTime), nowDB(), nowDB())
	}
	h.app.notifyTransfer(add("done", time.Now()), false)                     // quick: silent
	h.app.notifyTransfer(add("error", time.Now()), true)                     // cancelled: silent
	h.app.notifyTransfer(add("done", time.Now().Add(-2*time.Minute)), false) // slow
	h.app.notifyTransfer(add("error", time.Now()), false)                    // failed
	h.app.sending.Wait()
	var titles string
	h.store.db.QueryRow(`SELECT group_concat(title, '|') FROM notifications WHERE user_id = ?`, user).Scan(&titles)
	if titles != "Transfer finished: film.mkv|Transfer failed: film.mkv" {
		t.Fatalf("titles: %q", titles)
	}
}
