package main

// Notifications built into the hub: every alert is kept per person (the bell
// in the top bar), pushed to the browsers and phones they've turned on, and
// emailed if they ask. People only hear about machines they have access to.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const notifySchema = `
CREATE TABLE IF NOT EXISTS notifications (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	title TEXT NOT NULL,
	body TEXT NOT NULL DEFAULT '',
	url TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	read_at INTEGER
);
CREATE INDEX IF NOT EXISTS notifications_user ON notifications (user_id, id);
CREATE TABLE IF NOT EXISTS push_subscriptions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	endpoint TEXT NOT NULL UNIQUE,
	p256dh TEXT NOT NULL,
	auth TEXT NOT NULL,
	device TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_ok_at INTEGER,
	last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS notify_prefs (
	user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	muted TEXT NOT NULL DEFAULT '',
	email INTEGER NOT NULL DEFAULT 0
);`

const (
	keepNotifications = 30 * 24 * time.Hour
	maxDevices        = 20
)

type notifyKind struct{ Key, Label string }

var notifyKinds = []notifyKind{
	{"offline", "A computer goes offline"},
	{"online", "A computer comes back online"},
	{"disk", "A computer is low on disk space"},
	{"sync", "A sync rule fails or finds a conflict"},
	{"transfer", "A transfer you started fails, or finishes after running a minute or more"},
	{"update", "A new LANHub is available (administrators)"},
}

type alert struct {
	Kind, Title, Body, URL string
}

type pushSub struct {
	ID                     int64
	Endpoint, P256dh, Auth string
	Device, LastError      string
	Created                time.Time
}

// ---- who hears about what ----

func (app *App) userIDs(query string, args ...any) []int64 {
	rows, err := app.store.db.Query(query, args...)
	if err != nil {
		log.Printf("notifications: %v", err)
		return nil
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func (app *App) notifyMachine(machineID int64, a alert) {
	app.notifyUsers(app.userIDs(`SELECT user_id FROM machine_user WHERE machine_id = ?`, machineID), a)
}

func (app *App) notifyAdmins(a alert) {
	app.notifyUsers(app.userIDs(`SELECT id FROM users WHERE is_admin = 1 AND invite_token IS NULL`), a)
}

// notifyUsers records the alert for each person, then sends it out in the
// background so a slow push service never holds up the health checks.
func (app *App) notifyUsers(ids []int64, a alert) {
	a.Body = clip(a.Body, 400)
	for _, id := range ids {
		if _, err := app.store.db.Exec(`INSERT INTO notifications (user_id, kind, title, body, url, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			id, a.Kind, a.Title, a.Body, a.URL, time.Now().Unix()); err != nil {
			log.Printf("notifications: %v", err)
			continue
		}
		muted, email := app.notifyPrefs(id)
		if slices.Contains(muted, a.Kind) {
			continue
		}
		app.sending.Add(1)
		go func() {
			defer app.sending.Done()
			app.pushToUser(id, a)
			app.deliverMonita(id, a)
			app.deliverNtfy(id, a)
			// The updater already emails administrators about new versions.
			if email && a.Kind != "update" {
				app.emailAlert(id, a)
			}
		}()
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func (app *App) notifyPrefs(userID int64) (muted []string, email bool) {
	var list string
	if err := app.store.db.QueryRow(`SELECT muted, email FROM notify_prefs WHERE user_id = ?`, userID).Scan(&list, &email); err != nil {
		return nil, false
	}
	return strings.Split(list, ","), email
}

func (app *App) subscriptions(userID int64) []pushSub {
	rows, err := app.store.db.Query(`SELECT id, endpoint, p256dh, auth, device, last_error, created_at FROM push_subscriptions WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []pushSub
	for rows.Next() {
		var s pushSub
		var created int64
		if rows.Scan(&s.ID, &s.Endpoint, &s.P256dh, &s.Auth, &s.Device, &s.LastError, &created) == nil {
			s.Created = time.Unix(created, 0)
			out = append(out, s)
		}
	}
	return out
}

// pushToUser returns how many of the person's devices took the message.
func (app *App) pushToUser(userID int64, a alert) (sent int, lastErr error) {
	urgency := "normal"
	if a.Kind == "offline" || a.Kind == "disk" {
		urgency = "high"
	}
	payload, _ := json.Marshal(map[string]string{"title": a.Title, "body": a.Body, "url": a.URL})
	for _, sub := range app.subscriptions(userID) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := app.sendPush(ctx, sub, payload, urgency)
		cancel()
		switch {
		case err == nil:
			sent++
			app.store.db.Exec(`UPDATE push_subscriptions SET last_ok_at = ?, last_error = '' WHERE id = ?`, time.Now().Unix(), sub.ID)
		case errors.Is(err, errSubscriptionGone):
			app.store.db.Exec(`DELETE FROM push_subscriptions WHERE id = ?`, sub.ID)
			lastErr = err
		default:
			// The push address is a secret of sorts; keep it out of the log.
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			log.Printf("notifications: push to device #%d failed: %v", sub.ID, err)
			app.store.db.Exec(`UPDATE push_subscriptions SET last_error = ? WHERE id = ?`, clip(err.Error(), 200), sub.ID)
			lastErr = err
		}
	}
	return sent, lastErr
}

func (app *App) emailAlert(userID int64, a alert) {
	u, err := app.store.UserByID(userID)
	if err != nil || !app.mailer.Configured() {
		return
	}
	text := a.Title + "\n"
	if a.Body != "" {
		text += "\n" + a.Body + "\n"
	}
	if base := app.emailBaseURL(); base != "" {
		text += "\n" + base + a.URL + "\n\nChange what LANHub sends you: " + base + "/notifications\n"
	}
	if err := app.mailer.Send(u.Email, "LANHub: "+a.Title, text); err != nil {
		log.Printf("notifications: couldn't email %s: %v", u.Email, err)
	}
}

// notifyTransfer tells whoever started a transfer how it ended. Quick ones
// that worked are already on screen, so only slow ones are announced.
func (app *App) notifyTransfer(id int64, cancelled bool) {
	var user sql.NullInt64
	var status, src, dst, srcPath string
	var errText, started sql.NullString
	err := app.store.db.QueryRow(`SELECT t.user_id, t.status, t.error, t.started_at, t.source_path, s.name, d.name
		FROM relay_transfers t JOIN machines s ON s.id = t.source_machine_id JOIN machines d ON d.id = t.destination_machine_id
		WHERE t.id = ?`, id).Scan(&user, &status, &errText, &started, &srcPath, &src, &dst)
	if err != nil || !user.Valid || cancelled {
		return
	}
	name := srcPath
	if i := strings.LastIndexAny(strings.TrimRight(srcPath, `/\`), `/\`); i >= 0 {
		name = strings.TrimRight(srcPath, `/\`)[i+1:]
	}
	a := alert{Kind: "transfer", URL: "/explorer", Title: "Transfer finished: " + name, Body: src + " → " + dst}
	switch status {
	case "error":
		a.Title, a.Body = "Transfer failed: "+name, src+" → "+dst+": "+errText.String
	case "done":
		t := parseDBTime(started)
		if t == nil || time.Since(*t) < time.Minute {
			return
		}
	default:
		return
	}
	app.notifyUsers([]int64{user.Int64}, a)
}

func (app *App) pruneNotifications() {
	app.store.db.Exec(`DELETE FROM notifications WHERE created_at < ?`, time.Now().Add(-keepNotifications).Unix())
}

// ---- pages and API ----

type notification struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
	Ago   string `json:"ago"`
	Read  bool   `json:"read"`
}

func (app *App) recentNotifications(userID int64, limit int) []notification {
	out := []notification{}
	rows, err := app.store.db.Query(`SELECT id, title, body, url, created_at, read_at IS NOT NULL FROM notifications
		WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n notification
		var created int64
		if rows.Scan(&n.ID, &n.Title, &n.Body, &n.URL, &created, &n.Read) == nil {
			t := time.Unix(created, 0)
			n.Ago = ago(&t)
			out = append(out, n)
		}
	}
	return out
}

func (app *App) apiNotifications(w http.ResponseWriter, r *http.Request) {
	id := userFrom(r).ID
	var unread int
	app.store.db.QueryRow(`SELECT count(*) FROM notifications WHERE user_id = ? AND read_at IS NULL`, id).Scan(&unread)
	writeJSON(w, http.StatusOK, map[string]any{"unread": unread, "items": app.recentNotifications(id, 10)})
}

// apiNotificationsRead marks one (id) or everything up to what the person
// has seen (up_to) as read.
func (app *App) apiNotificationsRead(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   int64 `json:"id"`
		UpTo int64 `json:"up_to"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Bad request."})
		return
	}
	app.store.db.Exec(`UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at IS NULL AND (id = ? OR id <= ?)`,
		time.Now().Unix(), userFrom(r).ID, in.ID, in.UpTo)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type notificationsData struct {
	Items   []notification
	Devices []pushSub
	Kinds   []notifyKind
	Muted   map[string]bool
	Email   bool
	CanMail bool
	Monita  *monitaLink // nil until connected
	Ntfy    *ntfyLink
}

func (app *App) notificationsPage(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	muted, email := app.notifyPrefs(u.ID)
	d := notificationsData{Items: app.recentNotifications(u.ID, 100), Devices: app.subscriptions(u.ID), Muted: map[string]bool{},
		Email: email, CanMail: app.mailer.Configured()}
	for _, k := range notifyKinds {
		if k.Key == "update" && !u.IsAdmin {
			continue
		}
		d.Kinds = append(d.Kinds, k)
	}
	for _, m := range muted {
		d.Muted[m] = true
	}
	if l, ok := app.monitaLink(u.ID); ok {
		l.Token = "" // never needed by the page
		d.Monita = &l
	}
	if l, ok := app.ntfyLink(u.ID); ok {
		l.Token = ""
		d.Ntfy = &l
	}
	app.render(w, r, http.StatusOK, "notifications", "Notifications", d)
}

func (app *App) saveNotifyPrefs(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	r.ParseForm()
	var muted []string
	for _, k := range notifyKinds {
		// A box that wasn't offered (updates, for non-admins) stays on.
		if !slices.Contains(r.PostForm["kind"], k.Key) && (k.Key != "update" || u.IsAdmin) {
			muted = append(muted, k.Key)
		}
	}
	app.store.db.Exec(`INSERT INTO notify_prefs (user_id, muted, email) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET muted = excluded.muted, email = excluded.email`,
		u.ID, strings.Join(muted, ","), r.PostFormValue("email") == "1")
	sessionFrom(r).Flash("Notification choices saved.")
	http.Redirect(w, r, "/notifications", http.StatusSeeOther)
}

func (app *App) apiPushKey(w http.ResponseWriter, r *http.Request) {
	_, pub, err := app.vapidKey()
	if err != nil {
		log.Printf("notifications: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "Couldn't set up push notifications."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": b64url.EncodeToString(pub)})
}

func (app *App) apiPushSubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	bad := func(msg string) { writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": msg}) }
	if err := readJSON(r, &in); err != nil {
		bad("Bad request.")
		return
	}
	e, err := url.Parse(in.Endpoint)
	pub, err1 := decodeKey(in.Keys.P256dh)
	auth, err2 := decodeKey(in.Keys.Auth)
	if err != nil || e.Scheme != "https" || e.Host == "" || len(in.Endpoint) > 2000 || err1 != nil || len(pub) != 65 || err2 != nil || len(auth) != 16 {
		bad("This browser sent a subscription LANHub can't use.")
		return
	}
	u := userFrom(r)
	var others int
	app.store.db.QueryRow(`SELECT count(*) FROM push_subscriptions WHERE user_id = ? AND endpoint != ?`, u.ID, in.Endpoint).Scan(&others)
	if others >= maxDevices {
		bad("You already have " + strconv.Itoa(maxDevices) + " devices. Remove one first.")
		return
	}
	// A shared browser belongs to whoever turned notifications on last.
	if _, err := app.store.db.Exec(`INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, device, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id = excluded.user_id, p256dh = excluded.p256dh, auth = excluded.auth, last_error = ''`,
		u.ID, in.Endpoint, in.Keys.P256dh, in.Keys.Auth, deviceName(r.UserAgent()), time.Now().Unix()); err != nil {
		log.Printf("notifications: %v", err)
		bad("Couldn't save this device.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (app *App) apiPushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
		ID       int64  `json:"id"`
	}
	if err := readJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Bad request."})
		return
	}
	app.store.db.Exec(`DELETE FROM push_subscriptions WHERE user_id = ? AND (endpoint = ? OR id = ?)`, userFrom(r).ID, in.Endpoint, in.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (app *App) apiPushTest(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	key := fmt.Sprintf("push-test:%d", u.ID)
	if locked, secs := app.limiter.TooMany(key); locked {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": fmt.Sprintf("Wait %d seconds before sending more tests.", secs)})
		return
	}
	app.limiter.Hit(key)
	sent, err := app.pushToUser(u.ID, alert{Kind: "test", Title: "LANHub test", Body: "Notifications are working on this device.", URL: "/notifications"})
	switch {
	case sent > 0:
		writeJSON(w, http.StatusOK, map[string]string{"message": fmt.Sprintf("Sent to %d device(s).", sent)})
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]string{"message": "Couldn't send it: " + err.Error()})
	default:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "No devices are turned on yet."})
	}
}

// deviceName turns a user agent into something a person recognises.
func deviceName(ua string) string {
	pick := func(pairs ...string) string {
		for i := 0; i+1 < len(pairs); i += 2 {
			if strings.Contains(ua, pairs[i]) {
				return pairs[i+1]
			}
		}
		return ""
	}
	browser := pick("Edg", "Edge", "OPR", "Opera", "SamsungBrowser", "Samsung Internet", "Firefox", "Firefox", "Chrome", "Chrome", "CriOS", "Chrome", "Safari", "Safari")
	system := pick("iPhone", "iPhone", "iPad", "iPad", "Android", "Android", "Windows", "Windows", "Mac OS", "Mac", "Linux", "Linux")
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser+system != "":
		return browser + system
	}
	return "Browser"
}

func (app *App) notifyRoutes(mux *http.ServeMux, auth func(handler) http.Handler) {
	mux.Handle("GET /notifications", auth(app.notificationsPage))
	mux.Handle("POST /notifications", auth(app.saveNotifyPrefs))
	mux.Handle("GET /api/notifications", auth(app.apiNotifications))
	mux.Handle("POST /api/notifications/read", auth(app.apiNotificationsRead))
	mux.Handle("GET /api/push/key", auth(app.apiPushKey))
	mux.Handle("POST /api/push/subscribe", auth(app.apiPushSubscribe))
	mux.Handle("POST /api/push/unsubscribe", auth(app.apiPushUnsubscribe))
	mux.Handle("POST /api/push/test", auth(app.apiPushTest))
	mux.Handle("POST /api/monita/connect", auth(app.apiMonitaConnect))
	mux.Handle("POST /api/monita/disconnect", auth(app.apiMonitaDisconnect))
	mux.Handle("POST /api/monita/test", auth(app.apiMonitaTest))
	mux.Handle("POST /api/ntfy/connect", auth(app.apiNtfyConnect))
	mux.Handle("POST /api/ntfy/disconnect", auth(app.apiNtfyDisconnect))
	mux.Handle("POST /api/ntfy/test", auth(app.apiNtfyTest))
}
