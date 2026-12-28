package main

// Scans a folder in the background: how much each folder inside it holds,
// the largest files, and (for duplicate finding) every file over a size.
// Links aren't followed, and a file with two names is counted once.

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

const (
	scanLargest  = 200
	scanMaxFiles = 300_000 // listed for duplicate finding
	scanKeep     = 6
	scanRunning  = 2
)

type scanFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// smallest-first, so the largest few can be kept while walking.
type fileHeap []scanFile

func (h fileHeap) Len() int           { return len(h) }
func (h fileHeap) Less(i, j int) bool { return h[i].Size < h[j].Size }
func (h fileHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *fileHeap) Push(x any)        { *h = append(*h, x.(scanFile)) }
func (h *fileHeap) Pop() any          { old := *h; x := old[len(old)-1]; *h = old[:len(old)-1]; return x }

type folderTotal struct {
	size  int64
	files int
}

type scanJob struct {
	id, root string
	minSize  int64 // files at least this big are listed; 0 lists none
	cancel   context.CancelFunc
	seen     atomic.Int64
	bytes    atomic.Int64

	mu      sync.Mutex
	status  string // running, done, cancelled
	folders map[string]folderTotal
	largest fileHeap
	files   []scanFile
	partial bool
	skipped int
	used    time.Time
}

type scanBook struct {
	mu   sync.Mutex
	jobs []*scanJob
}

var scans = &scanBook{}

func (b *scanBook) get(id string) *scanJob {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, j := range b.jobs {
		if j.id == id {
			return j
		}
	}
	return nil
}

func (b *scanBook) start(root string, minSize int64) (*scanJob, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	running := 0
	var keep []*scanJob
	for _, j := range b.jobs {
		j.mu.Lock()
		isRunning, age := j.status == "running", time.Since(j.used)
		j.mu.Unlock()
		if isRunning {
			running++
		} else if age > 30*time.Minute {
			continue
		}
		keep = append(keep, j)
	}
	if running >= scanRunning {
		b.jobs = keep
		return nil, newError(429, "This machine is already busy with a scan. Wait for it to finish.")
	}
	for len(keep) >= scanKeep {
		keep = keep[1:]
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &scanJob{id: randomHex(12), root: root, minSize: minSize, cancel: cancel, status: "running", folders: map[string]folderTotal{}, used: time.Now()}
	b.jobs = append(keep, j)
	go j.run(ctx)
	return j, nil
}

func (j *scanJob) run(ctx context.Context) {
	links := map[fileKey]bool{}
	drive := driveOf(j.root)
	var walk func(dir string) folderTotal
	walk = func(dir string) folderTotal {
		var total folderTotal
		if ctx.Err() != nil {
			return total
		}
		children, err := os.ReadDir(dir)
		if err != nil {
			j.mu.Lock()
			j.skipped++
			j.mu.Unlock()
			return total
		}
		for _, c := range children {
			name := c.Name()
			if isPartialName(name) || name == trashDirName {
				continue
			}
			full := filepath.Join(dir, name)
			if c.IsDir() {
				// Like "du -x": other drives mounted inside aren't this one.
				if isPseudo(full) || driveOf(full) != drive {
					continue
				}
				sub := walk(full)
				total.size += sub.size
				total.files += sub.files
				continue
			}
			if !c.Type().IsRegular() {
				continue
			}
			info, err := c.Info()
			// A file kept only in the cloud (OneDrive and the like) uses no
			// space here, and reading it to compare would download it.
			if err != nil || cloudOnly(info) {
				continue
			}
			if key, many := hardLink(info); many {
				if links[key] {
					continue
				}
				links[key] = true
			}
			size := info.Size()
			total.size += size
			total.files++
			j.seen.Add(1)
			j.bytes.Add(size)
			f := scanFile{Path: full, Size: size, Modified: info.ModTime().UTC().Format(time.RFC3339)}
			j.mu.Lock()
			if len(j.largest) < scanLargest {
				heap.Push(&j.largest, f)
			} else if size > j.largest[0].Size {
				j.largest[0] = f
				heap.Fix(&j.largest, 0)
			}
			if j.minSize > 0 && size >= j.minSize {
				if len(j.files) < scanMaxFiles {
					j.files = append(j.files, f)
				} else {
					j.partial = true
				}
			}
			j.mu.Unlock()
		}
		j.mu.Lock()
		j.folders[dir] = total
		j.mu.Unlock()
		return total
	}
	walk(j.root)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.used = time.Now()
	if ctx.Err() != nil {
		j.status = "cancelled"
		return
	}
	j.status = "done"
}

type usageEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Files int    `json:"files"`
}

// usage lists what's directly inside dir, biggest first. The listing is read
// now, so things deleted since the scan are gone from it.
func (j *scanJob) usage(dir string) ([]usageEntry, error) {
	if !within(dir, j.root) {
		return nil, newError(400, "%s wasn't part of this scan.", dir)
	}
	children, err := os.ReadDir(dir)
	if err != nil {
		return nil, newError(404, "%s can't be read.", dir)
	}
	out := []usageEntry{}
	for _, c := range children {
		if isPartialName(c.Name()) || c.Name() == trashDirName {
			continue
		}
		e := usageEntry{Name: c.Name(), Path: filepath.Join(dir, c.Name()), Type: "file"}
		if c.IsDir() {
			e.Type = "dir"
			j.mu.Lock()
			t := j.folders[e.Path]
			j.mu.Unlock()
			e.Size, e.Files = t.size, t.files
		} else if info, err := c.Info(); err == nil && info.Mode().IsRegular() {
			e.Size = info.Size()
		} else {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Size > out[b].Size })
	return out, nil
}

// quickHash reads the start and end of a file: enough to rule most
// same-sized files apart without reading them whole.
func quickHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	const part = 64 << 10
	h := sha256.New()
	if _, err := io.CopyN(h, f, part); err != nil && err != io.EOF {
		return "", err
	}
	if info.Size() > part {
		if _, err := f.Seek(max(part, info.Size()-part), io.SeekStart); err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func scanRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/scans", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Path    string `json:"path"`
			MinSize int64  `json:"min_size"`
		}
		if err := decodeBody(r, &body); err != nil || body.Path == "" {
			writeError(w, 400, "path is required.")
			return
		}
		root, err := resolvePath(body.Path)
		if err != nil {
			handleErr(w, err)
			return
		}
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			writeError(w, 404, root+" is not a directory.")
			return
		}
		j, err := scans.start(root, body.MinSize)
		if err != nil {
			handleErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"id": j.id, "root": j.root})
	})

	job := func(w http.ResponseWriter, r *http.Request) *scanJob {
		j := scans.get(r.PathValue("id"))
		if j == nil {
			writeError(w, 404, "That scan has expired. Start it again.")
			return nil
		}
		j.mu.Lock()
		j.used = time.Now()
		j.mu.Unlock()
		return j
	}

	// Progress; once done, what's inside ?dir= and the largest files.
	mux.HandleFunc("GET /api/scans/{id}", func(w http.ResponseWriter, r *http.Request) {
		j := job(w, r)
		if j == nil {
			return
		}
		j.mu.Lock()
		status, partial, skipped := j.status, j.partial, j.skipped
		largest := append([]scanFile(nil), j.largest...)
		j.mu.Unlock()
		out := map[string]any{"id": j.id, "root": j.root, "status": status, "files": j.seen.Load(), "bytes": j.bytes.Load(), "partial": partial, "skipped": skipped}
		if status == "done" {
			dir := queryParam(r, "dir")
			if dir == "" {
				dir = j.root
			}
			entries, err := j.usage(filepath.Clean(dir))
			if err != nil {
				handleErr(w, err)
				return
			}
			sort.Slice(largest, func(a, b int) bool { return largest[a].Size > largest[b].Size })
			still := []scanFile{}
			for _, f := range largest {
				if _, err := os.Lstat(f.Path); err == nil {
					still = append(still, f)
				}
			}
			out["dir"], out["entries"], out["largest"] = filepath.Clean(dir), entries, still
		}
		writeJSON(w, 200, out)
	})

	mux.HandleFunc("GET /api/scans/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		j := job(w, r)
		if j == nil {
			return
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.status != "done" {
			writeError(w, 409, "The scan isn't finished.")
			return
		}
		files := j.files
		if files == nil {
			files = []scanFile{}
		}
		writeJSON(w, 200, map[string]any{"files": files, "partial": j.partial})
	})

	mux.HandleFunc("POST /api/scans/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if j := job(w, r); j != nil {
			j.cancel()
			writeJSON(w, 200, map[string]bool{"ok": true})
		}
	})
}
