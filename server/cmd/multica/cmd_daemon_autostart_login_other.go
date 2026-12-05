//go:build !windows

// This file belongs to the mouse9527/multica fork (not present upstream).
package main

// detachAutostartLauncher is Windows-only: no other platform registers
// `daemon autostart run` (see cmd_daemon_autostart_login.go).
func detachAutostartLauncher(string) (bool, error) { return false, nil }
