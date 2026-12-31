package main

import "testing"

func TestParseSetupName(t *testing.T) {
	enc := b32.EncodeToString([]byte("h192.168.1.20:8949"))
	for _, name := range []string{"LANHub-Setup-" + enc + "-abcdefgh23456723.exe", "lanhub-setup-" + enc + "-ABCDEFGH23456723 (2).EXE"} {
		hub, code, ok := parseSetupName("/x/" + name)
		if !ok || hub != "http://192.168.1.20:8949" || code != "abcdefgh23456723" {
			t.Fatalf("%s: %q %q %v", name, hub, code, ok)
		}
	}
	bad := b32.EncodeToString([]byte("hevil.example/path"))
	for _, name := range []string{"lanhub-agent.exe", "LANHub-Setup.exe", "LANHub-Setup-" + bad + "-abcdefgh23456723.exe"} {
		if _, _, ok := parseSetupName(name); ok {
			t.Fatal("accepted " + name)
		}
	}
}
