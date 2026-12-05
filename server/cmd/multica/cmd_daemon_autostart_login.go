// This file belongs to the mouse9527/multica fork (not present upstream).
package main

// Windows login launcher for boot autostart (M-564).
//
// Upstream registers `multica daemon start --foreground` in the HKCU Run key.
// multica.exe is a console program, so Windows opens a console for it at
// login — with Windows Terminal as the default terminal that is a visible
// Terminal window, the daemon lives inside it, and closing the window ends
// the daemon. Its logs go to that window, not to daemon.log, so nothing is
// left behind to explain the exit.
//
// The Run value therefore starts a hidden launcher instead:
//
//	<System32>\conhost.exe --headless "<multica.exe>" daemon autostart run [--profile <name>]
//
// conhost.exe started explicitly hosts its client in its own console rather
// than handing it to the default terminal, and --headless gives that console
// no window. `daemon autostart run` then does what `daemon start` does — it
// spawns the detached background daemon, which writes daemon.log and
// daemon.err.log — with three differences that matter for a login entry:
//
//   - a daemon of this profile that is already running (or starting) is a
//     success, not an error, so a second launcher (the user's own scheduled
//     task, a repeated Run) exits 0 and leaves the running daemon alone;
//   - a failed start is retried with backoff for autostartLoginRetryWindow,
//     because at login the network or a proxy is often not up yet and the
//     daemon exits when its first workspace sync cannot reach the server;
//   - each outcome is appended to daemon.log, since the launcher's own
//     console has no window anyone could read.
//
// Missing credentials are not retried: they need `multica login`, not time.
//
// macOS and Linux keep the upstream foreground registration; their
// supervisors (launchd, systemd) own a single long-lived process and do
// their own restarts.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
)

// Retry policy for a login start that fails. The first retry comes quickly
// (Wi-Fi joining, a proxy client starting next to us), later ones back off to
// once a minute, and the launcher gives up after the window so a permanent
// failure such as a revoked token does not leave it running all day.
const (
	autostartLoginRetryInitialDelay = 10 * time.Second
	autostartLoginRetryMaxDelay     = time.Minute
	autostartLoginRetryWindow       = 30 * time.Minute
)

var daemonAutostartRunCmd = &cobra.Command{
	Use:    "run",
	Short:  "Start the daemon from a login entry (used by Windows autostart)",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE:   runDaemonAutostartRun,
}

func init() {
	daemonAutostartCmd.AddCommand(daemonAutostartRunCmd)
}

// Seams for tests: the launcher's view of the running daemon, the start
// itself, the credential check, and time.
var (
	autostartLoginRunningPID = autostartRunningDaemonPID
	autostartLoginStart      = runDaemonBackground
	autostartLoginAuth       = requireDaemonAuth
	autostartLoginNow        = time.Now
	autostartLoginSleep      = time.Sleep
)

func runDaemonAutostartRun(cmd *cobra.Command, _ []string) error {
	if err := requireHumanLocalDaemonCommand(cmd, "daemon autostart run"); err != nil {
		return err
	}
	profile := resolveProfile(cmd)
	logger := autostartLoginLogger(profile)
	err := startDaemonFromLogin(cmd, profile, logger)
	if err != nil {
		logger.Error("autostart: daemon not started", "error", err)
	}
	return err
}

// startDaemonFromLogin starts the profile's background daemon unless one is
// already up, retrying failed starts until autostartLoginRetryWindow ends.
func startDaemonFromLogin(cmd *cobra.Command, profile string, logger *slog.Logger) error {
	deadline := autostartLoginNow().Add(autostartLoginRetryWindow)
	delay := autostartLoginRetryInitialDelay
	for attempt := 1; ; attempt++ {
		if pid, ok := autostartLoginRunningPID(profile); ok {
			logger.Info("autostart: daemon already running; nothing to start", "pid", pid)
			return nil
		}
		if err := autostartLoginAuth(profile); err != nil {
			return err
		}
		logger.Info("autostart: starting daemon", "attempt", attempt)
		err := autostartLoginStart(cmd)
		if err == nil {
			// runDaemonBackground also returns nil for a daemon that is
			// still starting when its readiness wait ends; that daemon keeps
			// running and reports its own outcome in daemon.log.
			pid, _ := autostartLoginRunningPID(profile)
			logger.Info("autostart: daemon started", "pid", pid)
			return nil
		}
		// Another launcher may have won the race for the profile lock.
		if pid, ok := autostartLoginRunningPID(profile); ok {
			logger.Info("autostart: daemon already running; nothing to start", "pid", pid)
			return nil
		}
		if autostartLoginNow().Add(delay).After(deadline) {
			return fmt.Errorf("daemon did not start within %s: %w", autostartLoginRetryWindow, err)
		}
		logger.Warn("autostart: daemon start failed; retrying", "attempt", attempt, "retry_in", delay, "error", err)
		autostartLoginSleep(delay)
		delay = min(delay*2, autostartLoginRetryMaxDelay)
	}
}

// autostartRunningDaemonPID reports the PID of this profile's daemon when one
// answers its health endpoint as running or starting. A daemon of another
// profile on the same port does not count (see daemonIdentityMismatch).
func autostartRunningDaemonPID(profile string) (int, bool) {
	port := resolveHealthPort(profile)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	health := checkDaemonHealthOnPort(ctx, port)
	if !daemonAlive(health) || daemonIdentityMismatch(health, profile, port) != nil {
		return 0, false
	}
	pid, _ := health["pid"].(float64)
	return int(pid), true
}

// autostartLoginLogger writes launcher records to the profile's daemon.log.
func autostartLoginLogger(profile string) *slog.Logger {
	return slog.New(slog.NewTextHandler(appendFileWriter{path: daemonLogPathForProfile(profile)}, nil))
}

// appendFileWriter appends each write to path and closes the file again.
// The running daemon rotates daemon.log by renaming it, and on Windows an
// open handle without FILE_SHARE_DELETE would block that rename, so the
// launcher never keeps the file open between records. slog hands over one
// whole record per Write.
type appendFileWriter struct{ path string }

func (w appendFileWriter) Write(p []byte) (int, error) {
	if w.path == "" {
		return 0, errors.New("no daemon log path")
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := f.Write(p)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return n, err
}

// windowsAutostartRunArgs is the multica argv the Windows Run value hands to
// the hidden console.
func windowsAutostartRunArgs(profile string) []string {
	args := []string{"daemon", "autostart", "run"}
	if profile != "" {
		args = append(args, "--profile", profile)
	}
	return args
}

// windowsHiddenAutostartCommand renders the Run value for a profile: conhost
// with --headless, then the multica command line. conhost re-quotes the
// arguments after its own options when it builds the client command line, so
// each one is quoted here exactly once, by the CRT rules.
func windowsHiddenAutostartCommand(conhost, exe, profile string) string {
	args := append([]string{"--headless", exe}, windowsAutostartRunArgs(profile)...)
	return windowsAutostartCommand(autostartSpec{Exe: conhost, Args: args})
}
