//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Runs the real command line on a throwaway folder, with a service and a
// firewall rule that don't exist.
func TestUninstallScriptRemovesOnlyItsFolder(t *testing.T) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for _, trash := range []string{"[]", `[{"id":"a"}]`} {
		top := t.TempDir()
		dir := filepath.Join(top, "Agent Folder")
		os.MkdirAll(filepath.Join(dir, "certs"), 0o755)
		for name, body := range map[string]string{"lanhub-agent.exe": "x", "config.json": "{}", "trash.json": trash, `certs\a.key`: "k"} {
			os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)
		}
		os.WriteFile(filepath.Join(top, "neighbour.txt"), []byte("stay"), 0o600)
		script, err := uninstallPlan{System: system, Dir: dir, Service: "LANHubTestNoSuchService", Rule: "LANHub test no such rule", Wait: time.Second}.script()
		if err != nil {
			t.Fatal(err)
		}
		if err := runDetached(system, script); err != nil {
			t.Fatal(err)
		}
		time.Sleep(8 * time.Second)
		left, _ := os.ReadDir(dir)
		if trash == "[]" {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("folder still there: %v", left)
			}
		} else if len(left) != 1 || left[0].Name() != "trash.json" {
			t.Fatalf("should keep just the recycle bin list: %v", left)
		}
		if _, err := os.Stat(filepath.Join(top, "neighbour.txt")); err != nil {
			t.Fatal("removed something outside its folder")
		}
	}
}
