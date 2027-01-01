package main

// ZIP files as folders: list what's inside, fetch one file, extract, and
// compress. Nothing already on disk is ever overwritten.

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// zipName is an entry's name with forward slashes, or "" when it would land
// outside the folder it is extracted into.
func zipName(f *zip.File) string {
	name := strings.TrimSuffix(strings.ReplaceAll(f.Name, `\`, "/"), "/")
	if name == "" || !filepath.IsLocal(filepath.FromSlash(name)) {
		return ""
	}
	return path.Clean(name)
}

func openZip(raw string) (*zip.ReadCloser, string, error) {
	p, err := resolvePath(raw)
	if err != nil {
		return nil, "", err
	}
	z, err := zip.OpenReader(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", newError(404, "%s does not exist.", p)
	}
	if err != nil {
		return nil, "", newError(415, "%s isn't a ZIP file that can be opened.", filepath.Base(p))
	}
	return z, p, nil
}

type zipEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"` // inside the archive, "/" separated
	Type     string `json:"type"`
	Size     *int64 `json:"size"`
	Modified string `json:"modified,omitempty"`
}

// zipList returns the folders and files directly inside folder.
func zipList(files []*zip.File, folder string) []zipEntry {
	prefix := ""
	if folder != "" {
		prefix = strings.Trim(folder, "/") + "/"
	}
	seen := map[string]int{}
	out := []zipEntry{}
	for _, f := range files {
		name := zipName(f)
		if name == "" || !strings.HasPrefix(name, prefix) {
			continue
		}
		rest := strings.TrimPrefix(name, prefix)
		child, _, deeper := strings.Cut(rest, "/")
		isDir := deeper || f.FileInfo().IsDir()
		if i, ok := seen[child]; ok {
			if isDir {
				out[i].Type, out[i].Size = "dir", nil
			}
			continue
		}
		e := zipEntry{Name: child, Path: prefix + child, Type: "dir"}
		if !f.Modified.IsZero() {
			e.Modified = f.Modified.UTC().Format(time.RFC3339)
		}
		if !isDir {
			size := int64(f.UncompressedSize64)
			e.Type, e.Size = "file", &size
		}
		seen[child] = len(out)
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Type == "dir") != (out[j].Type == "dir") {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// zipExtract writes the chosen entries (all when none are chosen) into dest.
// base is stripped from their names, so extracting from inside a folder of
// the archive doesn't recreate the folders above it.
func zipExtract(files []*zip.File, chosen []string, base, dest string) (int, error) {
	base = strings.Trim(base, "/")
	type job struct {
		f      *zip.File
		target string
	}
	var jobs []job
	taken := map[string]bool{}
	for _, f := range files {
		name := zipName(f)
		if name == "" || f.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		pick := len(chosen) == 0
		for _, c := range chosen {
			c = strings.Trim(c, "/")
			pick = pick || name == c || strings.HasPrefix(name, c+"/")
		}
		if !pick {
			continue
		}
		rel := name
		if base != "" {
			rel = strings.TrimPrefix(name, base+"/")
		}
		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !f.FileInfo().IsDir() {
			if _, err := os.Lstat(target); err == nil || taken[target] {
				return 0, newError(409, "%s already exists. Nothing was extracted.", target)
			}
			taken[target] = true
		}
		jobs = append(jobs, job{f, target})
	}
	n := 0
	for _, j := range jobs {
		if j.f.FileInfo().IsDir() {
			// Checked before anything is made: a link already there mustn't lead outside.
			if _, err := resolvePath(j.target); err != nil {
				return n, err
			}
			if err := fsMkdirAll(j.target, 0755); err != nil {
				return n, err
			}
			continue
		}
		// A link already in the destination mustn't lead the file elsewhere.
		if _, err := resolvePath(filepath.Dir(j.target)); err != nil {
			return n, err
		}
		if err := fsMkdirAll(filepath.Dir(j.target), 0755); err != nil {
			return n, err
		}
		if err := extractOne(j.f, j.target); err != nil {
			return n, newError(500, "Couldn't extract %s: %s", j.f.Name, err)
		}
		n++
	}
	return n, nil
}

func extractOne(f *zip.File, target string) error {
	src, err := f.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := fsOpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fsRemove(target)
		return err
	}
	if !f.Modified.IsZero() {
		fsChtimes(target, f.Modified)
	}
	return nil
}

// zipCreate packs sources into a new archive at dest.
func zipCreate(sources []string, dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return newError(409, "%s already exists.", dest)
	}
	tmpName := filepath.Join(filepath.Dir(dest), partialPrefix+"zip-"+randomHex(8))
	tmp, err := fsOpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return newError(500, "%s", err)
	}
	defer fsRemove(tmpName)
	defer tmp.Close()
	z := zip.NewWriter(tmp)
	seen := map[string]bool{}
	for _, src := range sources {
		root := filepath.Dir(src)
		err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if isPartialName(d.Name()) || d.Name() == trashDirName {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				return nil // links and devices are left out
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			h, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			h.Name = filepath.ToSlash(rel)
			if d.IsDir() {
				h.Name += "/"
			} else {
				h.Method = zip.Deflate
			}
			if seen[h.Name] {
				return newError(409, "Two of the chosen items are both called %s.", h.Name)
			}
			seen[h.Name] = true
			w, err := z.CreateHeader(h)
			if err != nil || d.IsDir() {
				return err
			}
			f, err := fsOpen(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(w, f)
			return err
		})
		var ae *AgentError
		if errors.As(err, &ae) {
			return ae
		}
		if err != nil {
			return newError(500, "Couldn't compress: %s", err)
		}
	}
	if err := z.Close(); err != nil {
		return newError(500, "%s", err)
	}
	tmp.Chmod(0644) // temporary files start private; not supported on Windows
	if err := tmp.Close(); err != nil {
		return newError(500, "%s", err)
	}
	if _, err := os.Lstat(dest); err == nil {
		return newError(409, "%s already exists.", dest)
	}
	return fsRename(tmpName, dest)
}

func zipRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/zip/list", func(w http.ResponseWriter, r *http.Request) {
		z, _, err := openZip(queryParam(r, "path"))
		if err != nil {
			handleErr(w, err)
			return
		}
		defer z.Close()
		writeJSON(w, 200, map[string]any{"entries": zipList(z.File, queryParam(r, "inner"))})
	})

	mux.HandleFunc("GET /api/zip/file", func(w http.ResponseWriter, r *http.Request) {
		z, _, err := openZip(queryParam(r, "path"))
		if err != nil {
			handleErr(w, err)
			return
		}
		defer z.Close()
		inner := strings.Trim(queryParam(r, "inner"), "/")
		for _, f := range z.File {
			if inner == "" || zipName(f) != inner || f.FileInfo().IsDir() {
				continue
			}
			src, err := f.Open()
			if err != nil {
				writeError(w, 415, "This file in the ZIP can't be opened (it may be password protected).")
				return
			}
			defer src.Close()
			ctype := mime.TypeByExtension(path.Ext(inner))
			if ctype == "" {
				ctype = "application/octet-stream"
			}
			w.Header().Set("Content-Type", ctype)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Length", strconv.FormatUint(f.UncompressedSize64, 10))
			io.Copy(w, src)
			return
		}
		writeError(w, 404, "That file isn't in the ZIP.")
	})

	mux.HandleFunc("POST /api/zip/extract", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path   string   `json:"path"`
			Inners []string `json:"inners"`
			Base   string   `json:"base"`
			Dest   string   `json:"dest"`
			// NewFolder requires dest not to exist yet.
			NewFolder bool `json:"new_folder"`
		}
		if err := decodeBody(r, &body); err != nil || body.Path == "" || body.Dest == "" {
			writeError(w, 400, "path and dest are required.")
			return
		}
		dest, err := resolvePath(body.Dest)
		if err != nil {
			handleErr(w, err)
			return
		}
		z, _, err := openZip(body.Path)
		if err != nil {
			handleErr(w, err)
			return
		}
		defer z.Close()
		if body.NewFolder {
			if _, err := os.Lstat(dest); err == nil {
				writeError(w, 409, dest+" already exists.")
				return
			}
		}
		n, err := zipExtract(z.File, body.Inners, body.Base, dest)
		if err != nil {
			handleErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"extracted": n, "path": dest})
	})

	mux.HandleFunc("POST /api/zip/create", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Paths []string `json:"paths"`
			Dest  string   `json:"dest"`
		}
		if err := decodeBody(r, &body); err != nil || len(body.Paths) == 0 || body.Dest == "" {
			writeError(w, 400, "paths and dest are required.")
			return
		}
		dest, err := resolvePath(body.Dest)
		if err != nil {
			handleErr(w, err)
			return
		}
		var sources []string
		for _, raw := range body.Paths {
			p, err := resolveEntry(raw)
			if err != nil {
				handleErr(w, err)
				return
			}
			if within(dest, p) {
				writeError(w, 400, "The ZIP can't be saved inside a folder being compressed.")
				return
			}
			sources = append(sources, p)
		}
		if err := zipCreate(sources, dest); err != nil {
			handleErr(w, err)
			return
		}
		writeJSON(w, 200, toEntry(dest))
	})
}
