package main

// Small security pieces: cookies over HTTPS, the code that protects first-time
// setup, and what people who aren't administrators may point the hub at.

import (
	"context"
	"crypto/subtle"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// overHTTPS says the browser's own connection is encrypted: to the hub, or to
// a reverse proxy in front of it that says so. Trusting the header only ever
// makes the sender's own cookie stricter.
func overHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// ---- first-time setup ----

const setupCodeFile = "setup-code"

// makeSetupCode protects a new hub from whoever reaches it first: creating the
// first account takes a code that only someone with the server can read. It is
// in the log and in a file beside the database, and stays the same across
// restarts until the account exists.
func (app *App) makeSetupCode() {
	file := ""
	if app.cfg.DBPath != "" {
		file = filepath.Join(filepath.Dir(app.cfg.DBPath), setupCodeFile)
	}
	if app.store.UserCount() > 0 {
		os.Remove(file)
		return
	}
	if raw, err := os.ReadFile(file); err == nil && len(strings.TrimSpace(string(raw))) >= 10 {
		app.setupCode = strings.TrimSpace(string(raw))
	} else {
		app.setupCode = randomFrom("ABCDEFGHJKLMNPQRSTUVWXYZ23456789", 12)
		if err := os.WriteFile(file, []byte(app.setupCode+"\n"), 0o600); err != nil && file != "" {
			log.Printf("couldn't save the setup code: %v", err)
		}
	}
	log.Printf("FIRST-TIME SETUP: open LANHub in a browser and enter this setup code: %s", app.setupCode)
}

func (app *App) setupCodeMatches(given string) bool {
	given = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(given))
	return app.setupCode != "" && subtle.ConstantTimeCompare([]byte(given), []byte(app.setupCode)) == 1
}

// createFirstAdmin inserts the first account only if there is still none, in
// one statement, so two requests at once can't both win. ok is false for the
// loser.
func (app *App) createFirstAdmin(name, email, passwordHash string) (id int64, ok bool, err error) {
	res, err := app.store.db.Exec(`INSERT INTO users (name, email, password, is_admin, email_verified_at, created_at, updated_at)
		SELECT ?, ?, ?, 1, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users)`, name, email, passwordHash, nowDB(), nowDB(), nowDB())
	if err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, false, nil
	}
	os.Remove(filepath.Join(filepath.Dir(app.cfg.DBPath), setupCodeFile))
	id, err = res.LastInsertId()
	return id, true, err
}

// ---- where ordinary users may point the hub ----

func privateAllowedForUsers() bool {
	return strings.EqualFold(os.Getenv("LANHUB_ALLOW_USER_PRIVATE"), "true")
}

// internalOnly are addresses that only mean something to the hub itself.
func internalOnly(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsMulticast()
}

// computerAddressAllowed refuses an address that leads back into the hub's own
// server, for anyone but an administrator.
func computerAddressAllowed(ctx context.Context, u *User, host string) bool {
	if u.IsAdmin || allowLoopbackAgents {
		return true
	}
	var ips []net.IP
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		ips = []net.IP{ip}
	} else {
		if u, err := url.Parse("http://" + host); err != nil || u.Hostname() != host {
			return false
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ips, _ = net.DefaultResolver.LookupIP(ctx, "ip", host)
	}
	for _, ip := range ips {
		if internalOnly(ip) {
			return false
		}
	}
	return !strings.EqualFold(host, "localhost")
}

type localOKKey struct{}

// forUser marks a request the hub makes on someone's behalf with whether it
// may reach the local network. Unmarked requests may not.
func (app *App) forUser(ctx context.Context, userID int64) context.Context {
	u, err := app.store.UserByID(userID)
	return context.WithValue(ctx, localOKKey{}, err == nil && (u.IsAdmin || privateAllowedForUsers()))
}

// clientFor is the client for a person's own Monita or ntfy server.
func (app *App) clientFor(ctx context.Context) *http.Client {
	if ok, _ := ctx.Value(localOKKey{}).(bool); ok || allowLoopbackAgents {
		return app.selfHosted
	}
	return app.publicOnly
}
