//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"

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
