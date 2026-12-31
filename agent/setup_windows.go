//go:build windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const installDir = `C:\LANHub-Agent`

// runSetupIfInstaller handles a double-click on LANHub-Setup-….exe.
func runSetupIfInstaller() bool {
	self, err := os.Executable()
	if err != nil || !isSetupName(self) {
		return false
	}
	hub, code, ok := parseSetupName(self)
	if !ok {
		say("This installer's file name was changed, so it no longer knows where your LANHub is.\n\nDownload it again from LANHub and open it without renaming it.", windows.MB_ICONWARNING)
		return true
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		// Ask Windows for permission and start again with it.
		verb, _ := windows.UTF16PtrFromString("runas")
		file, _ := windows.UTF16PtrFromString(self)
		if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			say("LANHub needs your permission to install.\n\nOpen the installer again and click Yes when Windows asks.", windows.MB_ICONWARNING)
		}
		return true
	}
	if say("Add this computer to your LANHub at "+hub+"?\n\nYou'll then be able to see and manage its files from LANHub. Only say Yes if this is your own LANHub.",
		windows.MB_YESNO|windows.MB_ICONQUESTION) != 6 { // IDYES
		return true
	}
	fmt.Println("Setting up LANHub. This takes under a minute, please leave this window open...")
	got, err := install(self, hub, code)
	switch {
	case err != nil:
		say("This computer wasn't added.\n\n"+err.Error(), windows.MB_ICONERROR)
	case !got.Reachable:
		say("\""+got.Name+"\" was added, but your LANHub can't reach it yet.\n\nCheck that both are on the same home network. It will appear as online once it can be reached.", windows.MB_ICONWARNING)
	default:
		say("Done! \""+got.Name+"\" is now in your LANHub.\n\nYou can close everything and delete the installer.", windows.MB_ICONINFORMATION)
	}
	return true
}

func say(text string, flags uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	title, _ := windows.UTF16PtrFromString("LANHub Setup")
	answer, _ := windows.MessageBox(0, t, title, flags|windows.MB_SETFOREGROUND)
	return answer
}

func install(self, hub, code string) (enrolled, error) {
	var none enrolled
	// Make sure the hub is there before changing anything.
	resp, err := hubClient.Get(hub + "/healthz")
	if err != nil {
		return none, fmt.Errorf("Can't reach your LANHub at %s. Check that it's switched on and that this computer is on the same network.", hub)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return none, fmt.Errorf("%s didn't answer like a LANHub.", hub)
	}

	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return none, err
	}
	if err := protectFolder(installDir); err != nil {
		return none, err
	}
	if err := stopAgentService(); err != nil {
		return none, err
	}
	exe := filepath.Join(installDir, "lanhub-agent.exe")
	if err := copyProgram(self, exe); err != nil {
		return none, fmt.Errorf("Couldn't copy the program into place: %v", err)
	}
	cfg, err := saveSetupConfig(filepath.Join(installDir, "config.json"), hub)
	if err != nil {
		return none, err
	}

	hidden("netsh", "advfirewall", "firewall", "delete", "rule", "name=LANHub Agent")
	if err := hidden("netsh", "advfirewall", "firewall", "add", "rule", "name=LANHub Agent", "dir=in", "action=allow",
		"protocol=TCP", "localport="+strconv.Itoa(cfg.Port), "remoteip=localsubnet", "profile=any"); err != nil {
		return none, fmt.Errorf("Couldn't let LANHub through the Windows firewall: %v", err)
	}
	if err := startAgentService(exe); err != nil {
		return none, fmt.Errorf("The LANHub service didn't start: %v", err)
	}
	time.Sleep(2 * time.Second)

	name, err := os.Hostname()
	if err != nil || name == "" {
		name = "Windows computer"
	}
	return enroll(hub, code, name, "windows", cfg)
}

// protectFolder lets only SYSTEM and administrators read or change the
// agent's folder: it holds the token, and the agent runs as SYSTEM.
func protectFolder(path string) error {
	steps := [][]string{
		{path, "/setowner", "*S-1-5-32-544", "/T", "/C", "/Q"},
		{path, "/reset", "/Q"},
		{path, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F", "/Q"},
	}
	if entries, _ := os.ReadDir(path); len(entries) > 0 {
		steps = append(steps, []string{path + `\*`, "/reset", "/T", "/C", "/Q"})
	}
	for _, s := range steps {
		if err := hidden("icacls.exe", s...); err != nil {
			return fmt.Errorf("Couldn't lock down %s: %v", path, err)
		}
	}
	return nil
}

func hidden(name string, args ...string) error {
	// Full paths, so nothing planted next to the installer runs instead.
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(sys, name), args...)
	if filepath.Ext(name) == "" {
		cmd = exec.Command(filepath.Join(sys, name+".exe"), args...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

// saveSetupConfig writes config.json, keeping the token and settings of an
// agent that's already here.
func saveSetupConfig(path, hub string) (*Config, error) {
	values := map[string]any{"token": "", "host": "0.0.0.0", "port": 8765}
	old, err := loadConfig(path)
	if raw, readErr := os.ReadFile(path); readErr == nil && err == nil {
		json.Unmarshal(raw, &values)
	}
	if err != nil || len(old.Token) < 32 || old.Token == "REPLACE_WITH_A_LONG_RANDOM_TOKEN" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		values["token"] = hex.EncodeToString(b)
	}
	values["hub_url"] = hub
	// The one-click setup adds the computer over plain HTTP, as Add by hand
	// does by default.
	values["cert_file"], values["key_file"] = "", ""
	out, _ := json.MarshalIndent(values, "", "  ")
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		return nil, err
	}
	return loadConfig(path)
}

func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// stopAgentService stops an agent that's already installed and waits until
// its program file can be replaced.
func stopAgentService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil // not installed
	}
	defer s.Close()
	s.Control(svc.Stop)
	for range 40 {
		st, err := s.Query()
		if err == nil && st.State == svc.Stopped {
			time.Sleep(time.Second)
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("The LANHub agent already on this computer wouldn't stop. Restart the computer and open the installer again.")
}

// startAgentService creates the service, or points the one that's there at
// exe, and starts it.
func startAgentService(exe string) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		// installService registers the running program, so run the copy.
		cmd := exec.Command(exe, "install")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Run()
	}
	defer s.Close()
	conf, err := s.Config()
	if err != nil {
		return err
	}
	conf.BinaryPathName = syscall.EscapeArg(exe)
	conf.StartType = mgr.StartAutomatic
	if err := s.UpdateConfig(conf); err != nil {
		return err
	}
	return s.Start()
}
