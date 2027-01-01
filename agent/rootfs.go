package main

// File operations that stay inside allowed_roots when they happen, not only
// when the path was checked. With a limit set they go through os.Root, which
// refuses to follow a link out of the folder even if one appears in between.
// Without a limit they are the ordinary calls.

import (
	"crypto/rand"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// inRoot opens the root holding path and gives the path relative to it.
func inRoot(path string) (*os.Root, string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	root, ok := rootOf(abs)
	if !ok {
		return nil, "", newError(403, "Path %s is outside the allowed roots.", abs)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, "", err
	}
	r, err := os.OpenRoot(root)
	return r, rel, err
}

func fsOpenFile(path string, flag int, perm fs.FileMode) (*os.File, error) {
	if len(allowedRoots) == 0 {
		return os.OpenFile(path, flag, perm)
	}
	r, rel, err := inRoot(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.OpenFile(rel, flag, perm.Perm())
}

func fsOpen(path string) (*os.File, error) { return fsOpenFile(path, os.O_RDONLY, 0) }

func fsMkdirAll(path string, perm fs.FileMode) error {
	if len(allowedRoots) == 0 {
		return os.MkdirAll(path, perm)
	}
	r, rel, err := inRoot(path)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.MkdirAll(rel, perm.Perm())
}

func fsMkdir(path string, perm fs.FileMode) error {
	if len(allowedRoots) == 0 {
		return os.Mkdir(path, perm)
	}
	r, rel, err := inRoot(path)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.Mkdir(rel, perm.Perm())
}

// fsRename moves within one allowed root safely. Between two roots both ends
// are resolved again first.
func fsRename(from, to string) error {
	if len(allowedRoots) == 0 {
		return os.Rename(from, to)
	}
	a, aok := rootOf(from)
	b, bok := rootOf(to)
	if aok && bok && a == b {
		r, rel, err := inRoot(from)
		if err != nil {
			return err
		}
		defer r.Close()
		dst, err := filepath.Rel(a, to)
		if err != nil {
			return err
		}
		return r.Rename(rel, dst)
	}
	for _, p := range []string{filepath.Dir(from), filepath.Dir(to)} {
		if _, err := resolvePath(p); err != nil {
			return err
		}
	}
	return os.Rename(from, to)
}

func fsRemove(path string) error {
	if len(allowedRoots) == 0 {
		return os.Remove(path)
	}
	r, rel, err := inRoot(path)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.Remove(rel)
}

func fsRemoveAll(path string) error {
	if len(allowedRoots) == 0 {
		return os.RemoveAll(path)
	}
	r, rel, err := inRoot(path)
	if err != nil {
		return err
	}
	defer r.Close()
	return r.RemoveAll(rel)
}

func fsChtimes(path string, at time.Time) {
	if len(allowedRoots) == 0 {
		os.Chtimes(path, at, at)
		return
	}
	if r, rel, err := inRoot(path); err == nil {
		r.Chtimes(rel, at, at)
		r.Close()
	}
}

// writeAtomic puts a file at dest only once all of it has been written: fill
// writes to a temporary file beside it, which then takes dest's name. If
// anything fails, what was at dest is still there, whole.
func writeAtomic(dest string, perm fs.FileMode, fill func(io.Writer) error) (err error) {
	if old, serr := os.Stat(dest); serr == nil {
		if old.IsDir() {
			return newError(409, "%s is a folder.", dest)
		}
		perm = old.Mode()
	}
	id := make([]byte, 8)
	rand.Read(id)
	tmp := filepath.Join(filepath.Dir(dest), partialPrefix+hex.EncodeToString(id))
	f, err := fsOpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm.Perm())
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			fsRemove(tmp)
		}
	}()
	if err = fill(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	f.Chmod(perm.Perm()) // not supported on Windows
	if err = f.Close(); err != nil {
		return err
	}
	return fsRename(tmp, dest)
}
