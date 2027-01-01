package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func limitTo(t *testing.T) (root, outside string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside = filepath.Join(base, "share"), filepath.Join(base, "private")
	os.MkdirAll(root, 0o755)
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600)
	was := allowedRoots
	allowedRoots = []string{root}
	t.Cleanup(func() { allowedRoots = was })
	return root, outside
}

func TestAllowedRootsHoldThroughLinks(t *testing.T) {
	root, outside := limitTo(t)
	if err := os.Symlink(outside, filepath.Join(root, "out")); err != nil {
		t.Skip("links need permission here:", err)
	}
	os.Symlink(filepath.Join(outside, "not-yet"), filepath.Join(root, "dangling"))

	for _, p := range []string{"out/secret", "out/new-file", "out/new/folder", "dangling", "dangling/x"} {
		if got, err := resolvePath(filepath.Join(root, p)); err == nil {
			t.Errorf("%s resolved to %s", p, got)
		}
	}
	if _, err := resolvePath(filepath.Join(root, "new", "folder")); err != nil {
		t.Error("a new folder inside the root was refused:", err)
	}
	// Even with the check skipped, as if the link appeared after it.
	if _, err := fsOpen(filepath.Join(root, "out", "secret")); err == nil {
		t.Error("read through a link")
	}
	if err := fsMkdirAll(filepath.Join(root, "out", "made"), 0o755); err == nil {
		t.Error("made a folder through a link")
	}
	err := writeAtomic(filepath.Join(root, "out", "planted"), 0o644, func(w io.Writer) error { return nil })
	if err == nil {
		t.Error("wrote through a link")
	}
	if _, err := os.Stat(filepath.Join(outside, "planted")); err == nil {
		t.Error("a file appeared outside")
	}
	// Copying a folder doesn't pull in what a link inside it points at.
	src := filepath.Join(root, "folder")
	os.Mkdir(src, 0o755)
	os.Symlink(filepath.Join(outside, "secret"), filepath.Join(src, "link"))
	if err := copyTree(src, filepath.Join(root, "copied")); err == nil {
		if b, _ := os.ReadFile(filepath.Join(root, "copied", "link")); string(b) == "secret" {
			t.Error("copied a file from outside")
		}
	}
}

func TestAFailedWriteLeavesTheOldFile(t *testing.T) {
	for _, limited := range []bool{false, true} {
		dir := t.TempDir()
		if limited {
			dir, _ = limitTo(t)
		}
		dest := filepath.Join(dir, "report")
		os.WriteFile(dest, []byte("the good copy"), 0o644)
		err := writeAtomic(dest, 0o644, func(w io.Writer) error {
			w.Write([]byte("half"))
			return errors.New("the connection dropped")
		})
		got, _ := os.ReadFile(dest)
		left, _ := os.ReadDir(dir)
		if err == nil || string(got) != "the good copy" || len(left) != 1 {
			t.Fatalf("limited=%v: %v, %q, %d files", limited, err, got, len(left))
		}
		if err := writeAtomic(dest, 0o644, func(w io.Writer) error { _, err := w.Write([]byte("new")); return err }); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(dest); string(got) != "new" {
			t.Fatalf("%q", got)
		}
	}
}
