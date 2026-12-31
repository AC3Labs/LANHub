//go:build !windows

package main

// Removing a Linux agent still takes the steps in the README.
func canUninstall() bool { return false }

func startUninstall() error { return nil }
