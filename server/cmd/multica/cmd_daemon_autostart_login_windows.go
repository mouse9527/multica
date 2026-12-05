//go:build windows

// This file belongs to the mouse9527/multica fork (not present upstream).
package main

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// windowsLoginRunCommand is the Run value registered for a profile: the
// hidden-console launcher described in cmd_daemon_autostart_login.go. Only
// the executable comes from spec; its foreground argv is the macOS/Linux
// registration. conhost.exe is addressed by its full System32 path because
// the Run key does not expand environment variables in a REG_SZ value.
func windowsLoginRunCommand(profile string, spec autostartSpec) (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", fmt.Errorf("resolve the Windows system directory: %w", err)
	}
	return windowsHiddenAutostartCommand(filepath.Join(system, "conhost.exe"), spec.Exe, profile), nil
}
