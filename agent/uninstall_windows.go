//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// canUninstall: only the installed service, in its own folder. An agent run
// from anywhere else never deletes files around it.
func canUninstall() bool {
	exe, err := os.Executable()
	return err == nil && isWindowsService() && strings.EqualFold(filepath.Dir(exe), installDir)
}

func startUninstall() error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	script, err := uninstallPlan{System: system, Dir: installDir, Service: serviceName, Rule: "LANHub Agent", Wait: 3 * time.Second}.script()
	if err != nil {
		return err
	}
	// The older install command excluded the folder from Defender; undo that.
	script += ` & "` + filepath.Join(system, `WindowsPowerShell\v1.0\powershell.exe`) + `" -NoProfile -Command "Remove-MpPreference -ExclusionPath '` +
		installDir + `' -ExclusionProcess 'lanhub-agent.exe'"`
	return runDetached(system, script)
}

func runDetached(system, script string) error {
	cmd := exec.Command(filepath.Join(system, "cmd.exe"))
	cmd.Dir = system // not the folder being removed
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /d /s /c "` + script + `"`,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
