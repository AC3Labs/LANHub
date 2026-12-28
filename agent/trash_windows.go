//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// volumeTop is the drive (or network share) root path lives on.
func volumeTop(path string) string {
	return filepath.VolumeName(path) + `\`
}

// prepareBin makes the bin, hidden and closed to other users: folders made
// at the top of a drive are otherwise writable by anyone signed in, who
// could swap what gets restored. One that someone else made isn't used.
// Files moved in keep their own permissions.
func prepareBin(bin string) error {
	err := os.Mkdir(bin, 0700)
	if err != nil && !os.IsExist(err) {
		return err
	}
	created := err == nil

	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if !created {
		info, err := os.Lstat(bin)
		if err != nil {
			return err
		}
		sd, err := windows.GetNamedSecurityInfo(bin, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		owner, _, err := sd.Owner()
		if err != nil {
			return err
		}
		trusted := owner.Equals(me.User.Sid) || owner.IsWellKnown(windows.WinLocalSystemSid) || owner.IsWellKnown(windows.WinBuiltinAdministratorsSid)
		if !info.IsDir() || !trusted {
			return fmt.Errorf("%s belongs to someone else", bin)
		}
		return nil
	}

	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + me.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(bin, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		os.Remove(bin)
		return err
	}
	if p, err := windows.UTF16PtrFromString(bin); err == nil {
		windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_HIDDEN)
	}
	return nil
}

// fileKey identifies a file that has more than one name. Windows doesn't
// say so in a folder listing, and hard links are rare there.
type fileKey struct{ dev, ino uint64 }

func hardLink(os.FileInfo) (fileKey, bool) { return fileKey{}, false }

// driveOf: folders mounted from other drives are links on Windows, and links
// are never followed.
func driveOf(string) uint64 { return 0 }

// cloudOnly reports a placeholder whose contents aren't on this disk.
func cloudOnly(info os.FileInfo) bool {
	const offline, recallOnOpen, recallOnRead = 0x1000, 0x40000, 0x400000
	d, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(offline|recallOnOpen|recallOnRead) != 0
}
