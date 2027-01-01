package main

// Monita (by Gigabyte Grove) is a self-hosted notification platform. Each
// person can connect their own instance, and their LANHub alerts are posted
// to a channel there as well. LANHub keeps only that channel's token: a
// username and password, if used to connect, are used once and forgotten.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const monitaSchema = `
CREATE TABLE IF NOT EXISTS monita_links (
	user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	url TEXT NOT NULL,
	token TEXT NOT NULL,
	channel TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_error TEXT NOT NULL DEFAULT ''
);`

const monitaCookie = "monita-client-token"

type monitaLink struct {
	URL, Token, Channel, LastError string
}

// newSelfHostedClient allows addresses on the local network, where Monita and
// ntfy often run, but not link-local ones (cloud metadata services live there). It
// never follows redirects, which would carry the token somewhere else.
func newSelfHostedClient(publicOnly bool) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() || publicOnly && (ip.IsPrivate() || ip.IsLoopback() || cgnat.Contains(ip)) {
			return fmt.Errorf("%s isn't an address a server can be at", host)
		}
		return nil
	}}
	// Through a proxy only the proxy's address would be checked.
	proxy := http.ProxyFromEnvironment
	if publicOnly {
		proxy = nil
	}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{Proxy: proxy, DialContext: dialer.DialContext, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// monitaAddress tidies what the person typed, keeping any path a reverse
// proxy serves Monita under.
func monitaAddress(s string) (string, bool) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(s) > 500 {
		return "", false
	}
	return s, true
}

var errMonitaMFA = errors.New("enter the code from your authenticator app")

type monitaStatus int

func (s monitaStatus) Error() string {
	switch int(s) {
	case 401:
		return "Monita didn't accept that sign-in or token"
	case 403:
		return "Monita refused: that account isn't allowed to do this"
	case 404:
		return "no Monita found at that address"
	case 301, 302, 307, 308:
		return "that address redirects elsewhere; use the final address (often https)"
	}
	return fmt.Sprintf("Monita answered %d", int(s))
}

// monitaCall sends one JSON request; out may be nil.
func (app *App) monitaCall(ctx context.Context, method, address string, header http.Header, in, out any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := app.clientFor(req.Context()).Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("couldn't reach Monita: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp, monitaStatus(resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
			return resp, errors.New("that address didn't answer like Monita")
		}
	}
	return resp, nil
}

// monitaSignIn signs in, makes a channel for LANHub, and signs out again.
// Only the channel's own token, which can do nothing but post, is returned.
func (app *App) monitaSignIn(ctx context.Context, base, user, password, code string) (token, channel string, err error) {
	login, _ := http.NewRequest(http.MethodPost, base, nil)
	login.SetBasicAuth(user, password)
	if code != "" {
		login.Header.Set("X-Monita-MFA-Code", code)
	}
	resp, err := app.monitaCall(ctx, http.MethodPost, base+"/auth/local/login", login.Header, map[string]string{"name": app.cfg.AppName}, nil)
	if resp != nil && resp.StatusCode == http.StatusPreconditionRequired {
		return "", "", errMonitaMFA
	}
	if err != nil {
		return "", "", err
	}
	var session string
	for _, c := range resp.Cookies() {
		if c.Name == monitaCookie {
			session = c.Value
		}
	}
	if session == "" {
		return "", "", errors.New("that address didn't answer like Monita")
	}
	auth := http.Header{"Authorization": {"Bearer " + session}}
	defer func() {
		if _, err := app.monitaCall(ctx, http.MethodPost, base+"/auth/logout", auth, nil, nil); err != nil {
			log.Printf("monita: couldn't sign out after connecting: %v", err)
		}
	}()
	var made struct{ Token, Name string }
	_, err = app.monitaCall(ctx, http.MethodPost, base+"/application", auth, map[string]any{
		"name": app.cfg.AppName, "description": "Alerts from " + app.cfg.AppName,
		"channelType": "notification", "defaultPriority": 4, "retentionDays": 30,
	}, &made)
	if err == nil && made.Token == "" {
		err = errors.New("Monita didn't return a channel token")
	}
	return made.Token, made.Name, err
}

func monitaHeader(token string) http.Header { return http.Header{"X-Monita-Key": {token}} }

// monitaSend posts one alert. Priority 8 and up shows as critical in Monita,
// 4 to 7 as a warning.
func (app *App) monitaSend(ctx context.Context, link monitaLink, a alert) error {
	priority := 2
	switch {
	case a.Kind == "offline" || a.Kind == "disk":
		priority = 8
	case a.Kind == "sync" || (a.Kind == "transfer" && strings.HasPrefix(a.Title, "Transfer failed")):
		priority = 5
	}
	body := a.Body
	if body == "" {
		body = a.Title // Monita requires a message
	}
	msg := map[string]any{"title": a.Title, "message": body, "priority": priority}
	if base := app.emailBaseURL(); base != "" && a.URL != "" {
		msg["extras"] = map[string]any{"client::notification": map[string]any{"click": map[string]string{"url": base + a.URL}}}
	}
	_, err := app.monitaCall(ctx, http.MethodPost, link.URL+"/message", monitaHeader(link.Token), msg, nil)
	return err
}

func (app *App) monitaLink(userID int64) (monitaLink, bool) {
	var l monitaLink
	var enc string
	if err := app.store.db.QueryRow(`SELECT url, token, channel, last_error FROM monita_links WHERE user_id = ?`, userID).Scan(&l.URL, &enc, &l.Channel, &l.LastError); err != nil {
		return l, false
	}
	token, err := app.store.enc.DecryptString(enc)
	if err != nil {
		return l, false
	}
	l.Token = token
	return l, true
}

// deliverMonita posts an alert if the person has connected Monita, and keeps
// the outcome to show on their Notifications page.
func (app *App) deliverMonita(userID int64, a alert) error {
	link, ok := app.monitaLink(userID)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ctx = app.forUser(ctx, userID)
	err := app.monitaSend(ctx, link, a)
	msg := ""
	if err != nil {
		msg = clip(err.Error(), 200)
		log.Printf("monita: couldn't send to user #%d: %v", userID, err)
	}
	app.store.db.Exec(`UPDATE monita_links SET last_error = ? WHERE user_id = ?`, msg, userID)
	return err
}

func (app *App) apiMonitaConnect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
		Token    string `json:"token"`
	}
	fail := func(status int, msg string) { writeJSON(w, status, map[string]any{"message": msg}) }
	if err := readJSON(r, &in); err != nil {
		fail(http.StatusBadRequest, "Bad request.")
		return
	}
	base, ok := monitaAddress(in.URL)
	if !ok {
		fail(http.StatusUnprocessableEntity, "Enter Monita's address, starting with http:// or https://.")
		return
	}
	in.Username, in.Token = strings.TrimSpace(in.Username), strings.TrimSpace(in.Token)
	if in.Token == "" && (in.Username == "" || in.Password == "") {
		fail(http.StatusUnprocessableEntity, "Enter your Monita username and password, or a channel token.")
		return
	}
	u := userFrom(r)
	r = r.WithContext(app.forUser(r.Context(), u.ID))
	// So the hub can't be used to guess passwords.
	key := fmt.Sprintf("monita:%d", u.ID)
	if locked, secs := app.limiter.TooMany(key); locked {
		fail(http.StatusTooManyRequests, fmt.Sprintf("Too many tries. Wait %d seconds.", secs))
		return
	}
	app.limiter.Hit(key)

	var token, channel string
	var err error
	if in.Token != "" {
		var current struct{ Name string }
		token = in.Token
		_, err = app.monitaCall(r.Context(), http.MethodGet, base+"/application/current", monitaHeader(token), nil, &current)
		channel = current.Name
	} else {
		token, channel, err = app.monitaSignIn(r.Context(), base, in.Username, in.Password, strings.TrimSpace(in.Code))
	}
	if errors.Is(err, errMonitaMFA) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"message": "Enter the code from your authenticator app, then connect again.", "mfa": true})
		return
	}
	if err != nil {
		fail(http.StatusBadGateway, "Couldn't connect: "+err.Error()+".")
		return
	}
	app.limiter.Clear(key)
	enc, err := app.store.enc.EncryptString(token)
	if err == nil {
		_, err = app.store.db.Exec(`INSERT INTO monita_links (user_id, url, token, channel, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET url = excluded.url, token = excluded.token, channel = excluded.channel, last_error = ''`,
			u.ID, base, enc, clip(channel, 100), time.Now().Unix())
	}
	if err != nil {
		log.Printf("monita: %v", err)
		fail(http.StatusInternalServerError, "Couldn't save the connection.")
		return
	}
	app.deliverMonita(u.ID, alert{Kind: "test", Title: app.cfg.AppName + " is connected", Body: "Your alerts will show up here.", URL: "/notifications"})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (app *App) apiMonitaDisconnect(w http.ResponseWriter, r *http.Request) {
	app.store.db.Exec(`DELETE FROM monita_links WHERE user_id = ?`, userFrom(r).ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (app *App) apiMonitaTest(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	key := fmt.Sprintf("monita-test:%d", u.ID)
	if locked, secs := app.limiter.TooMany(key); locked {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": fmt.Sprintf("Wait %d seconds before sending more tests.", secs)})
		return
	}
	app.limiter.Hit(key)
	if _, ok := app.monitaLink(u.ID); !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Connect Monita first."})
		return
	}
	if err := app.deliverMonita(u.ID, alert{Kind: "test", Title: app.cfg.AppName + " test", Body: "Monita is receiving your alerts.", URL: "/notifications"}); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"message": "Couldn't send it: " + err.Error() + "."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Sent. Check Monita."})
}
