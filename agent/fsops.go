package main

import (
	"io"
	"os"
	"path/filepath"
)

// copyTree recursively copies a directory (like Python's shutil.copytree),
// preserving each file's modification time.
func copyTree(source, destination string) error {
	return filepath.Walk(source, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(source, p)
		if err != nil {
			return err
		}

		target := filepath.Join(destination, rel)

		if info.IsDir() {
			return fsMkdirAll(target, info.Mode())
		}

		return copyFile(p, target, info)
	})
}

func copyFile(source, destination string, info os.FileInfo) error {
	if err := fsMkdirAll(filepath.Dir(destination), 0755); err != nil {
		return err
	}

	src, err := fsOpen(source)
	if err != nil {
		return err
	}
	defer src.Close()

	if err := writeAtomic(destination, info.Mode(), func(dst io.Writer) error {
		_, err := io.Copy(dst, src)
		return err
	}); err != nil {
		return err
	}
	fsChtimes(destination, info.ModTime())
	return nil
}
