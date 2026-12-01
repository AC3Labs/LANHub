package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "agent"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// fakeTLSAgent answers /api/health over https with its own certificate and
// counts the requests that reached it carrying the agent token.
func fakeTLSAgent(t *testing.T, gotToken *int32) *httptest.Server {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			atomic.AddInt32(gotToken, 1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok","hostname":"box","os":"linux","version":"1.4.1"}`))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{selfSignedCert(t)}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestAgentCertificateIsPinned(t *testing.T) {
	h := newTestHub(t)
	var realHits, fakeHits int32
	real := fakeTLSAgent(t, &realHits)
	impostor := fakeTLSAgent(t, &fakeHits)

	id := h.machine("Box", real, "linux")
	h.exec(`UPDATE machines SET use_tls = 1 WHERE id = ?`, id)
	health := func() error {
		m, err := h.store.Machine(id)
		if err != nil {
			t.Fatal(err)
		}
		ag, err := h.store.Agent(m)
		if err != nil {
			t.Fatal(err)
		}
		_, err = ag.Health(context.Background())
		return err
	}
	pointAt := func(s *httptest.Server) {
		u, _ := url.Parse(s.URL)
		port, _ := strconv.Atoi(u.Port())
		h.exec(`UPDATE machines SET port = ? WHERE id = ?`, port, id)
	}

	if err := health(); err != nil {
		t.Fatalf("first connection should pin and work: %v", err)
	}
	var pinned string
	h.store.db.QueryRow(`SELECT sha256 FROM go_machine_certs WHERE machine_id = ?`, id).Scan(&pinned)
	if len(pinned) != 64 {
		t.Fatalf("no certificate remembered: %q", pinned)
	}
	if err := health(); err != nil || realHits != 2 {
		t.Fatalf("same certificate again: err %v, hits %d", err, realHits)
	}

	// Another device at the agent's address, with its own certificate: refused
	// before the token is sent.
	pointAt(impostor)
	err := health()
	if err == nil || !errors.Is(err, ErrCertChanged) && !strings.Contains(err.Error(), "certificate changed") {
		t.Fatalf("impostor accepted: %v", err)
	}
	if fakeHits != 0 {
		t.Fatalf("the token reached the impostor %d time(s)", fakeHits)
	}

	// Re-entering the token (ForgetCertPin) accepts the new certificate.
	h.store.ForgetCertPin(id)
	if err := health(); err != nil || fakeHits != 1 {
		t.Fatalf("after forgetting, the new certificate should pin: err %v, hits %d", err, fakeHits)
	}
}

func TestSavingMachineWithTokenForgetsCertificate(t *testing.T) {
	h := newTestHub(t)
	var hits int32
	agent := fakeTLSAgent(t, &hits)
	admin := h.user("admin@example.com", true)
	id := h.machine("Box", agent, "linux")
	h.grant(admin, id, "full")
	u, _ := url.Parse(agent.URL)
	pins := func() int {
		var n int
		h.store.db.QueryRow(`SELECT count(*) FROM go_machine_certs WHERE machine_id = ?`, id).Scan(&n)
		return n
	}
	pin := func() {
		h.exec(`INSERT OR REPLACE INTO go_machine_certs (machine_id, sha256, first_seen) VALUES (?, 'old', ?)`, id, nowDB())
	}
	c := h.client()
	c.login("admin@example.com")
	save := func(token string) {
		c.get("/dashboard")
		resp, body := c.postForm(fmt.Sprintf("/machines/%d", id), url.Values{"name": {"Box"}, "host": {u.Hostname()}, "port": {u.Port()},
			"os": {"linux"}, "color": {"blue"}, "agent_token": {token}})
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("save machine: %d %s", resp.StatusCode, body)
		}
	}

	pin()
	save("")
	if pins() != 1 {
		t.Fatal("saving without a new token must keep the remembered certificate")
	}
	save("tok-Box")
	if pins() != 0 {
		t.Fatal("re-entering the token must forget the remembered certificate")
	}
}
