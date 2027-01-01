package main

// ntfy (ntfy.sh or a self-hosted server) is an optional extra place for a
// person's alerts. Each person picks their own server and topic, so they only
// hear about computers they have access to.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const ntfySchema = `
CREATE TABLE IF NOT EXISTS ntfy_links (
	user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	url TEXT NOT NULL,
	topic TEXT NOT NULL,
	token TEXT NOT NULL DEFAULT '',
	last_error TEXT NOT NULL DEFAULT ''
);`

const ntfyDefault = "https://ntfy.sh"

var ntfyTopic = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

type ntfyLink struct {
	URL, Topic, Token, LastError string
}

// ntfySend publishes one alert with ntfy's JSON API, which takes titles in
// any language. Priority runs from 1 to 5.
func (app *App) ntfySend(ctx context.Context, link ntfyLink, a alert) error {
	priority := 3
	if a.Kind == "offline" || a.Kind == "disk" {
		priority = 4
	}
	body := a.Body
	if body == "" {
		body = a.Title
	}
	msg := map[string]any{"topic": link.Topic, "title": a.Title, "message": body, "priority": priority}
	if base := app.emailBaseURL(); base != "" && a.URL != "" {
		msg["click"] = base + a.URL
	}
	raw, _ := json.Marshal(msg)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, link.URL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if link.Token != "" {
		req.Header.Set("Authorization", "Bearer "+link.Token)
	}
	resp, err := app.clientFor(req.Context()).Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("couldn't reach the ntfy server: %w", err)
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("the ntfy server refused: this topic needs a valid access token")
	case http.StatusTooManyRequests:
		return errors.New("the ntfy server says too many messages; try again later")
	}
	return fmt.Errorf("the ntfy server answered %d", resp.StatusCode)
}

func (app *App) ntfyLink(userID int64) (ntfyLink, bool) {
	var l ntfyLink
	var enc string
	if err := app.store.db.QueryRow(`SELECT url, topic, token, last_error FROM ntfy_links WHERE user_id = ?`, userID).Scan(&l.URL, &l.Topic, &enc, &l.LastError); err != nil {
		return l, false
	}
	if enc != "" {
		token, err := app.store.enc.DecryptString(enc)
		if err != nil {
			return l, false
		}
		l.Token = token
	}
	return l, true
}

func (app *App) deliverNtfy(userID int64, a alert) error {
	link, ok := app.ntfyLink(userID)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ctx = app.forUser(ctx, userID)
	err := app.ntfySend(ctx, link, a)
	msg := ""
	if err != nil {
		msg = clip(err.Error(), 200)
		log.Printf("ntfy: couldn't send to user #%d: %v", userID, err)
	}
	app.store.db.Exec(`UPDATE ntfy_links SET last_error = ? WHERE user_id = ?`, msg, userID)
	return err
}

// ntfyTries limits how often one person can make the hub send on request.
func (app *App) ntfyTries(w http.ResponseWriter, userID int64) bool {
	key := fmt.Sprintf("ntfy:%d", userID)
	if locked, secs := app.limiter.TooMany(key); locked {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": fmt.Sprintf("Too many tries. Wait %d seconds.", secs)})
		return false
	}
	app.limiter.Hit(key)
	return true
}

// apiNtfyConnect saves the choice only once a first message has gone through.
func (app *App) apiNtfyConnect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL   string `json:"url"`
		Topic string `json:"topic"`
		Token string `json:"token"`
	}
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"message": msg}) }
	if err := readJSON(r, &in); err != nil {
		fail(http.StatusBadRequest, "Bad request.")
		return
	}
	if strings.TrimSpace(in.URL) == "" {
		in.URL = ntfyDefault
	}
	base, ok := monitaAddress(in.URL) // the same rules for any server address
	if !ok {
		fail(http.StatusUnprocessableEntity, "Enter the ntfy server's address, starting with http:// or https://.")
		return
	}
	link := ntfyLink{URL: base, Topic: strings.TrimSpace(in.Topic), Token: strings.TrimSpace(in.Token)}
	if !ntfyTopic.MatchString(link.Topic) {
		fail(http.StatusUnprocessableEntity, "A topic is up to 64 letters, numbers, dashes or underscores.")
		return
	}
	u := userFrom(r)
	if !app.ntfyTries(w, u.ID) {
		return
	}
	if err := app.ntfySend(app.forUser(r.Context(), u.ID), link, alert{Kind: "test", Title: app.cfg.AppName + " is connected", Body: "Your alerts will show up here.", URL: "/notifications"}); err != nil {
		fail(http.StatusBadGateway, "Couldn't connect: "+err.Error()+".")
		return
	}
	enc := ""
	var err error
	if link.Token != "" {
		enc, err = app.store.enc.EncryptString(link.Token)
	}
	if err == nil {
		_, err = app.store.db.Exec(`INSERT INTO ntfy_links (user_id, url, topic, token) VALUES (?, ?, ?, ?)
			ON CONFLICT(user_id) DO UPDATE SET url = excluded.url, topic = excluded.topic, token = excluded.token, last_error = ''`,
			u.ID, link.URL, link.Topic, enc)
	}
	if err != nil {
		log.Printf("ntfy: %v", err)
		fail(http.StatusInternalServerError, "Couldn't save the connection.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (app *App) apiNtfyDisconnect(w http.ResponseWriter, r *http.Request) {
	app.store.db.Exec(`DELETE FROM ntfy_links WHERE user_id = ?`, userFrom(r).ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (app *App) apiNtfyTest(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if _, ok := app.ntfyLink(u.ID); !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "Connect ntfy first."})
		return
	}
	if !app.ntfyTries(w, u.ID) {
		return
	}
	if err := app.deliverNtfy(u.ID, alert{Kind: "test", Title: app.cfg.AppName + " test", Body: "ntfy is receiving your alerts.", URL: "/notifications"}); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"message": "Couldn't send it: " + err.Error() + "."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Sent. Check ntfy."})
}
