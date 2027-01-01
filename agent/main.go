// Command lanhub-agent runs the LANHub file-access agent on a single
// machine. It implements the contract in docs/AGENT_API.md — see that
// file for the full wire format. This is a from-scratch reimplementation
// of the original Python/FastAPI agent as a single static binary, so
// installing it on a new machine needs nothing but the binary itself: no
// Python, no venv, no pip install. On Windows it can also register
// itself as a native service (see service_windows.go) — no NSSM needed.
package main

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const agentVersion = "1.7.2"

var logFilePath string

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version":
			// Installers and self-update check a new program runs here.
			fmt.Println(agentVersion)
			return
		case "configure":
			if err := runConfigure(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "has-token":
			if !hasToken() {
				os.Exit(1)
			}
			return
		}
		if handled := handleServiceCommand(os.Args[1]); handled {
			return
		}
	}

	if isWindowsService() {
		runWindowsService()
		return
	}

	if len(os.Args) == 1 && runSetupIfInstaller() {
		return
	}

	cfg, srv, err := setup()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	log.Printf("LANHub agent %s listening on %s", agentVersion, srv.Addr)
	log.Fatal(serve(cfg, srv))
}

// setup loads config, wires the activity log, and builds (but does not
// start) the HTTP server — shared by the foreground run path and the
// Windows service Execute handler.
func setup() (*Config, *http.Server, error) {
	cfg, err := loadConfig(configPath())
	if err != nil {
		return nil, nil, err
	}

	setAllowedRoots(cfg.AllowedRoots)
	if cfg.HubURL != "" {
		go keepCheckingIn(cfg)
	}

	logFilePath = cfg.LogFile
	if logFilePath == "" {
		logFilePath = filepath.Join(filepath.Dir(configPath()), "agent.log")
	}

	rlog, err := newRotatingLog(logFilePath)
	if err != nil {
		return nil, nil, fmt.Errorf("could not open log file %s: %w", logFilePath, err)
	}
	activityLog = rlog

	queue := newTransferQueue(2)

	trash, err := openTrash(filepath.Join(filepath.Dir(configPath()), "trash.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("could not open the recycle bin list: %w", err)
	}
	go func() {
		for {
			trash.expire(cfg.TrashDays, time.Now())
			time.Sleep(6 * time.Hour)
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handleHealth)
	mux.HandleFunc("GET /api/drives", handleDrives)
	mux.HandleFunc("GET /api/netstats", handleNetstats)
	mux.HandleFunc("GET /api/list", handleList)
	mux.HandleFunc("GET /api/download", handleDownload(cfg))
	mux.HandleFunc("GET /api/preview", handlePreview(cfg))
	mux.HandleFunc("POST /api/upload", handleUpload(cfg))
	mux.HandleFunc("POST /api/mkdir", handleMkdir)
	mux.HandleFunc("POST /api/rename", handleRename)
	mux.HandleFunc("POST /api/move", handleMove)
	mux.HandleFunc("POST /api/copy", handleCopy)
	mux.HandleFunc("POST /api/delete", handleDelete)
	mux.HandleFunc("POST /api/replace", handleReplace)
	trash.routes(mux)
	zipRoutes(mux)
	scanRoutes(mux)
	mux.HandleFunc("GET /api/thumb", handleThumb)
	mux.HandleFunc("GET /api/search", handleIndexedSearch(newFileIndex(cfg.SearchIndex != nil && !*cfg.SearchIndex)))
	mux.HandleFunc("POST /api/transfers", handleCreateTransfer(queue))
	mux.HandleFunc("GET /api/transfers/{id}", handleGetTransfer(queue))
	mux.HandleFunc("GET /api/transfers", handleListTransfers(queue))
	mux.HandleFunc("GET /api/activity", handleActivity)
	mux.HandleFunc("GET /api/hash", handleHash)
	mux.HandleFunc("GET /api/pass-download", handlePassDownload(cfg))
	mux.HandleFunc("POST /api/passes/retire", handleRetirePass)
	mux.HandleFunc("POST /api/fetches", handleCreateFetch)
	mux.HandleFunc("GET /api/fetches/{id}", handleGetFetch)
	mux.HandleFunc("POST /api/fetches/{id}/pass", handleRenewFetchPass)
	mux.HandleFunc("POST /api/fetches/{id}/commit", handleCommitFetch)
	mux.HandleFunc("POST /api/fetches/{id}/abort", handleAbortFetch)
	mux.HandleFunc("POST /api/self-update", handleSelfUpdate)
	mux.HandleFunc("POST /api/uninstall", handleUninstall)

	handler := loggingMiddleware(authMiddleware(cfg.Token, mux))
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))

	// Only the headers and idle connections are timed: a big file may take hours.
	return cfg, &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10}, nil
}

// serve blocks until the server stops (error, or a clean Shutdown()).
func serve(cfg *Config, srv *http.Server) error {
	var err error
	if cfg.CertFile != "" && cfg.KeyFile != "" {
		err = srv.ListenAndServeTLS(cfg.CertFile, cfg.KeyFile)
	} else {
		err = srv.ListenAndServe()
	}

	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func shutdown(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}

func authMiddleware(token string, next http.Handler) http.Handler {
	expected := "Bearer " + token

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another agent fetching a file holds a hub-signed pass instead of
		// this agent's token; handlePassDownload checks it.
		if r.URL.Path == "/api/pass-download" {
			next.ServeHTTP(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(expected)) != 1 {
			writeError(w, 401, "Invalid or missing agent token.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// loggingMiddleware writes one JSON line per request to the activity log
// — the same file /api/activity reads back — except the once-a-minute
// health poll, which would otherwise drown out everything else.
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)

		if r.URL.Path == "/api/health" {
			return
		}

		target := r.URL.Path
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}

		client := clientIP(r)
		logActivity(r.Method, target, rec.status, client)
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
