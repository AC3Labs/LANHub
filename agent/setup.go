package main

// The double-click installer. The hub serves this same program named
// LANHub-Setup-<hub address>-<setup code>.exe; run under that name it installs
// itself and adds the computer to the hub (setup_windows.go). Installed that
// way, the agent also tells the hub its addresses now and then, so a new
// address from the router doesn't lose the computer.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// setupNamePattern must match setupFileName in the hub's agentsetup.go. A
// browser adds " (1)" to a second download of the same file.
var setupNamePattern = regexp.MustCompile(`(?i)^LANHub-Setup-([a-z2-7]+)-([a-z2-7]{16})(?: ?\(\d+\)| - Copy)?\.exe$`)

var safeHubHost = regexp.MustCompile(`^([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)

var b32 = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// isSetupName says the program was downloaded as an installer, even if its
// name has since been changed too much to read.
func isSetupName(path string) bool {
	return strings.HasPrefix(strings.ToLower(filepath.Base(path)), "lanhub-setup")
}

// parseSetupName reads the hub's address and the setup code from the name.
func parseSetupName(path string) (hub, code string, ok bool) {
	m := setupNamePattern.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		return "", "", false
	}
	raw, err := b32.DecodeString(strings.ToLower(m[1]))
	if err != nil || len(raw) < 2 || !safeHubHost.Match(raw[1:]) {
		return "", "", false
	}
	scheme := map[byte]string{'h': "http://", 's': "https://"}[raw[0]]
	if scheme == "" {
		return "", "", false
	}
	return scheme + string(raw[1:]), strings.ToLower(m[2]), true
}

// homeAddresses lists this computer's private IPv4 addresses (and
// Tailscale's), leaving out virtual adapters where their names say so.
func homeAddresses() []string {
	var out []string
	ifaces, _ := net.Interfaces()
	cgnat := net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
	for _, i := range ifaces {
		name := strings.ToLower(i.Name)
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.Contains(name, "vethernet") ||
			strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if ip := n.IP.To4(); ip != nil && (ip.IsPrivate() || cgnat.Contains(ip)) {
				out = append(out, ip.String())
			}
		}
	}
	slices.Sort(out)
	return out
}

var hubClient = &http.Client{Timeout: 45 * time.Second}

func postHub(url string, body, answer any) error {
	raw, _ := json.Marshal(body)
	resp, err := hubClient.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode >= 300 {
		var e struct{ Message string }
		if json.Unmarshal(got, &e) == nil && e.Message != "" {
			return errors.New(e.Message)
		}
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	if answer == nil {
		return nil
	}
	return json.Unmarshal(got, answer)
}

type enrolled struct {
	Name      string `json:"name"`
	Reachable bool   `json:"reachable"`
}

func enroll(hub, code, name, osName string, cfg *Config) (enrolled, error) {
	var out enrolled
	err := postHub(hub+"/agent/enroll", map[string]any{
		"code": code, "name": name, "os": osName, "port": cfg.Port, "token": cfg.Token, "addresses": homeAddresses(),
	}, &out)
	return out, err
}

// checkinSignature must match checkinSignature in the hub's agentsetup.go.
func checkinSignature(token string, at int64, port int, addresses []string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("lanhub-checkin\n" + strconv.FormatInt(at, 10) + "\n" + strconv.Itoa(port) + "\n" + strings.Join(addresses, ",")))
	return hex.EncodeToString(mac.Sum(nil))
}

func checkin(cfg *Config) error {
	at, addresses := time.Now().Unix(), homeAddresses()
	return postHub(cfg.HubURL+"/agent/checkin", map[string]any{
		"time": at, "port": cfg.Port, "addresses": addresses,
		"signature": checkinSignature(cfg.Token, at, cfg.Port, addresses),
	}, nil)
}

// keepCheckingIn runs for as long as the agent does. Failures are quiet: the
// hub may simply be off.
func keepCheckingIn(cfg *Config) {
	for {
		checkin(cfg)
		time.Sleep(5 * time.Minute)
	}
}
