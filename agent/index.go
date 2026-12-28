package main

// A file-name index for "search everywhere". It is built the first time it
// is asked for, kept in memory, and rebuilt while it keeps being used. Until
// it's ready, searches walk the disk as before. Files made since the last
// rebuild aren't in it yet; deleted ones are dropped as they're found.

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	indexMaxEntries = 4_000_000
	indexRefresh    = 15 * time.Minute
)

type indexDir struct {
	parent int32
	name   string // full path for a root
}

type indexEntry struct {
	dir   int32
	name  string
	isDir bool
}

type indexData struct {
	roots   []string
	dirs    []indexDir
	entries []indexEntry // breadth first, so shallow matches come first
	partial bool
	built   time.Time
}

type fileIndex struct {
	mu       sync.Mutex
	disabled bool
	roots    func() []string
	data     *indexData
	building bool
}

func newFileIndex(disabled bool) *fileIndex {
	return &fileIndex{disabled: disabled, roots: indexRoots}
}

// indexRoots are the shared folders, or every drive, without repeats.
func indexRoots() []string {
	list := append([]string(nil), allowedRoots...)
	if len(list) == 0 {
		for _, d := range listDrives() {
			list = append(list, d.Path)
		}
	}
	var out []string
	for i, p := range list {
		inside := false
		for j, o := range list {
			if i != j && within(p, o) && (p != o || i > j) {
				inside = true
			}
		}
		if !inside {
			out = append(out, p)
		}
	}
	return out
}

// isPseudo reports Linux folders that are windows into the running system
// and hold no files of their own.
func isPseudo(path string) bool {
	if runtime.GOOS != "windows" {
		switch path {
		case "/proc", "/sys", "/dev", "/run":
			return true
		}
	}
	return false
}

func skipWhenIndexing(path string) bool {
	return isPseudo(path) || (runtime.GOOS != "windows" && path == "/var/lib/docker")
}

func buildIndex(roots []string, limit int) *indexData {
	ix := &indexData{roots: roots, built: time.Now()}
	paths := []string{} // full path of each dirs[i], dropped once built
	for _, r := range roots {
		ix.dirs = append(ix.dirs, indexDir{parent: -1, name: r})
		paths = append(paths, r)
	}
	for at := 0; at < len(ix.dirs); at++ {
		dir := paths[at]
		paths[at] = ""
		children, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, c := range children {
			name := c.Name()
			if isPartialName(name) || name == trashDirName {
				continue
			}
			if len(ix.entries) >= limit {
				ix.partial = true
				return ix
			}
			ix.entries = append(ix.entries, indexEntry{dir: int32(at), name: name, isDir: c.IsDir()})
			if c.IsDir() {
				full := filepath.Join(dir, name)
				if !skipWhenIndexing(full) {
					ix.dirs = append(ix.dirs, indexDir{parent: int32(at), name: name})
					paths = append(paths, full)
				}
			}
		}
	}
	return ix
}

func (ix *indexData) dirPath(i int32) string {
	d := ix.dirs[i]
	if d.parent < 0 {
		return d.name
	}
	return filepath.Join(ix.dirPath(d.parent), d.name)
}

func (ix *indexData) search(start, query string, maxResults int) ([]Entry, bool) {
	q := strings.ToLower(query)
	results := []Entry{}
	for _, e := range ix.entries {
		if !strings.Contains(strings.ToLower(e.name), q) {
			continue
		}
		full := filepath.Join(ix.dirPath(e.dir), e.name)
		if full == start || !within(full, start) {
			continue
		}
		if _, err := os.Lstat(full); err != nil {
			continue
		}
		if len(results) >= maxResults {
			return results, true
		}
		results = append(results, toEntry(full))
	}
	return results, ix.partial
}

// ready returns the index covering start, or nil while there isn't one, and
// starts a build when it's missing or old.
func (f *fileIndex) ready(start string) *indexData {
	if f == nil || f.disabled {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.building && (f.data == nil || time.Since(f.data.built) > indexRefresh) {
		f.building = true
		go func() {
			data := buildIndex(f.roots(), indexMaxEntries)
			f.mu.Lock()
			f.data, f.building = data, false
			f.mu.Unlock()
		}()
	}
	// Don't answer from an index left over from days ago.
	if f.data == nil || time.Since(f.data.built) > 4*indexRefresh {
		return nil
	}
	for _, r := range f.data.roots {
		if within(start, r) {
			return f.data
		}
	}
	return nil
}
