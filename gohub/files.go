package main

// The recycle bin and ZIP folders. The work happens in the agent; the hub
// checks who may do what and passes it along.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
)

type TrashItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Original string `json:"original"`
	Type     string `json:"type"`
	Size     *int64 `json:"size"`
	Deleted  string `json:"deleted"`
}

func (a *AgentClient) Trash(ctx context.Context, p string) (*TrashItem, error) {
	var out TrashItem
	if err := a.postJSON(ctx, "/api/trash", map[string]any{"path": p}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// postLong is postJSON for work that can take minutes (emptying the bin,
// zipping): no overall time limit, it stops when the browser gives up.
func (a *AgentClient) postLong(ctx context.Context, endpoint string, payload, out any) error {
	raw, _ := json.Marshal(payload)
	req, err := a.newRequest(ctx, http.MethodPost, endpoint, nil, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(out)
}

func (app *App) fileRoutes(mux *http.ServeMux, auth func(handler) http.Handler) {
	mux.Handle("GET /api/machines/{id}/trash", auth(app.apiTrashList))
	mux.Handle("POST /api/machines/{id}/trash/restore", auth(app.agentAction("full", "/api/trash/restore")))
	mux.Handle("POST /api/machines/{id}/trash/purge", auth(app.agentAction("full", "/api/trash/purge")))
	mux.Handle("GET /api/machines/{id}/zip", auth(app.apiZipList))
	mux.Handle("POST /api/machines/{id}/zip/extract", auth(app.agentAction("full", "/api/zip/extract")))
	mux.Handle("POST /api/machines/{id}/zip/create", auth(app.agentAction("full", "/api/zip/create")))
	mux.Handle("GET /machines/{id}/zip-file", auth(app.zipFile))
}

// needsUpdate turns an old agent's "no such endpoint" into advice.
func needsUpdate(ctx context.Context, ag *AgentClient, feature string, err error) error {
	if s := agentStatus(err); s == http.StatusNotFound || s == http.StatusMethodNotAllowed {
		if h, herr := ag.Health(ctx); herr == nil && !h.Has(feature) {
			return &AgentError{Status: http.StatusConflict, Message: "This machine's agent needs updating for that. Use the Agents page."}
		}
	}
	return err
}

// agentAction passes a JSON request body to the agent and its answer back.
func (app *App) agentAction(level, endpoint string) handler {
	feature := strings.Split(strings.TrimPrefix(endpoint, "/api/"), "/")[0]
	return func(w http.ResponseWriter, r *http.Request) {
		_, ag, ok := app.machineFor(w, r, level)
		if !ok {
			return
		}
		var body map[string]any
		if readJSON(r, &body) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "The request couldn't be read."})
			return
		}
		var out json.RawMessage
		if err := ag.postLong(r.Context(), endpoint, body, &out); err != nil {
			agentFail(w, needsUpdate(r.Context(), ag, feature, err))
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (app *App) apiTrashList(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "full")
	if !ok {
		return
	}
	var out struct {
		Items []TrashItem `json:"items"`
	}
	if err := ag.getJSON(r.Context(), "/api/trash", nil, &out); err != nil {
		agentFail(w, needsUpdate(r.Context(), ag, "trash", err))
		return
	}
	if out.Items == nil {
		out.Items = []TrashItem{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (app *App) apiZipList(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "read_only")
	if !ok {
		return
	}
	var out struct {
		Entries []map[string]any `json:"entries"`
	}
	q := url.Values{"path": {r.URL.Query().Get("path")}, "inner": {r.URL.Query().Get("inner")}}
	if err := ag.getJSON(r.Context(), "/api/zip/list", q, &out); err != nil {
		agentFail(w, needsUpdate(r.Context(), ag, "zip", err))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// zipFile downloads or previews one file from inside a ZIP. The archive's
// contents aren't trusted: only pictures and PDFs keep their type, other
// previews are shown as plain text, and nothing may run scripts.
func (app *App) zipFile(w http.ResponseWriter, r *http.Request) {
	_, ag, ok := app.machineFor(w, r, "read_only")
	if !ok {
		return
	}
	inner := r.URL.Query().Get("inner")
	q := url.Values{"path": {r.URL.Query().Get("path")}, "inner": {inner}}
	st, err := ag.open(r.Context(), "/api/zip/file", q, "")
	if err != nil {
		status := agentStatus(err)
		if status != 403 && status != 404 && status != 415 {
			status = http.StatusBadGateway
		}
		app.errorPage(w, r, status, err.Error())
		return
	}
	defer st.Close()
	h := w.Header()
	name := baseName(inner)
	ctype := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	switch {
	case r.URL.Query().Get("download") == "1":
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", attachmentHeader(name))
	case strings.HasPrefix(ctype, "image/") || ctype == "application/pdf":
		h.Set("Content-Type", ctype)
		h.Set("Content-Disposition", "inline")
	default:
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Disposition", "inline")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Cache-Control", "private, no-store")
	if cl := st.Resp.Header.Get("Content-Length"); cl != "" {
		h.Set("Content-Length", cl)
	}
	if _, err := io.CopyBuffer(w, st, make([]byte, 1<<20)); err != nil && !errors.Is(err, context.Canceled) {
		logf("zip stream of %s stopped: %v", inner, err)
	}
}
