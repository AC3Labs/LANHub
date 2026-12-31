//go:build !windows

package main

// The double-click installer is for Windows; elsewhere the one-line install
// command is used.
func runSetupIfInstaller() bool { return false }
