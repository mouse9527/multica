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
// registration. The value is kept within the Run key's length limit (see
// windowsHiddenAutostartCommandWithin). conhost.exe is addressed by its full
// System32 path because the Run key does not expand environment variables in
// a REG_SZ value.
func windowsLoginRunCommand(profile string, spec autostartSpec) (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", fmt.Errorf("resolve the Windows system directory: %w", err)
	}
	return windowsHiddenAutostartCommandWithin(filepath.Join(system, "conhost.exe"), spec.Exe, profile, windowsShortPath)
}

// windowsShortPath returns the 8.3 form of an existing path, or "" when the
// volume keeps no short names (GetShortPathName then returns the path as is).
func windowsShortPath(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	n, err := windows.GetShortPathName(p, nil, 0)
	if err != nil || n == 0 {
		return ""
	}
	buf := make([]uint16, n)
	n, err = windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		return ""
	}
	if short := windows.UTF16ToString(buf[:n]); short != path {
		return short
	}
	return ""
}
