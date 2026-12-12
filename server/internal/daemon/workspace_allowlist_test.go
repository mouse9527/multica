// This file belongs to the mouse9527/multica fork (not present upstream).
// M-822 / mouse9527/multica#282: tests for the daemon workspace allowlist.

package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

func TestParseWorkspaceAllowlist(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{"", nil},
		{"  , ,\n", nil},
		{"ws-1", []string{"ws-1"}},
		{"ws-1,ws-2", []string{"ws-1", "ws-2"}},
		{" ws-1 , ws-2\tws-3\nws-1 ", []string{"ws-1", "ws-2", "ws-3"}},
	}
	for _, tc := range cases {
		if got := ParseWorkspaceAllowlist(tc.raw); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ParseWorkspaceAllowlist(%q) = %#v, want %#v", tc.raw, got, tc.want)
		}
	}
}

// syncBuffer is a goroutine-safe log sink: the sync under test may log from
// helper goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) count(substr string) int {
	return strings.Count(b.String(), substr)
}

// newAllowlistFixture returns a daemon wired to a fake server that lists
// three workspaces, with one installed agent so registration has a payload.
func newAllowlistFixture(t *testing.T, allowlist []string) (*batchFixture, *syncBuffer) {
	t.Helper()
	fx := newBatchFixture(t)
	logs := &syncBuffer{}
	fx.daemon.logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	fx.daemon.cfg.Agents = map[string]AgentEntry{"codex": {Path: "/fake/codex"}}
	fx.daemon.workspaceAllowlist = newWorkspaceAllowlist(allowlist)
	stubAgentProbe(t, map[string]AgentEntry{"codex": {Path: "/fake/codex"}})
	fx.setWorkspaces(
		WorkspaceInfo{ID: "ws-1", Name: "one"},
		WorkspaceInfo{ID: "ws-2", Name: "two"},
		WorkspaceInfo{ID: "ws-3", Name: "three"},
	)
	return fx, logs
}

func trackedWorkspaceIDs(d *Daemon) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ids []string
	for id := range d.workspaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func TestWorkspaceAllowlist_UnsetRegistersEveryWorkspace(t *testing.T) {
	fx, logs := newAllowlistFixture(t, nil)
	if err := fx.daemon.syncWorkspacesFromAPI(context.Background(), false); err != nil {
		t.Fatalf("syncWorkspacesFromAPI: %v", err)
	}
	if got, want := trackedWorkspaceIDs(fx.daemon), []string{"ws-1", "ws-2", "ws-3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	for _, id := range []string{"ws-1", "ws-2", "ws-3"} {
		if _, calls := fx.registrationFor(id); calls != 1 {
			t.Errorf("register calls for %s = %d, want 1", id, calls)
		}
	}
	if n := logs.count("workspace allowlist"); n != 0 {
		t.Errorf("allowlist log lines = %d with no allowlist, want 0", n)
	}
}

func TestWorkspaceAllowlist_RegistersOnlyListedWorkspaces(t *testing.T) {
	fx, logs := newAllowlistFixture(t, []string{"ws-2"})
	for round := 0; round < 2; round++ {
		if err := fx.daemon.syncWorkspacesFromAPI(context.Background(), false); err != nil {
			t.Fatalf("syncWorkspacesFromAPI round %d: %v", round, err)
		}
	}
	if got, want := trackedWorkspaceIDs(fx.daemon), []string{"ws-2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	for _, id := range []string{"ws-1", "ws-3"} {
		if _, calls := fx.registrationFor(id); calls != 0 {
			t.Errorf("register calls for excluded %s = %d, want 0", id, calls)
		}
	}
	if _, calls := fx.registrationFor("ws-2"); calls != 1 {
		t.Errorf("register calls for ws-2 = %d, want 1", calls)
	}
	// One info line for the whole run, not one per sync round.
	if n := logs.count("skipping workspaces outside the allowlist"); n != 1 {
		t.Errorf("skip log lines = %d, want 1; logs:\n%s", n, logs)
	}
	if !strings.Contains(logs.String(), "skipped=2") {
		t.Errorf("skip log does not name the skipped count; logs:\n%s", logs)
	}
	if n := logs.count("not a member of"); n != 0 {
		t.Errorf("unexpected unknown-workspace warning; logs:\n%s", logs)
	}
}

func TestWorkspaceAllowlist_UnknownIDWarnsAndContinues(t *testing.T) {
	fx, logs := newAllowlistFixture(t, []string{"ws-gone", "ws-3"})
	if err := fx.daemon.syncWorkspacesFromAPI(context.Background(), false); err != nil {
		t.Fatalf("syncWorkspacesFromAPI: %v", err)
	}
	if got, want := trackedWorkspaceIDs(fx.daemon), []string{"ws-3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked = %v, want %v", got, want)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "not a member of") || !strings.Contains(out, "ws-gone") {
		t.Errorf("expected a warning naming ws-gone; logs:\n%s", out)
	}
}

func TestWorkspaceAllowlist_EmptyAfterFilterFails(t *testing.T) {
	fx, _ := newAllowlistFixture(t, []string{"ws-gone"})
	err := fx.daemon.syncWorkspacesFromAPI(context.Background(), false)
	if !errors.Is(err, errNoAllowlistedWorkspaces) {
		t.Fatalf("syncWorkspacesFromAPI err = %v, want errNoAllowlistedWorkspaces", err)
	}
	if !strings.Contains(err.Error(), WorkspaceAllowlistEnv) || !strings.Contains(err.Error(), "ws-gone") {
		t.Errorf("error %q should name the setting and its value", err)
	}
	if got := trackedWorkspaceIDs(fx.daemon); len(got) != 0 {
		t.Errorf("tracked = %v, want none", got)
	}
	if n := fx.registerCallCount(); n != 0 {
		t.Errorf("register calls = %d, want 0", n)
	}
}

// A running daemon whose account leaves its last listed workspace releases
// that workspace and then stops: the sync cancels the run context and records
// the error Run returns, the same failure a daemon starting with no listed
// workspace gets.
func TestWorkspaceAllowlist_LosingLastListedWorkspaceStopsDaemon(t *testing.T) {
	fx, _ := newAllowlistFixture(t, []string{"ws-1"})
	var cancels int
	fx.daemon.cancelFunc = func() { cancels++ }

	if err := fx.daemon.syncWorkspacesFromAPI(context.Background(), false); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	if cancels != 0 || fx.daemon.workspaceAllowlist.runExitErr() != nil {
		t.Fatalf("a sync with a listed workspace stopped the daemon (cancels=%d, exitErr=%v)",
			cancels, fx.daemon.workspaceAllowlist.runExitErr())
	}

	fx.setWorkspaces(WorkspaceInfo{ID: "ws-2", Name: "two"})
	if err := fx.daemon.syncWorkspacesFromAPI(context.Background(), false); !errors.Is(err, errNoAllowlistedWorkspaces) {
		t.Fatalf("second sync err = %v, want errNoAllowlistedWorkspaces", err)
	}
	if got := trackedWorkspaceIDs(fx.daemon); len(got) != 0 {
		t.Errorf("tracked = %v, want none", got)
	}
	if cancels != 1 {
		t.Errorf("run context cancels = %d, want 1", cancels)
	}
	if err := fx.daemon.workspaceAllowlist.runExitErr(); !errors.Is(err, errNoAllowlistedWorkspaces) {
		t.Errorf("runExitErr = %v, want errNoAllowlistedWorkspaces", err)
	}
}

// Without an allowlist nothing is ever recorded or cancelled.
func TestWorkspaceAllowlist_NilStopDaemonIsNoop(t *testing.T) {
	var a *workspaceAllowlist
	called := false
	if err := a.stopDaemon(nil, func() { called = true }); err != nil || called {
		t.Fatalf("stopDaemon(nil) = %v, cancel called = %v", err, called)
	}
	if err := a.runExitErr(); err != nil {
		t.Fatalf("runExitErr = %v, want nil", err)
	}
}

func TestLoadConfig_WorkspaceAllowlistPrecedence(t *testing.T) {
	stageFakeAgent(t)
	redirectTestHome(t, t.TempDir())
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "missing-shell"))
	t.Setenv(WorkspaceAllowlistEnv, "")
	base := Overrides{ServerURL: "http://localhost:0", WorkspacesRoot: t.TempDir()}

	cfg, err := LoadConfig(base)
	if err != nil {
		t.Fatalf("LoadConfig default: %v", err)
	}
	if cfg.WorkspaceAllowlist != nil {
		t.Fatalf("default WorkspaceAllowlist = %v, want nil", cfg.WorkspaceAllowlist)
	}

	t.Setenv(WorkspaceAllowlistEnv, "ws-a, ws-b")
	cfg, err = LoadConfig(base)
	if err != nil {
		t.Fatalf("LoadConfig env: %v", err)
	}
	if want := []string{"ws-a", "ws-b"}; !reflect.DeepEqual(cfg.WorkspaceAllowlist, want) {
		t.Fatalf("env WorkspaceAllowlist = %v, want %v", cfg.WorkspaceAllowlist, want)
	}

	base.WorkspaceIDs = "ws-c"
	cfg, err = LoadConfig(base)
	if err != nil {
		t.Fatalf("LoadConfig override: %v", err)
	}
	if want := []string{"ws-c"}; !reflect.DeepEqual(cfg.WorkspaceAllowlist, want) {
		t.Fatalf("override WorkspaceAllowlist = %v, want %v", cfg.WorkspaceAllowlist, want)
	}
}

// A non-empty value that names no workspace must fail, not widen to every
// workspace.
func TestLoadConfig_WorkspaceAllowlistSeparatorsOnlyFails(t *testing.T) {
	stageFakeAgent(t)
	redirectTestHome(t, t.TempDir())
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "missing-shell"))
	base := Overrides{ServerURL: "http://localhost:0", WorkspacesRoot: t.TempDir()}

	t.Setenv(WorkspaceAllowlistEnv, " , ,")
	if _, err := LoadConfig(base); err == nil || !strings.Contains(err.Error(), WorkspaceAllowlistEnv) {
		t.Fatalf("LoadConfig with separator-only env: err = %v, want an error naming %s", err, WorkspaceAllowlistEnv)
	}

	t.Setenv(WorkspaceAllowlistEnv, " ")
	if _, err := LoadConfig(base); err == nil || !strings.Contains(err.Error(), WorkspaceAllowlistEnv) {
		t.Fatalf("LoadConfig with whitespace-only env: err = %v, want an error naming %s", err, WorkspaceAllowlistEnv)
	}

	t.Setenv(WorkspaceAllowlistEnv, "")
	base.WorkspaceIDs = ","
	if _, err := LoadConfig(base); err == nil || !strings.Contains(err.Error(), "--workspace-ids") {
		t.Fatalf("LoadConfig with separator-only flag: err = %v, want an error naming --workspace-ids", err)
	}
}

func TestResolveWorkspaceAllowlist(t *testing.T) {
	cases := []struct {
		name, flag, env string
		want            []string
		wantErr         bool
	}{
		{name: "unset", want: nil},
		{name: "empty env", env: "", want: nil},
		{name: "whitespace env", env: "  ", wantErr: true},
		{name: "whitespace flag", flag: " ", env: "ws-a", wantErr: true},
		{name: "env", env: "ws-a,ws-b", want: []string{"ws-a", "ws-b"}},
		{name: "flag wins", flag: "ws-c", env: "ws-a", want: []string{"ws-c"}},
		{name: "env separators only", env: ",", wantErr: true},
		{name: "flag separators only", flag: ", ,", env: "ws-a", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(WorkspaceAllowlistEnv, tc.env)
			got, err := resolveWorkspaceAllowlist(tc.flag)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}
