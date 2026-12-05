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

// loginHarness stubs the launcher's seams. running is consulted on every
// health probe; start returns the next queued error (nil once exhausted).
type loginHarness struct {
	running  func(call int) bool
	startErr []error
	authErr  error

	probes int
	starts int
	sleeps []time.Duration
	logDir string
}

func newLoginHarness(t *testing.T, h *loginHarness) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(cli.TaskConfigRootEnv, "")
	h.logDir = daemonDirForProfile("")

	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	origPID, origStart, origAuth := autostartLoginRunningPID, autostartLoginStart, autostartLoginAuth
	origNow, origSleep := autostartLoginNow, autostartLoginSleep
	autostartLoginRunningPID = func(string) (int, bool) {
		h.probes++
		if h.running != nil && h.running(h.probes) {
			return 4242, true
		}
		return 0, false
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
		autostartLoginRunningPID, autostartLoginStart, autostartLoginAuth = origPID, origStart, origAuth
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

func TestAutostartLoginLeavesRunningDaemonAlone(t *testing.T) {
	h := &loginHarness{running: func(int) bool { return true }}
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
	h := &loginHarness{running: func(call int) bool { return call > 1 }}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil", err)
	}
	if h.starts != 1 || len(h.sleeps) != 0 {
		t.Errorf("starts=%d sleeps=%v, want one start and no wait", h.starts, h.sleeps)
	}
	if log := h.log(t); !strings.Contains(log, "daemon started") {
		t.Errorf("daemon.log does not record the start:\n%s", log)
	}
}

// Network not ready at login: the daemon child exits because its first sync
// cannot reach the server. The launcher waits and tries again.
func TestAutostartLoginRetriesUntilServerReachable(t *testing.T) {
	unreachable := errors.New("could not reach the Multica server")
	h := &loginHarness{startErr: []error{unreachable, unreachable}}
	newLoginHarness(t, h)

	if err := h.run(); err != nil {
		t.Fatalf("run = %v, want nil after the third attempt", err)
	}
	if h.starts != 3 {
		t.Errorf("start calls = %d, want 3", h.starts)
	}
	want := []time.Duration{autostartLoginRetryInitialDelay, 2 * autostartLoginRetryInitialDelay}
	if len(h.sleeps) != len(want) || h.sleeps[0] != want[0] || h.sleeps[1] != want[1] {
		t.Errorf("waits = %v, want %v", h.sleeps, want)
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

// Two login entries race (the user's own scheduled task and the Run value):
// the loser's child fails on the profile lock, then the winner's daemon
// answers. The loser exits cleanly.
func TestAutostartLoginLosingRaceIsSuccess(t *testing.T) {
	h := &loginHarness{
		running:  func(call int) bool { return call > 1 },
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

	pid, ok := autostartRunningDaemonPID("")
	if !ok || pid != 4242 {
		t.Fatalf("autostartRunningDaemonPID = %d, %v; want 4242, true", pid, ok)
	}
}
