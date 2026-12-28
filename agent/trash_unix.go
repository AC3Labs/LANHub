//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// volumeTop is the mount point path lives on.
func volumeTop(path string) string {
	dev := func(p string) (uint64, bool) {
		info, err := os.Lstat(p)
		if err != nil {
			return 0, false
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return 0, false
		}
		return uint64(st.Dev), true
	}
	dir := filepath.Dir(path)
	want, ok := dev(dir)
	for ok {
		up := filepath.Dir(dir)
		if d, got := dev(up); up == dir || !got || d != want {
			break
		}
		dir = up
	}
	return dir
}

// prepareBin makes the bin, private to the agent. One that someone else
// made (or a link put in its place) isn't used: they could swap what gets
// restored.
func prepareBin(bin string) error {
	if err := os.Mkdir(bin, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(bin)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("%s belongs to someone else", bin)
	}
	return os.Chmod(bin, 0700)
}
