package main

// Uninstalling from the hub: removing a computer there takes the agent off it.
// A running program can't delete itself, so a command prompt that outlives the
// service does it.

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func agentFeatures() []string {
	features := []string{"range", "fetch", "self-update", "trash", "zip", "index", "thumb", "scan", "replace", "pinned-fetch"}
	if canUninstall() {
		features = append(features, "uninstall")
	}
	return features
}

// POST /api/uninstall
func handleUninstall(w http.ResponseWriter, r *http.Request) {
	if !canUninstall() {
		writeError(w, 409, "this agent can't uninstall itself.")
		return
	}
	if err := startUninstall(); err != nil {
		writeError(w, 500, "couldn't start the uninstall: "+err.Error())
		return
	}
	writeJSON(w, 202, map[string]bool{"uninstalling": true})
}

type uninstallPlan struct {
	System  string // Windows' System32 folder
	Dir     string // the agent's folder
	Service string
	Rule    string // firewall rule name
	Wait    time.Duration
}

// script is one cmd.exe command line. It names what it deletes, and keeps
// trash.json while the recycle bins still hold something: reinstalling then
// finds those files again.
func (p uninstallPlan) script() (string, error) {
	entries, err := os.ReadDir(p.Dir)
	if err != nil {
		return "", err
	}
	tool := func(name string) string { return `"` + filepath.Join(p.System, name) + `"` }
	pause := func(d time.Duration) string {
		return tool("ping.exe") + " -n " + strconv.Itoa(int(d/time.Second)+1) + " 127.0.0.1 >nul"
	}
	steps := []string{
		pause(p.Wait), // lets the answer reach the hub first
		tool("sc.exe") + " stop " + p.Service,
		pause(p.Wait),
		tool("sc.exe") + " delete " + p.Service,
		tool("netsh.exe") + ` advfirewall firewall delete rule name="` + p.Rule + `"`,
	}
	for _, e := range entries {
		path := filepath.Join(p.Dir, e.Name())
		switch {
		case strings.EqualFold(e.Name(), "trash.json") && holdsItems(path):
		case e.IsDir():
			steps = append(steps, `rmdir /s /q "`+path+`"`)
		default:
			steps = append(steps, `del /f /q "`+path+`"`)
		}
	}
	// Only goes if nothing was kept.
	steps = append(steps, `rmdir "`+p.Dir+`"`)
	return strings.Join(steps, " & "), nil
}

func holdsItems(path string) bool {
	raw, err := os.ReadFile(path)
	s := strings.TrimSpace(string(raw))
	return err != nil || (s != "" && s != "null" && s != "[]")
}
