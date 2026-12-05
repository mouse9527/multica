//go:build windows

// This file belongs to the mouse9527/multica fork (not present upstream).
package main

import (
	"fmt"
	"os"
	"os/exec"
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

// autostartLauncherDetachedEnv marks the detached copy of the launcher so it
// does not detach again. It is cleared before the daemon is spawned.
const autostartLauncherDetachedEnv = "MULTICA_AUTOSTART_LAUNCHER_DETACHED"

// detachAutostartLauncher re-runs this `daemon autostart run` as a detached
// process with no console (the same creation flags the background daemon
// uses) and reports true once that copy has started; the caller then exits,
// so a console Windows opened for the launcher closes at once. The copy's raw
// output goes to the bounded daemon.err.log; its records go to daemon.log as
// usual. Under the hidden console this is one extra short-lived hop.
func detachAutostartLauncher(profile string) (bool, error) {
	if os.Getenv(autostartLauncherDetachedEnv) == "1" {
		_ = os.Unsetenv(autostartLauncherDetachedEnv)
		return false, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	errLogPath := daemonStderrLogPathForProfile(profile)
	if err := os.MkdirAll(filepath.Dir(errLogPath), 0o755); err != nil {
		return false, err
	}
	errLog, err := openBoundedErrLog(errLogPath)
	if err != nil {
		return false, err
	}
	defer errLog.Close()

	start := func(breakaway bool) error {
		c := exec.Command(exe, os.Args[1:]...)
		c.Env = append(os.Environ(), autostartLauncherDetachedEnv+"=1")
		c.Stdout = errLog
		c.Stderr = errLog
		c.SysProcAttr = daemonSysProcAttr(breakaway)
		if err := c.Start(); err != nil {
			return err
		}
		return c.Process.Release()
	}
	err = start(true)
	if isAccessDeniedSpawnErr(err) {
		err = start(false)
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
