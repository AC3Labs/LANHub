package main

// Thumbnails, cancelling a transfer, disk usage and duplicate finding.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func (app *App) toolRoutes(mux *http.ServeMux, auth func(handler) http.Handler) {
	mux.Handle("GET /machines/{id}/thumb", auth(app.thumb))
	mux.Handle("POST /api/transfers/{id}/cancel", auth(app.apiCancelTransfer))
	mux.Handle("POST /api/machines/{id}/scans", auth(app.apiScanStart))
	mux.Handle("GET /api/machines/{id}/scans/{scan}", auth(app.apiScan))
	mux.Handle("POST /api/machines/{id}/scans/{scan}/cancel", auth(app.apiScanCancel))
	mux.Handle("POST /api/duplicates", auth(app.apiDupStart))
	mux.Handle("GET /api/duplicates/{id}", auth(app.apiDup))
	mux.Handle("POST /api/duplicates/{id}/cancel", auth(app.apiDupCancel))
}

// taken reports whether something is already at path on the machine.
func (app *App) taken(ctx context.Context, m *Machine, path string) bool {
	ag, err := app.store.Agent(m)
	if err != nil {
		return false
	}
	dir, name := splitDir(path, m.Separator())
	entries, err := ag.List(ctx, dir)
	if err != nil {
		return false // the transfer itself will report what's wrong
	}
	for _, e := range entries {
		if e.Name == name || (m.OS == "windows" && strings.EqualFold(e.Name, name)) {
			return true
		}
	}
	return false
}

// thumb passes on the agent's small picture. Agents before 1.6.0 have none,
// and the page then shows the picture itself.
func (app *App) thumb(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "read_only")
	if !ok {
		return
	}
	st, err := ag.open(r.Context(), "/api/thumb", url.Values{"path": {r.URL.Query().Get("path")}}, "")
	if err != nil {
		http.Error(w, "No thumbnail.", http.StatusNotFound)
		return
	}
	defer st.Close()
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400") // the address carries the file's date
	if cl := st.Resp.Header.Get("Content-Length"); cl != "" {
		h.Set("Content-Length", cl)
	}
	io.Copy(w, st)
}

func (app *App) apiCancelTransfer(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var src, dst int64
	if app.store.db.QueryRow(`SELECT source_machine_id, destination_machine_id FROM relay_transfers WHERE id = ?`, id).Scan(&src, &dst) != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "That transfer doesn't exist."})
		return
	}
	uid := userFrom(r).ID
	if !app.store.CanAccess(uid, dst, "full") || !app.store.CanAccess(uid, src, "read_only") {
		writeJSON(w, http.StatusForbidden, map[string]string{"message": "You don't have access to cancel that."})
		return
	}
	if !app.relays.Cancel(id) {
		writeJSON(w, http.StatusConflict, map[string]string{"message": "That transfer has already finished."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- disk usage ----

func (app *App) apiScanStart(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "read_only")
	if !ok {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if readJSON(r, &body) != nil || body.Path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "Open a folder or drive first."})
		return
	}
	id, err := ag.StartScan(r.Context(), body.Path, 0)
	if err != nil {
		agentFail(w, needsUpdate(r.Context(), ag, "scan", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}

func (app *App) apiScan(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "read_only")
	if !ok {
		return
	}
	var out json.RawMessage
	q := url.Values{}
	if dir := r.URL.Query().Get("dir"); dir != "" {
		q.Set("dir", dir)
	}
	if err := ag.getJSON(r.Context(), "/api/scans/"+url.PathEscape(r.PathValue("scan")), q, &out); err != nil {
		agentFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (app *App) apiScanCancel(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "read_only")
	if !ok {
		return
	}
	if err := ag.CancelScan(r.Context(), r.PathValue("scan")); err != nil {
		agentFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *AgentClient) StartScan(ctx context.Context, path string, minSize int64) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := a.postJSON(ctx, "/api/scans", map[string]any{"path": path, "min_size": minSize}, &out)
	return out.ID, err
}

func (a *AgentClient) CancelScan(ctx context.Context, id string) error {
	return a.postJSON(ctx, "/api/scans/"+url.PathEscape(id)+"/cancel", map[string]any{}, nil)
}

// quickHash reads only the start and end of a file.
func (a *AgentClient) quickHash(ctx context.Context, path string) (string, error) {
	var out struct {
		SHA256 string `json:"sha256"`
	}
	err := a.getJSON(ctx, "/api/hash", url.Values{"path": {path}, "quick": {"1"}}, &out)
	return out.SHA256, err
}

// ---- duplicates ----

const (
	quickCovers   = 128 << 10 // a quick hash has read all of a file this small
	dupMaxGroups  = 500
	dupKeepFor    = time.Hour
	dupPerMachine = 2
)

type dupFile struct {
	MachineID int64  `json:"machine_id"`
	Machine   string `json:"machine"`
	Color     string `json:"color"`
	Path      string `json:"path"`
	Modified  string `json:"modified"`
	CanDelete bool   `json:"can_delete"`
	size      int64
	agent     *AgentClient
	key       string // the same for two sightings of one file
}

type dupGroup struct {
	Size  int64     `json:"size"`
	Files []dupFile `json:"files"`
}

type dupJob struct {
	id     string
	userID int64
	cancel context.CancelFunc

	scanned     atomic.Int64 // files looked at
	done, total atomic.Int64 // bytes compared

	mu      sync.Mutex
	status  string // scanning, comparing, done, cancelled, error
	message string
	notes   []string
	groups  []dupGroup
	partial bool
	ended   time.Time
}

type dupBook struct {
	mu   sync.Mutex
	jobs map[string]*dupJob
}

type dupTarget struct {
	m     *Machine
	agent *AgentClient
	path  string
	role  bool // may delete here
}

// fold makes two spellings of one path compare equal where the machine
// doesn't tell them apart.
func fold(m *Machine, path string) string {
	if m.OS == "windows" || m.OS == "macos" {
		return strings.ToLower(path)
	}
	return path
}

// agentKey is the program answering for a machine: the same computer added
// twice must not look like two, or its only copy would pass as a duplicate.
func agentKey(m *Machine) string { return strings.ToLower(m.Host) + ":" + strconv.Itoa(m.Port) }

func insideFolder(m *Machine, path, folder string) bool {
	sep := m.Separator()
	p, f := fold(m, path), strings.TrimRight(fold(m, folder), sep)
	return p == f || strings.HasPrefix(p, f+sep)
}

func (app *App) apiDupStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Targets []struct {
			Machine int64  `json:"machine"`
			Path    string `json:"path"`
		} `json:"targets"`
		MinSize int64 `json:"min_size"`
	}
	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"message": msg}) }
	if readJSON(r, &body) != nil || len(body.Targets) == 0 || len(body.Targets) > 12 {
		bad("Choose between 1 and 12 folders to search.")
		return
	}
	if body.MinSize < 1 {
		body.MinSize = 1
	}
	uid := userFrom(r).ID
	var targets []dupTarget
	for _, t := range body.Targets {
		m, ag, ok := app.machineByID(w, r, t.Machine, "read_only")
		if !ok {
			return
		}
		if t.Path == "" {
			bad("Open a folder or drive on " + m.Name + " first.")
			return
		}
		targets = append(targets, dupTarget{m: m, agent: ag, path: t.Path, role: app.store.CanAccess(uid, m.ID, "full")})
	}
	// Drop folders that are inside another chosen one on the same computer.
	var use []dupTarget
	for i, t := range targets {
		covered := false
		for k, o := range targets {
			if i != k && agentKey(t.m) == agentKey(o.m) && insideFolder(t.m, t.path, o.path) && (!insideFolder(t.m, o.path, t.path) || i > k) {
				covered = true
			}
		}
		if !covered {
			use = append(use, t)
		}
	}

	b := &app.dups
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.jobs == nil {
		b.jobs = map[string]*dupJob{}
	}
	for id, j := range b.jobs {
		j.mu.Lock()
		ended := j.ended
		j.mu.Unlock()
		if !ended.IsZero() && (time.Since(ended) > dupKeepFor || j.userID == uid) {
			delete(b.jobs, id)
		} else if ended.IsZero() && j.userID == uid {
			j.cancel() // one search per person at a time
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &dupJob{id: randomToken(20), userID: uid, cancel: cancel, status: "scanning"}
	b.jobs[j.id] = j
	go j.run(ctx, use, body.MinSize)
	writeJSON(w, http.StatusOK, map[string]string{"id": j.id})
}

func (j *dupJob) finish(status, message string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status, j.message, j.ended = status, message, time.Now()
}

func (j *dupJob) note(s string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.notes) < 20 {
		j.notes = append(j.notes, s)
	}
}

// scan lists one folder's files through its agent.
func (j *dupJob) scan(ctx context.Context, t dupTarget, minSize int64) ([]dupFile, error) {
	id, err := t.agent.StartScan(ctx, t.path, minSize)
	if err != nil {
		return nil, needsUpdate(ctx, t.agent, "scan", err)
	}
	var seen int64
	for {
		var st struct {
			Status string `json:"status"`
			Files  int64  `json:"files"`
		}
		// Only progress is wanted, so ask about no particular folder.
		if err := t.agent.getJSON(ctx, "/api/scans/"+id, nil, &st); err != nil {
			t.agent.CancelScan(context.Background(), id)
			return nil, err
		}
		j.scanned.Add(st.Files - seen)
		seen = st.Files
		if st.Status != "running" {
			break
		}
		select {
		case <-ctx.Done():
			t.agent.CancelScan(context.Background(), id)
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	var out struct {
		Files []struct {
			Path     string `json:"path"`
			Size     int64  `json:"size"`
			Modified string `json:"modified"`
		} `json:"files"`
		Partial bool `json:"partial"`
	}
	long, stop := context.WithTimeout(ctx, 5*time.Minute)
	defer stop()
	req, err := t.agent.newRequest(long, http.MethodGet, "/api/scans/"+id+"/files", nil, nil)
	if err != nil {
		return nil, err
	}
	resp, err := t.agent.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Partial {
		j.mu.Lock()
		j.partial = true
		j.mu.Unlock()
	}
	files := make([]dupFile, len(out.Files))
	for i, f := range out.Files {
		files[i] = dupFile{MachineID: t.m.ID, Machine: t.m.Name, Color: string(safeColor(t.m.Color)), Path: f.Path,
			Modified: f.Modified, CanDelete: t.role, size: f.Size, agent: t.agent,
			key: agentKey(t.m) + "|" + fold(t.m, f.Path)}
	}
	return files, nil
}

// narrow splits each group by key, keeping only the parts with two or more.
// key is read for every file, a couple at a time per computer.
func (j *dupJob) narrow(ctx context.Context, groups [][]dupFile, key func(dupFile) (string, error), weight func(dupFile) int64) [][]dupFile {
	slots := map[*AgentClient]chan struct{}{}
	for _, g := range groups {
		for _, f := range g {
			if slots[f.agent] == nil {
				slots[f.agent] = make(chan struct{}, dupPerMachine)
			}
		}
	}
	keys := make([][]string, len(groups))
	var wg sync.WaitGroup
	for gi, g := range groups {
		keys[gi] = make([]string, len(g))
		for fi, f := range g {
			if ctx.Err() != nil {
				break
			}
			slot := slots[f.agent]
			select {
			case slot <- struct{}{}:
			case <-ctx.Done():
				continue
			}
			wg.Add(1)
			go func() {
				defer func() { <-slot; wg.Done() }()
				k, err := key(f)
				if err != nil && !errors.Is(err, context.Canceled) {
					j.note("Couldn't read " + f.Path + " on " + f.Machine + ": " + err.Error())
				}
				keys[gi][fi] = k
				j.done.Add(weight(f))
			}()
		}
	}
	wg.Wait()
	var out [][]dupFile
	for gi, g := range groups {
		byKey := map[string][]dupFile{}
		var order []string
		for fi, f := range g {
			k := keys[gi][fi]
			if k == "" {
				continue
			}
			if byKey[k] == nil {
				order = append(order, k)
			}
			byKey[k] = append(byKey[k], f)
		}
		for _, k := range order {
			if len(byKey[k]) > 1 {
				out = append(out, byKey[k])
			}
		}
	}
	return out
}

func (j *dupJob) run(ctx context.Context, targets []dupTarget, minSize int64) {
	defer j.cancel()
	var all []dupFile
	var mu sync.Mutex
	var wg sync.WaitGroup
	// One folder at a time per computer, all computers together.
	perAgent := map[string][]dupTarget{}
	for _, t := range targets {
		perAgent[agentKey(t.m)] = append(perAgent[agentKey(t.m)], t)
	}
	for _, list := range perAgent {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, t := range list {
				files, err := j.scan(ctx, t, minSize)
				if err != nil {
					if ctx.Err() == nil {
						j.note("Couldn't search " + t.m.Name + ": " + err.Error())
					}
					continue
				}
				mu.Lock()
				all = append(all, files...)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		j.finish("cancelled", "")
		return
	}

	// Only files of the same size can be the same, and each file once.
	bySize := map[int64][]dupFile{}
	seen := map[string]bool{}
	for _, f := range all {
		if !seen[f.key] {
			seen[f.key] = true
			bySize[f.size] = append(bySize[f.size], f)
		}
	}
	var groups [][]dupFile
	var total int64
	for size, g := range bySize {
		if len(g) > 1 {
			groups = append(groups, g)
			total += min(size, quickCovers) * int64(len(g))
		}
	}
	j.total.Store(total)
	j.mu.Lock()
	j.status = "comparing"
	j.mu.Unlock()

	groups = j.narrow(ctx, groups, func(f dupFile) (string, error) { return f.agent.quickHash(ctx, f.Path) },
		func(f dupFile) int64 { return min(f.size, quickCovers) })
	var big, sure [][]dupFile
	for _, g := range groups {
		if g[0].size > quickCovers {
			big = append(big, g)
			j.total.Add(g[0].size * int64(len(g)))
		} else {
			sure = append(sure, g)
		}
	}
	sure = append(sure, j.narrow(ctx, big, func(f dupFile) (string, error) { return f.agent.Hash(ctx, f.Path) },
		func(f dupFile) int64 { return f.size })...)
	if ctx.Err() != nil {
		j.finish("cancelled", "")
		return
	}
	// Most space to win back first.
	waste := func(g []dupFile) int64 { return g[0].size * int64(len(g)-1) }
	sort.Slice(sure, func(a, b int) bool {
		if waste(sure[a]) != waste(sure[b]) {
			return waste(sure[a]) > waste(sure[b])
		}
		return sure[a][0].Path < sure[b][0].Path
	})
	j.mu.Lock()
	for _, g := range sure {
		if len(j.groups) == dupMaxGroups {
			j.partial = true
			break
		}
		sort.Slice(g, func(a, b int) bool { return g[a].Modified < g[b].Modified })
		j.groups = append(j.groups, dupGroup{Size: g[0].size, Files: g})
	}
	j.mu.Unlock()
	j.finish("done", "")
}

func (app *App) dupFor(w http.ResponseWriter, r *http.Request) *dupJob {
	app.dups.mu.Lock()
	defer app.dups.mu.Unlock()
	j := app.dups.jobs[r.PathValue("id")]
	if j == nil || j.userID != userFrom(r).ID {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "That search has expired. Start it again."})
		return nil
	}
	return j
}

func (app *App) apiDup(w http.ResponseWriter, r *http.Request) {
	j := app.dupFor(w, r)
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	out := map[string]any{"status": j.status, "message": j.message, "scanned": j.scanned.Load(), "done": j.done.Load(),
		"total": j.total.Load(), "notes": j.notes, "partial": j.partial}
	if j.status == "done" {
		groups := j.groups
		if groups == nil {
			groups = []dupGroup{}
		}
		out["groups"] = groups
	}
	writeJSON(w, http.StatusOK, out)
}

func (app *App) apiDupCancel(w http.ResponseWriter, r *http.Request) {
	if j := app.dupFor(w, r); j != nil {
		j.cancel()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}
