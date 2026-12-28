//go:build windows

package main

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// volumeTop is the drive (or network share) root path lives on.
func volumeTop(path string) string {
	return filepath.VolumeName(path) + `\`
}

func hideFile(path string) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_HIDDEN)
}
