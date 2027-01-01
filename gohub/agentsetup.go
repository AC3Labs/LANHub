package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Adding a computer without typing anything.
//
// The hub hands the signed-in user the Windows agent itself, named
// LANHub-Setup-<hub address>-<setup code>.exe. Run on a computer, it installs
// the agent there and calls POST /agent/enroll with the code, and the
// computer appears in that user's machines. The name carries the two values,
// so the program's bytes are the same for everyone (and can be code-signed).
//
// Afterwards the agent calls POST /agent/checkin now and then, so a computer
// that gets a new address from its router is still found.

const (
	setupCodeLife = 7 * 24 * time.Hour
	// Below this much life left, a download makes a new code.
	setupCodeMin = 24 * time.Hour
)

var b32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

type setupCode struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
}

func setupCodeKey(userID int64) string { return "setup_code_" + strconv.FormatInt(userID, 10) }

func (app *App) setupCodeFor(userID int64) (string, error) {
	var c setupCode
	if json.Unmarshal([]byte(app.store.Setting(setupCodeKey(userID))), &c) == nil && time.Until(c.Expires) > setupCodeMin {
		return c.Code, nil
	}
	c = setupCode{Code: randomFrom("abcdefghijklmnopqrstuvwxyz234567", 16), Expires: time.Now().Add(setupCodeLife)}
	raw, _ := json.Marshal(c)
	return c.Code, app.setSetting(setupCodeKey(userID), string(raw))
}

// setupCodeUser is the user an unexpired setup code belongs to, or 0.
func (app *App) setupCodeUser(code string) int64 {
	users, err := app.store.Users()
	if err != nil || code == "" {
		return 0
	}
	for _, u := range users {
		var c setupCode
		if json.Unmarshal([]byte(app.store.Setting(setupCodeKey(u.ID))), &c) == nil && time.Now().Before(c.Expires) &&
			subtle.ConstantTimeCompare([]byte(c.Code), []byte(code)) == 1 {
			return u.ID
		}
	}
	return 0
}

// setupFileName must match setupNamePattern in the agent's setup.go.
func setupFileName(hubURL, code string) string {
	scheme, host, _ := strings.Cut(hubURL, "://")
	flag := "h"
	if scheme == "https" {
		flag = "s"
	}
	return "LANHub-Setup-" + b32.EncodeToString([]byte(flag+host)) + "-" + code + ".exe"
}

// GET /add-computer
func (app *App) addComputer(w http.ResponseWriter, r *http.Request) {
	machines, _ := app.store.AccessibleMachines(userFrom(r).ID, "name")
	ids := []int64{}
	for _, m := range machines {
		ids = append(ids, m.ID)
	}
	app.render(w, r, http.StatusOK, "addcomputer", "Add a computer", map[string]any{
		"Available": app.agentBuilds.find("windows", "amd64") != nil,
		"Known":     ids,
		// A computer can't reach the hub at "localhost".
		"Local": isLoopbackHost(r.Host),
	})
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// GET /add-computer/windows
func (app *App) addComputerDownload(w http.ResponseWriter, r *http.Request) {
	build := app.agentBuilds.find("windows", "amd64")
	hub, ok := hubURLFor(r)
	if build == nil || !ok {
		app.errorPage(w, r, http.StatusNotFound, "This hub can't make a Windows installer.")
		return
	}
	code, err := app.setupCodeFor(userFrom(r).ID)
	if err != nil {
		app.errorPage(w, r, 500, "Couldn't make the installer.")
		return
	}
	rc, err := app.agentBuilds.open(build)
	if err != nil {
		app.errorPage(w, r, 500, "This hub's agent build is missing.")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(build.Size, 10))
	w.Header().Set("Content-Disposition", `attachment; filename="`+setupFileName(hub, code)+`"`)
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, rc)
}

// ---- called by agents ----

var cgnat = net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)} // Tailscale

// allowLoopbackAgents lets tests run an "agent" on 127.0.0.1.
var allowLoopbackAgents = false

// agentAddresses keeps the addresses the hub is willing to call: private
// ones only, the one the request came from first.
func agentAddresses(remote string, listed []string) []string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		listed = append([]string{host}, listed...)
	}
	var out []string
	for _, a := range listed {
		ip := net.ParseIP(a)
		if ip == nil || !(ip.IsPrivate() || cgnat.Contains(ip) || (allowLoopbackAgents && ip.IsLoopback())) {
			continue
		}
		if s := ip.String(); !slices.Contains(out, s) && len(out) < 8 {
			out = append(out, s)
		}
	}
	return out
}

// reachableAgent returns the first address the agent answers on.
func (app *App) reachableAgent(ctx context.Context, token string, port int, useTLS bool, hosts []string) (string, bool) {
	for _, h := range hosts {
		ag := &AgentClient{m: &Machine{Host: h, Port: port, UseTLS: useTLS}, token: token}
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := ag.Health(c)
		cancel()
		if err == nil {
			return h, true
		}
	}
	return "", false
}

type enrollRequest struct {
	Code      string   `json:"code"`
	Name      string   `json:"name"`
	OS        string   `json:"os"`
	Port      int      `json:"port"`
	Token     string   `json:"token"`
	Addresses []string `json:"addresses"`
}

// POST /agent/enroll
func (app *App) agentEnroll(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"message": msg}) }
	var req enrollRequest
	if err := readJSON(r, &req); err != nil {
		fail(http.StatusBadRequest, "The hub didn't understand that request.")
		return
	}
	userID := app.setupCodeUser(req.Code)
	if userID == 0 {
		fail(http.StatusForbidden, "This installer has expired. Download a new one from LANHub.")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 100 || len(req.Token) < 32 || len(req.Token) > 255 || req.Port < 1 || req.Port > 65535 {
		fail(http.StatusBadRequest, "The hub didn't understand that request.")
		return
	}
	if req.OS != "windows" && req.OS != "linux" {
		req.OS = "other"
	}
	hosts := agentAddresses(r.RemoteAddr, req.Addresses)
	if len(hosts) == 0 {
		fail(http.StatusBadRequest, "This computer has no home-network address the hub can use.")
		return
	}

	// Running the installer again on a computer updates its entry.
	mine, _ := app.store.AccessibleMachines(userID, "name")
	existing := app.replacedBy(r.Context(), mine, req)
	if existing != nil && existing.UseTLS {
		fail(http.StatusConflict, existing.Name+" is set to use HTTPS, which this installer would turn off. Remove it on the Dashboard first, or update its settings there.")
		return
	}
	if existing == nil {
		req.Name = app.freeName(req.Name)
	}

	host, reachable := app.reachableAgent(r.Context(), req.Token, req.Port, false, hosts)
	if !reachable {
		host = hosts[0]
	}
	enc, err := app.store.enc.EncryptString(req.Token)
	if err != nil {
		fail(500, "The hub couldn't save this computer.")
		return
	}
	status := "unknown"
	if reachable {
		status = "online"
	}
	now := nowDB()
	if existing != nil {
		_, err = app.store.db.Exec(`UPDATE machines SET host=?, port=?, os=?, agent_token=?, use_tls=0, status=?, updated_at=? WHERE id=?`,
			host, req.Port, req.OS, enc, status, now, existing.ID)
		app.store.ForgetCertPin(existing.ID)
		req.Name = existing.Name
	} else {
		err = app.insertEnrolled(userID, req, host, enc, status)
	}
	if err != nil {
		log.Printf("enroll %q: %v", req.Name, err)
		fail(500, "The hub couldn't save this computer.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": req.Name, "reachable": reachable})
}

// replacedBy is the computer this installer run takes the place of, if any.
// Knowing its token proves it is the same one. A matching name alone counts
// only when the old agent no longer answers, as after a reinstall: a name is
// just a label, and two computers can have the same one.
func (app *App) replacedBy(ctx context.Context, mine []*Machine, req enrollRequest) *Machine {
	var named *Machine
	for _, m := range mine {
		if m.Role != "full" {
			continue
		}
		if tok, err := app.store.AgentToken(m); err == nil && tok == req.Token {
			return m
		}
		if strings.EqualFold(m.Name, req.Name) {
			named = m
		}
	}
	if named == nil || named.UseTLS {
		return nil
	}
	if ag, err := app.store.Agent(named); err == nil {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if _, err := ag.Health(ctx); err == nil {
			return nil
		}
	}
	return named
}

// freeName is name, or name (2), (3)... if another computer has it.
func (app *App) freeName(name string) string {
	all, _ := app.store.AllMachines()
	taken := map[string]bool{}
	for _, m := range all {
		taken[strings.ToLower(m.Name)] = true
	}
	free := name
	for i := 2; taken[strings.ToLower(free)]; i++ {
		free = fmt.Sprintf("%s (%d)", name, i)
	}
	return free
}

func (app *App) insertEnrolled(userID int64, req enrollRequest, host, encToken, status string) error {
	tx, err := app.store.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowDB()
	res, err := tx.Exec(`INSERT INTO machines (name, host, port, os, agent_token, color, use_tls, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, '#ac8544', 0, ?, ?, ?)`, req.Name, host, req.Port, req.OS, encToken, status, now, now)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO machine_user (machine_id, user_id, role, created_at, updated_at) VALUES (?, ?, 'full', ?, ?)`, id, userID, now, now); err != nil {
		return err
	}
	return tx.Commit()
}

type checkinRequest struct {
	Time      int64    `json:"time"`
	Port      int      `json:"port"`
	Addresses []string `json:"addresses"`
	Signature string   `json:"signature"`
}

// checkinSignature must match checkinSignature in the agent's setup.go. It
// proves the agent holds its token without sending it.
func checkinSignature(token string, at int64, port int, addresses []string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("lanhub-checkin\n" + strconv.FormatInt(at, 10) + "\n" + strconv.Itoa(port) + "\n" + strings.Join(addresses, ",")))
	return hex.EncodeToString(mac.Sum(nil))
}

// POST /agent/checkin
func (app *App) agentCheckin(w http.ResponseWriter, r *http.Request) {
	var req checkinRequest
	if readJSON(r, &req) != nil || req.Port < 1 || req.Port > 65535 || len(req.Addresses) > 16 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Generous, because a home computer's clock can be off.
	if d := time.Since(time.Unix(req.Time, 0)); d > 24*time.Hour || d < -24*time.Hour {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	machines, err := app.store.AllMachines()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	for _, m := range machines {
		token, err := app.store.AgentToken(m)
		if err != nil || !hmac.Equal([]byte(req.Signature), []byte(checkinSignature(token, req.Time, req.Port, req.Addresses))) {
			continue
		}
		// Only follow an IP address: a host name someone typed stays.
		if net.ParseIP(m.Host) == nil {
			break
		}
		if _, ok := app.reachableAgent(r.Context(), token, m.Port, m.UseTLS, []string{m.Host}); ok {
			break
		}
		if host, ok := app.reachableAgent(r.Context(), token, req.Port, m.UseTLS, agentAddresses(r.RemoteAddr, req.Addresses)); ok {
			app.store.db.Exec(`UPDATE machines SET host=?, port=?, updated_at=? WHERE id=?`, host, req.Port, nowDB(), m.ID)
			app.store.SetMachineStatus(m.ID, true)
			log.Printf("%s moved from %s to %s", m.Name, m.Host, host)
		}
		break
	}
	// The same answer whether or not the signature matched.
	w.WriteHeader(http.StatusNoContent)
}
