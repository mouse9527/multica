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
//   - a daemon of this profile that is already running is a success, not an
//     error, so a second launcher (the user's own scheduled task, a repeated
//     Run) exits 0 and leaves the running daemon alone; one that is still
//     starting is waited on until it is running or gone;
//   - a start that leaves no running daemon is retried with backoff for
//     autostartLoginRetryWindow, because at login the network or a proxy is
//     often not up yet and the daemon exits when startup cannot reach the
//     server;
//   - each outcome is appended to daemon.log, since the launcher's own
//     console has no window anyone could read.
//
// The launcher first hands its work to a detached copy of itself and exits
// (detachAutostartLauncher, Windows only). That matters for the fallback
// Run value without conhost, used when an install path is too long for the
// Run key's 260-character limit (windowsHiddenAutostartCommandWithin):
// Windows opens a console for it, and the console closes as soon as the
// first process exits.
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
	"unicode/utf16"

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
	// autostartLoginPollInterval paces the wait on a daemon that reports
	// "starting".
	autostartLoginPollInterval = 2 * time.Second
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
	autostartLoginDaemon = autostartDaemonHealth
	autostartLoginStart  = runDaemonBackground
	autostartLoginAuth   = requireDaemonAuth
	autostartLoginNow    = time.Now
	autostartLoginSleep  = time.Sleep
	autostartLoginDetach = detachAutostartLauncher
)

// Health states the launcher acts on; any other answer reads as "no daemon".
const (
	loginDaemonRunning  = "running"
	loginDaemonStarting = "starting"
)

func runDaemonAutostartRun(cmd *cobra.Command, _ []string) error {
	if err := requireHumanLocalDaemonCommand(cmd, "daemon autostart run"); err != nil {
		return err
	}
	profile := resolveProfile(cmd)
	logger := autostartLoginLogger(profile)
	// A launcher started without the hidden console owns a visible one;
	// hand the work to a detached copy and let the window close.
	if detached, err := autostartLoginDetach(profile); err != nil {
		logger.Warn("autostart: could not detach the launcher; continuing in this console", "error", err)
	} else if detached {
		return nil
	}
	err := startDaemonFromLogin(cmd, profile, logger)
	if err != nil {
		logger.Error("autostart: daemon not started", "error", err)
	}
	return err
}

// startDaemonFromLogin brings the profile's daemon to "running". A daemon
// that is starting — ours, or one another launcher spawned — is waited on
// until it is ready or gone, because a daemon can still exit after
// `daemon start` stops waiting for it (its readiness wait ends at 45s while
// startup continues). Whenever no daemon is left, the start is retried with
// backoff until autostartLoginRetryWindow ends.
func startDaemonFromLogin(cmd *cobra.Command, profile string, logger *slog.Logger) error {
	deadline := autostartLoginNow().Add(autostartLoginRetryWindow)
	delay := autostartLoginRetryInitialDelay
	for attempt := 1; ; attempt++ {
		pid, status := awaitLoginDaemon(profile, deadline)
		switch status {
		case loginDaemonRunning:
			logger.Info("autostart: daemon already running; nothing to start", "pid", pid)
			return nil
		case loginDaemonStarting:
			return fmt.Errorf("daemon (pid %d) is still starting after %s", pid, autostartLoginRetryWindow)
		}
		if err := autostartLoginAuth(profile); err != nil {
			return err
		}
		logger.Info("autostart: starting daemon", "attempt", attempt)
		err := autostartLoginStart(cmd)

		pid, status = awaitLoginDaemon(profile, deadline)
		switch status {
		case loginDaemonRunning:
			// Ours, or another launcher's that won the race for the
			// profile lock; either way the profile has its daemon.
			logger.Info("autostart: daemon running", "pid", pid)
			return nil
		case loginDaemonStarting:
			return fmt.Errorf("daemon (pid %d) is still starting after %s", pid, autostartLoginRetryWindow)
		}
		if err == nil {
			err = errors.New("the daemon exited before it was ready")
		}
		if autostartLoginNow().Add(delay).After(deadline) {
			return fmt.Errorf("daemon did not start within %s: %w", autostartLoginRetryWindow, err)
		}
		logger.Warn("autostart: daemon not running; retrying", "attempt", attempt, "retry_in", delay, "error", err)
		autostartLoginSleep(delay)
		delay = min(delay*2, autostartLoginRetryMaxDelay)
	}
}

// awaitLoginDaemon polls while the profile's daemon reports "starting" and
// returns the first other answer, or "starting" once deadline has passed.
func awaitLoginDaemon(profile string, deadline time.Time) (int, string) {
	for {
		pid, status := autostartLoginDaemon(profile)
		if status != loginDaemonStarting || !autostartLoginNow().Before(deadline) {
			return pid, status
		}
		autostartLoginSleep(autostartLoginPollInterval)
	}
}

// autostartDaemonHealth reports this profile's daemon PID and health status
// ("running" or "starting"), or an empty status when none answers. A daemon
// of another profile on the same port does not count (see
// daemonIdentityMismatch).
func autostartDaemonHealth(profile string) (int, string) {
	port := resolveHealthPort(profile)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	health := checkDaemonHealthOnPort(ctx, port)
	if !daemonAlive(health) || daemonIdentityMismatch(health, profile, port) != nil {
		return 0, ""
	}
	pid, _ := health["pid"].(float64)
	status, _ := health["status"].(string)
	return int(pid), status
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

// windowsRunCommandMaxLen is the longest Run value Windows documents as
// runnable: commands are limited to MAX_PATH (260) characters, which counts
// the terminating null.
const windowsRunCommandMaxLen = 259

// windowsHiddenAutostartCommandWithin renders the Run value and keeps it
// within windowsRunCommandMaxLen. The conhost launcher adds about 40
// characters to the old foreground command, so for a long install path it
// tries, in order:
//
//  1. conhost --headless with the executable as given;
//  2. the same with the executable's 8.3 short form (shortPath, empty when
//     the volume keeps no short names);
//  3. the executable started directly with `daemon autostart run`. This is
//     shorter than the old foreground command, so every install whose old
//     value fit can migrate. Windows opens a console for it, but the
//     launcher moves itself to a detached process at once
//     (detachAutostartLauncher), so the window only flashes and closing it
//     does not touch the daemon.
//
// When even the direct form does not fit nothing is returned: an entry
// Windows may skip at login must not be reported as enabled.
func windowsHiddenAutostartCommandWithin(conhost, exe, profile string, shortPath func(string) string) (string, error) {
	command := windowsHiddenAutostartCommand(conhost, exe, profile)
	if windowsCommandLen(command) <= windowsRunCommandMaxLen {
		return command, nil
	}
	if short := shortPath(exe); short != "" && short != exe {
		if c := windowsHiddenAutostartCommand(conhost, short, profile); windowsCommandLen(c) <= windowsRunCommandMaxLen {
			return c, nil
		}
	}
	direct := windowsDirectAutostartCommand(exe, profile)
	if windowsCommandLen(direct) <= windowsRunCommandMaxLen {
		return direct, nil
	}
	return "", fmt.Errorf("the login command for %s is %d characters, but Windows runs login (Run key) commands of at most %d; "+
		"install multica under a shorter path and run 'multica daemon autostart enable' again",
		exe, windowsCommandLen(direct), windowsRunCommandMaxLen)
}

// windowsDirectAutostartCommand is the Run value without the hidden console:
// the executable runs the launcher itself.
func windowsDirectAutostartCommand(exe, profile string) string {
	return windowsAutostartCommand(autostartSpec{Exe: exe, Args: windowsAutostartRunArgs(profile)})
}

// windowsCommandLen counts a command line the way Windows does, in UTF-16
// code units.
func windowsCommandLen(s string) int {
	return len(utf16.Encode([]rune(s)))
}
