// This file belongs to the mouse9527/multica fork (not present upstream).
package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

const (
	testConhost   = `C:\Windows\System32\conhost.exe`
	testWindowsEx = `C:\Users\Jane Doe\.local\bin\multica.exe`
)

func TestWindowsHiddenAutostartCommand(t *testing.T) {
	t.Parallel()

	got := windowsHiddenAutostartCommand(testConhost, testWindowsEx, "")
	want := `C:\Windows\System32\conhost.exe --headless "C:\Users\Jane Doe\.local\bin\multica.exe" daemon autostart run`
	if got != want {
		t.Errorf("default profile:\n got %s\nwant %s", got, want)
	}

	got = windowsHiddenAutostartCommand(testConhost, testWindowsEx, "my lab")
	want = `C:\Windows\System32\conhost.exe --headless "C:\Users\Jane Doe\.local\bin\multica.exe" daemon autostart run --profile "my lab"`
	if got != want {
		t.Errorf("named profile:\n got %s\nwant %s", got, want)
	}
}

// exeForCommandLen returns an unquoted executable path that makes the
// default-profile Run value exactly n characters long.
func exeForCommandLen(t *testing.T, n int) string {
	t.Helper()
	const stub = `C:\x.exe`
	pad := n - windowsCommandLen(windowsHiddenAutostartCommand(testConhost, stub, ""))
	if pad < 0 {
		t.Fatalf("cannot build a %d-character command", n)
	}
	return `C:\` + strings.Repeat("a", pad+1) + `.exe`
}

func TestWindowsHiddenAutostartCommandWithinLimit(t *testing.T) {
	t.Parallel()
	noShort := func(string) string { return "" }

	exe := exeForCommandLen(t, windowsRunCommandMaxLen)
	got, err := windowsHiddenAutostartCommandWithin(testConhost, exe, "", noShort)
	if err != nil || windowsCommandLen(got) != windowsRunCommandMaxLen {
		t.Fatalf("command at the limit: len=%d err=%v, want it accepted", windowsCommandLen(got), err)
	}

	exe = exeForCommandLen(t, windowsRunCommandMaxLen+1)
	if got, err := windowsHiddenAutostartCommandWithin(testConhost, exe, "", noShort); err == nil {
		t.Fatalf("command one over the limit accepted: %s", got)
	} else if !strings.Contains(err.Error(), "shorter path") {
		t.Errorf("error = %v, want it to tell the user what to do", err)
	}

	const short = `C:\MULTIC~1.EXE`
	got, err = windowsHiddenAutostartCommandWithin(testConhost, exe, "", func(p string) string {
		if p != exe {
			t.Errorf("short path asked for %q, want %q", p, exe)
		}
		return short
	})
	if err != nil || got != windowsHiddenAutostartCommand(testConhost, short, "") {
		t.Fatalf("over the limit with a short name: got %q err=%v, want the short-name command", got, err)
	}
}

// An install path the foreground value could still hold (here a 200-character
// path with spaces under a named profile) is migrated through its 8.3 name
// when the launcher command would be too long, and refused rather than
// written over the limit when the volume has no short names.
func TestWindowsLongInstallPathMigration(t *testing.T) {
	t.Parallel()

	dir := `C:\Program Files\` + strings.Repeat("Multica Agent Runtime ", 8)
	exe := dir[:200-len(`\multica.exe`)] + `\multica.exe`
	if len(exe) != 200 {
		t.Fatalf("test path is %d characters, want 200", len(exe))
	}
	legacy := windowsAutostartCommand(autostartSpec{Exe: exe, Args: autostartArgs("staging")})
	if windowsCommandLen(legacy) > windowsRunCommandMaxLen {
		t.Fatalf("legacy command is %d characters; the case needs one that fit", windowsCommandLen(legacy))
	}
	if direct := windowsHiddenAutostartCommand(testConhost, exe, "staging"); windowsCommandLen(direct) <= windowsRunCommandMaxLen {
		t.Fatalf("launcher command is %d characters; the case needs one over the limit", windowsCommandLen(direct))
	}

	const short = `C:\PROGRA~1\MULTIC~1\multica.exe`
	got, err := windowsHiddenAutostartCommandWithin(testConhost, exe, "staging", func(string) string { return short })
	if err != nil {
		t.Fatalf("migration with a short name: %v", err)
	}
	if want := windowsHiddenAutostartCommand(testConhost, short, "staging"); got != want {
		t.Errorf("migrated command = %q, want %q", got, want)
	}

	if got, err := windowsHiddenAutostartCommandWithin(testConhost, exe, "staging", func(string) string { return "" }); err == nil {
		t.Errorf("no short name: got %q, want an error instead of an over-long value", got)
	}
}

// The launcher subcommand the Run value names must exist and stay out of
// help output.
func TestDaemonAutostartRunCommandIsRegisteredHidden(t *testing.T) {
	t.Parallel()

	cmd, _, err := daemonAutostartCmd.Find([]string{"run"})
	if err != nil || cmd != daemonAutostartRunCmd {
		t.Fatalf("daemon autostart run not registered: cmd=%v err=%v", cmd, err)
	}
	if !cmd.Hidden {
		t.Error("daemon autostart run must be hidden")
	}
	if args := windowsAutostartRunArgs(""); strings.Join(args[:3], " ") != "daemon autostart run" {
		t.Errorf("Run value argv = %q, want it to start with daemon autostart run", args)
	}
}

// An installation registered by an older CLI holds the foreground command.
// It differs from the hidden launcher command, so the Windows writer's
// compare-and-set rewrites it, and `daemon start` reaches that writer for an
// enabled Multica entry. Both forms live under the same value name, so
// `autostart disable` deletes either.
func TestWindowsForegroundRunValueIsMigrated(t *testing.T) {
	legacy := windowsAutostartCommand(autostartSpec{Exe: testWindowsEx, Args: autostartArgs("")})
	current := windowsHiddenAutostartCommand(testConhost, testWindowsEx, "")
	if legacy == current {
		t.Fatalf("legacy and current Run values are identical: %s", legacy)
	}
	if strings.Contains(current, "--foreground") {
		t.Errorf("current Run value still starts the foreground daemon: %s", current)
	}
	if !strings.Contains(current, "--headless") {
		t.Errorf("current Run value does not use a headless console: %s", current)
	}

	t.Setenv("MULTICA_LAUNCHED_BY", "")
	writes := 0
	stubPlatform(t, stubAutostartPlatform{
		supported:      true,
		refreshAllowed: true,
		read: func(string) (autostartState, error) {
			return autostartState{
				Present:   true,
				Enabled:   true,
				Managed:   true,
				Mechanism: autostartMechanismWindowsRun,
				Command:   legacy,
			}, nil
		},
		write: func(string, autostartSpec) (autostartState, bool, error) {
			writes++
			return autostartState{}, true, nil
		},
	})
	syncDaemonAutostartDefault("", false)
	if writes != 1 {
		t.Fatalf("writeAutostart calls for an enabled legacy value = %d, want 1", writes)
	}
}

// loginHarness stubs the launcher's seams. status answers each health probe
// from the probe count and the number of starts so far; start returns the
// next queued error (nil once exhausted).
type loginHarness struct {
	status   func(probe, starts int) string
	startErr []error
	authErr  error

	probes int
	starts int
	sleeps []time.Duration
}

func newLoginHarness(t *testing.T, h *loginHarness) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(cli.TaskConfigRootEnv, "")

	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	origDaemon, origStart, origAuth := autostartLoginDaemon, autostartLoginStart, autostartLoginAuth
	origNow, origSleep := autostartLoginNow, autostartLoginSleep
	autostartLoginDaemon = func(string) (int, string) {
		h.probes++
		if h.status == nil {
			return 0, ""
		}
		status := h.status(h.probes, h.starts)
		if status == "" {
			return 0, ""
		}
		return 4242, status
	}
	autostartLoginStart = func(*cobra.Command) error {
		h.starts++
		if len(h.startErr) == 0 {
			return nil
		}
		err := h.startErr[0]
		h.startErr = h.startErr[1:]
		return err
	}
	autostartLoginAuth = func(string) error { return h.authErr }
	autostartLoginNow = func() time.Time { return now }
	autostartLoginSleep = func(d time.Duration) {
		h.sleeps = append(h.sleeps, d)
		now = now.Add(d)
	}
	t.Cleanup(func() {
		autostartLoginDaemon, autostartLoginStart, autostartLoginAuth = origDaemon, origStart, origAuth
		autostartLoginNow, autostartLoginSleep = origNow, origSleep
	})
}

func (h *loginHarness) run() error {
	return startDaemonFromLogin(&cobra.Command{}, "", autostartLoginLogger(""))
}

func (h *loginHarness) log(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(daemonLogPathForProfile(""))
	if err != nil {
		t.Fatalf("read daemon.log: %v", err)
	}
	return string(data)
}

// retryWaits drops the readiness polls and keeps the retry backoff.
func (h *loginHarness) retryWaits() []time.Duration {
	var out []time.Duration
	for _, d := range h.sleeps {
		if d != autostartLoginPollInterval {
			out = append(out, d)
		}
	}
	return out
}

// runningAfter answers "running" once n starts have happened, nothing before.
func runningAfter(n int) func(int, int) string {
	return func(_, starts int) string {
		if starts >= n {
			return loginDaemonRunning
		}
		return ""
	}
}

func TestAutostartLoginLeavesRunningDaemonAlone(t *testing.T) {
	h := &loginHarness{status: runningAfter(0)}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run with a daemon already up = %v, want nil", err)
	}
	if h.starts != 0 {
		t.Errorf("start calls = %d, want 0", h.starts)
	}
	if log := h.log(t); !strings.Contains(log, "already running") || !strings.Contains(log, "pid=4242") {
		t.Errorf("daemon.log does not record the skip:\n%s", log)
	}
}

func TestAutostartLoginStartsDaemon(t *testing.T) {
	h := &loginHarness{status: runningAfter(1)}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	if h.starts != 1 || len(h.sleeps) != 0 {
		t.Errorf("starts=%d sleeps=%v, want one start and no wait", h.starts, h.sleeps)
	}
	if log := h.log(t); !strings.Contains(log, "daemon running") {
		t.Errorf("daemon.log does not record the start:\n%s", log)
	}
}

// A daemon another launcher (the user's scheduled task) is still starting is
// waited on, not counted as a success and not started a second time.
func TestAutostartLoginWaitsForStartingDaemon(t *testing.T) {
	h := &loginHarness{status: func(probe, _ int) string {
		if probe < 3 {
			return loginDaemonStarting
		}
		return loginDaemonRunning
	}}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	if h.starts != 0 {
		t.Errorf("start calls = %d, want 0", h.starts)
	}
	if len(h.sleeps) != 2 || h.sleeps[0] != autostartLoginPollInterval {
		t.Errorf("waits = %v, want two readiness polls", h.sleeps)
	}
}

// The other launcher's daemon exits while starting: this launcher starts one.
func TestAutostartLoginStartsAfterStartingDaemonExits(t *testing.T) {
	h := &loginHarness{status: func(probe, starts int) string {
		switch {
		case starts > 0:
			return loginDaemonRunning
		case probe == 1:
			return loginDaemonStarting
		default:
			return ""
		}
	}}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	if h.starts != 1 {
		t.Errorf("start calls = %d, want 1", h.starts)
	}
}

// `daemon start` returns nil once its 45s readiness wait ends with the child
// still starting. If that daemon then exits (the network dropped before its
// runtimes registered), the launcher must notice and start again.
func TestAutostartLoginRetriesWhenSlowStartExits(t *testing.T) {
	h := &loginHarness{status: func(probe, starts int) string {
		switch {
		case starts >= 2:
			return loginDaemonRunning
		case starts == 1 && probe == 2:
			return loginDaemonStarting
		default:
			return ""
		}
	}}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	if h.starts != 2 {
		t.Errorf("start calls = %d, want 2", h.starts)
	}
	if got := h.retryWaits(); len(got) != 1 || got[0] != autostartLoginRetryInitialDelay {
		t.Errorf("retry waits = %v, want one %s", got, autostartLoginRetryInitialDelay)
	}
	if log := h.log(t); !strings.Contains(log, "exited before it was ready") {
		t.Errorf("daemon.log does not record the exit:\n%s", log)
	}
}

// Network not ready at login: the daemon child exits because its first sync
// cannot reach the server. The launcher waits and tries again.
func TestAutostartLoginRetriesUntilServerReachable(t *testing.T) {
	unreachable := errors.New("could not reach the Multica server")
	h := &loginHarness{status: runningAfter(3), startErr: []error{unreachable, unreachable}}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil after the third attempt", err)
	}
	if h.starts != 3 {
		t.Errorf("start calls = %d, want 3", h.starts)
	}
	want := []time.Duration{autostartLoginRetryInitialDelay, 2 * autostartLoginRetryInitialDelay}
	if got := h.retryWaits(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("retry waits = %v, want %v", got, want)
	}
	if log := h.log(t); strings.Count(log, "retrying") != 2 || !strings.Contains(log, "could not reach") {
		t.Errorf("daemon.log does not record both failed attempts:\n%s", log)
	}
}

func TestAutostartLoginGivesUpAfterRetryWindow(t *testing.T) {
	unreachable := errors.New("could not reach the Multica server")
	h := &loginHarness{}
	for i := 0; i < 100; i++ {
		h.startErr = append(h.startErr, unreachable)
	}
	newLoginHarness(t, h)

	err := h.run()
	if !errors.Is(err, unreachable) {
		t.Fatalf("run = %v, want the last start error", err)
	}
	var waited time.Duration
	for _, d := range h.sleeps {
		if d > autostartLoginRetryMaxDelay {
			t.Errorf("wait %s exceeds the %s cap", d, autostartLoginRetryMaxDelay)
		}
		waited += d
	}
	if waited > autostartLoginRetryWindow || waited < autostartLoginRetryWindow-autostartLoginRetryMaxDelay {
		t.Errorf("total wait = %s, want just under %s", waited, autostartLoginRetryWindow)
	}
	if h.starts != len(h.sleeps)+1 {
		t.Errorf("starts=%d waits=%d, want one more start than waits", h.starts, len(h.sleeps))
	}
}

// A daemon that never leaves "starting" is not reported as started.
func TestAutostartLoginReportsDaemonStuckStarting(t *testing.T) {
	h := &loginHarness{status: func(int, int) string { return loginDaemonStarting }}
	newLoginHarness(t, h)

	err := h.run()
	if err == nil || !strings.Contains(err.Error(), "still starting") {
		t.Fatalf("run = %v, want a still-starting error", err)
	}
	if h.starts != 0 {
		t.Errorf("start calls = %d, want 0", h.starts)
	}
}

// Two login entries race (the user's own scheduled task and the Run value):
// the loser's child fails on the profile lock, then the winner's daemon
// answers. The loser exits cleanly.
func TestAutostartLoginLosingRaceIsSuccess(t *testing.T) {
	h := &loginHarness{
		status:   runningAfter(1),
		startErr: []error{errors.New("daemon is already running or starting")},
	}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	if h.starts != 1 || len(h.sleeps) != 0 {
		t.Errorf("starts=%d waits=%v, want one start and no retry", h.starts, h.sleeps)
	}
}

func TestAutostartLoginDoesNotRetryMissingLogin(t *testing.T) {
	notLoggedIn := errors.New("you are not logged in")
	h := &loginHarness{authErr: notLoggedIn}
	newLoginHarness(t, h)

	if err := h.run(); !errors.Is(err, notLoggedIn) {
		t.Fatalf("run = %v, want the login error", err)
	}
	if h.starts != 0 || len(h.sleeps) != 0 {
		t.Errorf("starts=%d waits=%v, want neither", h.starts, h.sleeps)
	}
}

// The probe finds this profile's daemon through its published port record.
func TestAutostartRunningDaemonPIDReadsHealth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(cli.TaskConfigRootEnv, "")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "running", "profile": "", "pid": 4242})
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	if err := publishDaemonPort("", daemonPortRecord{Port: port, PID: 4242}); err != nil {
		t.Fatalf("publish port: %v", err)
	}

	pid, status := autostartDaemonHealth("")
	if pid != 4242 || status != loginDaemonRunning {
		t.Fatalf("autostartDaemonHealth = %d, %q; want 4242, running", pid, status)
	}
}
