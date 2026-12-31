package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSetupCodeEnrollsAComputerAndCheckinFollowsIt(t *testing.T) {
	allowLoopbackAgents = true
	defer func() { allowLoopbackAgents = false }()
	h := newTestHub(t)
	uid := h.user("a@b.c", false)
	token := strings.Repeat("k", 64)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer agent.Close()
	u, _ := url.Parse(agent.URL)
	port, _ := strconv.Atoi(u.Port())

	code, err := h.app.setupCodeFor(uid)
	if err != nil || len(code) != 16 {
		t.Fatalf("code %q %v", code, err)
	}
	if again, _ := h.app.setupCodeFor(uid); again != code {
		t.Fatal("a second download should reuse the code")
	}

	post := func(path string, body any) int {
		raw := mustJSON(body)
		resp, err := http.Post(h.srv.URL+path, "application/json", strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	req := enrollRequest{Code: "wrongwrongwrong2", Name: "Office-PC", OS: "windows", Port: port, Token: token}
	if got := post("/agent/enroll", req); got != 403 {
		t.Fatalf("wrong code: %d", got)
	}
	req.Code = code
	if got := post("/agent/enroll", req); got != 200 {
		t.Fatalf("enroll: %d", got)
	}
	// Running it again updates the same entry.
	post("/agent/enroll", req)
	ms, _ := h.store.AccessibleMachines(uid, "name")
	if len(ms) != 1 || ms[0].Name != "Office-PC" || ms[0].Host != "127.0.0.1" || ms[0].Status != "online" || ms[0].Role != "full" {
		t.Fatalf("machines: %+v", ms)
	}

	// The router gave it a new address: the old one is dead.
	h.exec(`UPDATE machines SET host = '127.0.0.9', port = 1`)
	at := time.Now().Unix()
	ci := checkinRequest{Time: at, Port: port, Signature: "bad"}
	post("/agent/checkin", ci)
	if m, _ := h.store.Machine(ms[0].ID); m.Host != "127.0.0.9" {
		t.Fatal("an unsigned checkin moved the machine")
	}
	ci.Signature = checkinSignature(token, at, port, nil)
	post("/agent/checkin", ci)
	if m, _ := h.store.Machine(ms[0].ID); m.Host != "127.0.0.1" || m.Port != port {
		t.Fatalf("not followed: %s:%d", m.Host, m.Port)
	}
}

func TestAgentAddressesKeepsOnlyPrivateOnes(t *testing.T) {
	got := agentAddresses("8.8.8.8:5", []string{"192.168.1.4", "1.1.1.1", "100.100.1.2", "127.0.0.1", "nope", "192.168.1.4"})
	if strings.Join(got, " ") != "192.168.1.4 100.100.1.2" {
		t.Fatal(got)
	}
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestRemovingAMachineUninstallsItsAgentOnce(t *testing.T) {
	h := newTestHub(t)
	uid := h.user("a@b.c", false)
	uninstalls := 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/uninstall" {
			uninstalls++
			w.WriteHeader(http.StatusAccepted)
		}
		w.Write([]byte(`{"features":["uninstall"]}`))
	}))
	defer agent.Close()
	a, b := h.machine("one", agent, "windows"), h.machine("two", agent, "windows")
	h.grant(uid, a, "full")
	m, _ := h.store.Machine(a)
	// Listed twice at one address: the agent stays.
	if note := h.app.uninstallAgent(context.Background(), m); uninstalls != 0 || !strings.Contains(note, "uses it too") {
		t.Fatal(uninstalls, note)
	}
	h.exec(`DELETE FROM machines WHERE id = ?`, b)
	if note := h.app.uninstallAgent(context.Background(), m); uninstalls != 1 || !strings.Contains(note, "is uninstalling") {
		t.Fatal(uninstalls, note)
	}
	agent.Close()
	if note := h.app.uninstallAgent(context.Background(), m); !strings.Contains(note, "still installed") {
		t.Fatal(note)
	}
}
