package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Background jobs, ported from the PHP hub's scheduler. Only started when
// LANHUB_SCHEDULER=true: test containers run with them off so a copy of the
// data never sends alerts or runs sync rules against real machines.

func (app *App) startScheduler(ctx context.Context) {
	go every(ctx, time.Minute, app.checkHealth)
	go every(ctx, 15*time.Minute, app.checkDiskSpace)
	go every(ctx, time.Minute, app.runSyncRules)
	log.Printf("scheduler on: health every 1m, disk every 15m, sync rules every 1m")
}

func every(ctx context.Context, d time.Duration, fn func(context.Context)) {
	var running sync.Mutex // withoutOverlapping()
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if running.TryLock() {
				go func() {
					defer running.Unlock()
					fn(ctx)
				}()
			}
		}
	}
}

// checkHealth: online/offline status for every machine, alerting only on a
// change (CheckMachineHealth).
func (app *App) checkHealth(ctx context.Context) {
	machines, _ := app.store.AllMachines()
	forEachMachine(machines, func(m *Machine) {
		wasOnline := m.Status == "online"
		ag, err := app.store.Agent(m)
		if err == nil {
			_, err = ag.Health(ctx)
		}
		app.store.SetMachineStatus(m.ID, err == nil)
		switch {
		case err == nil && !wasOnline:
			// A machine seen for the first time hasn't "come back".
			if m.Status == "offline" {
				app.notifyMachine(m.ID, alert{Kind: "online", Title: m.Name + " is back online", URL: "/dashboard"})
			}
		case err != nil && wasOnline:
			log.Printf("machine %s went offline: %v", m.Name, err)
			app.notifyMachine(m.ID, alert{Kind: "offline", Title: m.Name + " went offline", Body: err.Error(), URL: "/dashboard"})
		}
	})
}

const lowSpacePercent = 10.0

// checkDiskSpace records a reading per machine and alerts once when free
// space drops under 10% (CheckDiskSpace). Keeps 30 days of readings.
func (app *App) checkDiskSpace(ctx context.Context) {
	machines, _ := app.store.AllMachines()
	forEachMachine(machines, func(m *Machine) {
		ag, err := app.store.Agent(m)
		if err != nil {
			return
		}
		drives, err := ag.Drives(ctx)
		if err != nil {
			return
		}
		var free, total int64
		for _, d := range drives {
			free += d.Free
			total += d.Total
		}
		if total <= 0 {
			return
		}
		app.store.db.Exec(`INSERT INTO disk_readings (machine_id, free_bytes, total_bytes, recorded_at) VALUES (?, ?, ?, ?)`, m.ID, free, total, nowDB())
		pct := float64(free) / float64(total) * 100
		if pct < lowSpacePercent {
			if m.LowSpaceAt == nil {
				app.store.db.Exec(`UPDATE machines SET low_space_alerted_at = ? WHERE id = ?`, nowDB(), m.ID)
				app.notifyMachine(m.ID, alert{Kind: "disk", Title: m.Name + " is low on disk space", Body: fmt.Sprintf("%.1f%% free.", pct), URL: "/dashboard"})
			}
		} else if m.LowSpaceAt != nil {
			app.store.db.Exec(`UPDATE machines SET low_space_alerted_at = NULL WHERE id = ?`, m.ID)
		}
	})
	app.store.db.Exec(`DELETE FROM disk_readings WHERE recorded_at < ?`, time.Now().UTC().Add(-30*24*time.Hour).Format(dbTime))
	app.pruneSessions()
	app.pruneNotifications()
}

// ---- sync rules (RunSyncRules) ----

type fileInfo struct {
	Relative, Path, Modified string
	Size                     *int64
}

// A sync copies each file under a name starting with this, and gives it the
// real name only once all of it is there.
const syncPartialPrefix = ".lanhub-sync-"

// More files than this and a rule refuses to run, since it couldn't know what
// is missing from a list that was cut short.
var maxSyncFiles = 100_000

// listFilesRecursive walks a tree with /api/list, breadth first, with relative
// paths normalised to "/" (AgentClient). The list is complete or it is an
// error: a mirror deletes what isn't in it.
func listFilesRecursive(ctx context.Context, ag *AgentClient, root, sep string) (map[string]fileInfo, error) {
	out := map[string]fileInfo{}
	queue := []string{root}
	prefix := strings.TrimRight(root, sep)
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		entries, err := ag.List(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("couldn't read %s: %w", dir, err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, syncPartialPrefix) {
				continue
			}
			if e.Type == "dir" {
				queue = append(queue, e.Path)
				continue
			}
			rel := strings.TrimLeft(strings.TrimPrefix(e.Path, prefix), sep)
			rel = strings.ReplaceAll(rel, sep, "/")
			out[rel] = fileInfo{Relative: rel, Path: e.Path, Size: e.Size, Modified: e.Modified}
		}
		if len(out) > maxSyncFiles || len(queue) > maxSyncFiles {
			return nil, fmt.Errorf("%s holds more than %d files, too many for one rule; split it into rules for its folders", root, maxSyncFiles)
		}
	}
	return out, nil
}

func sameSize(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (app *App) runSyncRules(ctx context.Context) {
	rows, err := app.store.db.Query(`SELECT id, source_machine_id, destination_machine_id, source_path, destination_path, direction, interval_minutes, last_run_at,
		name, coalesce(last_error, ''), has_conflict, coalesce(created_by, 0)
		FROM sync_rules WHERE enabled = 1`)
	if err != nil {
		return
	}
	type rule struct {
		id, src, dst       int64
		srcPath, dstPath   string
		direction          string
		interval           int
		lastRun            *time.Time
		name, lastError    string
		hadConflict        bool
		owner              int64
	}
	var rules []rule
	for rows.Next() {
		var r rule
		var last nullStr
		if rows.Scan(&r.id, &r.src, &r.dst, &r.srcPath, &r.dstPath, &r.direction, &r.interval, &last, &r.name, &r.lastError, &r.hadConflict, &r.owner) == nil {
			r.lastRun = parseDBTime(last.NullString)
			rules = append(rules, r)
		}
	}
	rows.Close()
	for _, r := range rules {
		if r.lastRun != nil && time.Now().Before(r.lastRun.Add(time.Duration(r.interval)*time.Minute)) {
			continue
		}
		if !app.ruleStillAllowed(r.owner, r.src, r.dst) {
			const why = "Paused: the person who set this up no longer has access to both computers. Someone who does can save it again."
			app.store.db.Exec(`UPDATE sync_rules SET enabled = 0, last_error = ?, updated_at = ? WHERE id = ?`, why, nowDB(), r.id)
			log.Printf("sync rule #%d paused: its owner no longer has access", r.id)
			app.notifyMachine(r.dst, alert{Kind: "sync", Title: "Sync rule paused: " + r.name, Body: why, URL: "/sync-rules"})
			continue
		}
		conflict, err := app.runRule(ctx, r.src, r.dst, r.srcPath, r.dstPath, r.direction)
		if err != nil {
			log.Printf("sync rule #%d failed: %v", r.id, err)
			if r.lastError == "" {
				app.notifyMachine(r.dst, alert{Kind: "sync", Title: "Sync rule failed: " + r.name, Body: err.Error(), URL: "/sync-rules"})
			}
			app.store.db.Exec(`UPDATE sync_rules SET last_run_at = ?, last_error = ?, updated_at = ? WHERE id = ?`, nowDB(), err.Error(), nowDB(), r.id)
			continue
		}
		app.store.db.Exec(`UPDATE sync_rules SET last_run_at = ?, has_conflict = ?, last_error = NULL, updated_at = ? WHERE id = ?`, nowDB(), conflict, nowDB(), r.id)
		if conflict && !r.hadConflict {
			app.notifyMachine(r.dst, alert{Kind: "sync", Title: "Sync conflict: " + r.name,
				Body: "A file changed on the destination during the run, so it was left alone.", URL: "/sync-rules"})
		}
	}
}

// ruleStillAllowed checks, at each run, what was checked when the rule was
// saved: its owner can still read the source and change the destination.
func (app *App) ruleStillAllowed(owner, src, dst int64) bool {
	u, err := app.store.UserByID(owner)
	return err == nil && !u.IsPending() && app.store.CanAccess(owner, src, "read_only") && app.store.CanAccess(owner, dst, "full")
}

// runRule copies new or changed files; mirror rules also delete extras. A
// destination file that changed since this run listed it is never
// overwritten or deleted: that's a conflict instead.
func (app *App) runRule(ctx context.Context, srcID, dstID int64, srcPath, dstPath, direction string) (bool, error) {
	src, err := app.store.Machine(srcID)
	if err != nil {
		return false, err
	}
	dst, err := app.store.Machine(dstID)
	if err != nil {
		return false, err
	}
	sa, err := app.store.Agent(src)
	if err != nil {
		return false, err
	}
	da, err := app.store.Agent(dst)
	if err != nil {
		return false, err
	}
	sep := dst.Separator()
	srcFiles, err := listFilesRecursive(ctx, sa, srcPath, src.Separator())
	if err != nil {
		return false, fmt.Errorf("%s: %w", src.Name, err)
	}
	dstFiles, err := listFilesRecursive(ctx, da, dstPath, sep)
	if err != nil {
		// A destination that doesn't exist yet is simply empty.
		if _, rootErr := da.List(ctx, dstPath); agentStatus(rootErr) != http.StatusNotFound {
			return false, fmt.Errorf("%s: %w", dst.Name, err)
		}
		dstFiles = map[string]fileInfo{}
	}
	health, err := da.Health(ctx)
	if err != nil {
		return false, fmt.Errorf("%s: %w", dst.Name, err)
	}
	canReplace := health.Has("replace")

	// changed says the destination's file is no longer what this run listed.
	// If that can't be found out, it counts as changed.
	changed := func(path string, was fileInfo) (bool, error) {
		f, err := entryAt(ctx, da, path, sep)
		if err != nil {
			return true, err
		}
		return f != nil && (!sameSize(f.Size, was.Size) || f.Modified != was.Modified), nil
	}
	conflict := false
	for rel, sf := range srcFiles {
		target := strings.TrimRight(dstPath, sep) + sep + strings.ReplaceAll(rel, "/", sep)
		existing, has := dstFiles[rel]
		if has && sameSize(existing.Size, sf.Size) && existing.Modified == sf.Modified {
			continue
		}
		if has {
			if c, err := changed(target, existing); err != nil {
				return conflict, err
			} else if c {
				conflict = true
				continue
			}
		}
		dir, name := splitDir(target, sep)
		temp := strings.TrimRight(dir, sep) + sep + syncPartialPrefix + randomToken(6) + "-" + clip(name, 100)
		discard := func() { da.Delete(context.WithoutCancel(ctx), temp) }
		if src.ID == dst.ID {
			da.Mkdir(ctx, dir)
			err = sa.Copy(ctx, sf.Path, temp)
		} else {
			err = app.relays.RunSync(src, sf.Path, dst, temp)
			app.store.db.Exec(`UPDATE relay_transfers SET destination_path = ? WHERE destination_path = ?`, target, temp)
		}
		if err != nil {
			discard()
			return conflict, err
		}
		got, err := entryAt(ctx, da, temp, sep)
		if err != nil || got == nil || (sf.Size != nil && !sameSize(got.Size, sf.Size)) {
			discard()
			return conflict, fmt.Errorf("the copy of %s didn't arrive whole, so nothing was replaced", rel)
		}
		if has {
			// Looked at again: copying a big file takes a while.
			if c, err := changed(target, existing); err != nil || c {
				discard()
				if err != nil {
					return conflict, err
				}
				conflict = true
				continue
			}
		}
		switch {
		case has && canReplace:
			err = da.Replace(ctx, temp, target)
		case has: // an older agent: the new copy is already complete beside it
			if err = da.Delete(ctx, target); err == nil {
				if err = da.Rename(ctx, temp, name); err != nil {
					return conflict, fmt.Errorf("the new %s is on %s as %s, but couldn't be given its name: %w", rel, dst.Name, temp, err)
				}
			}
		default:
			err = da.Rename(ctx, temp, name)
		}
		if err != nil {
			discard()
			if agentStatus(err) == http.StatusConflict {
				conflict = true
				continue
			}
			return conflict, err
		}
	}
	if direction == "mirror" {
		// Windows treats Report and report as one file: never delete a name
		// that only differs that way from one just copied.
		fold := func(rel string) string {
			if dst.OS == "windows" {
				return strings.ToLower(rel)
			}
			return rel
		}
		keep := map[string]bool{}
		for rel := range srcFiles {
			keep[fold(rel)] = true
		}
		for rel, df := range dstFiles {
			if keep[fold(rel)] {
				continue
			}
			if c, err := changed(df.Path, df); err != nil {
				return conflict, err
			} else if c {
				conflict = true
				continue
			}
			if err := da.Delete(ctx, df.Path); err != nil {
				return conflict, err
			}
		}
	}
	return conflict, nil
}

// entryAt is the file at path, nil if there isn't one.
func entryAt(ctx context.Context, ag *AgentClient, path, sep string) (*Entry, error) {
	dir, name := splitDir(path, sep)
	list, err := ag.List(ctx, dir)
	if err != nil {
		if agentStatus(err) == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	for _, e := range list {
		if e.Name == name {
			return &e, nil
		}
	}
	return nil, nil
}
