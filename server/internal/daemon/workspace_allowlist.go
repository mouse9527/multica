// This file belongs to the mouse9527/multica fork (not present upstream).
// M-822 / mouse9527/multica#282: register runtimes only in allowlisted
// workspaces.

package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
)

// WorkspaceAllowlistEnv names the environment variable holding the daemon's
// workspace allowlist: a comma- or whitespace-separated list of workspace IDs.
const WorkspaceAllowlistEnv = "MULTICA_DAEMON_WORKSPACE_IDS"

// errNoAllowlistedWorkspaces is returned by the workspace sync when an
// allowlist is configured and none of its workspaces is one the account
// belongs to. At startup this fails the daemon instead of letting it run
// while serving nothing.
var errNoAllowlistedWorkspaces = errors.New("none of the configured workspace IDs is a workspace this account belongs to")

// ParseWorkspaceAllowlist splits a raw allowlist value on commas and
// whitespace, dropping empty entries and duplicates while keeping the first
// occurrence's order. An empty or blank value yields nil, meaning "no
// allowlist": the daemon serves every workspace of the account.
func ParseWorkspaceAllowlist(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// resolveWorkspaceAllowlist picks the allowlist from the --workspace-ids
// value, else MULTICA_DAEMON_WORKSPACE_IDS. Only an empty value means "no
// allowlist". A non-empty value that lists no ID — separators or whitespace,
// say "," or " " from a template joining empty IDs — is an error: silently
// widening to every workspace is the opposite of what setting it asked for.
func resolveWorkspaceAllowlist(flagValue string) ([]string, error) {
	source, raw := "--workspace-ids", flagValue
	if raw == "" {
		source, raw = WorkspaceAllowlistEnv, os.Getenv(WorkspaceAllowlistEnv)
	}
	if raw == "" {
		return nil, nil
	}
	ids := ParseWorkspaceAllowlist(raw)
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s is set to %q but lists no workspace ID; unset it to serve every workspace", source, raw)
	}
	return ids, nil
}

// workspaceAllowlist restricts the workspaces a daemon registers runtimes in.
// A nil *workspaceAllowlist means no restriction.
type workspaceAllowlist struct {
	ids []string
	set map[string]bool

	mu sync.Mutex
	// lastReport is the outcome last written to the log, so the periodic sync
	// logs the skipped count and unknown IDs once per change, not every round.
	lastReport string
	// exitErr is set when a sync finds no allowlisted workspace left; Run
	// returns it so the daemon exits with that error instead of idling.
	exitErr error
}

// newWorkspaceAllowlist returns nil for an empty list so callers can treat
// "unset" and "no allowlist" the same way.
func newWorkspaceAllowlist(ids []string) *workspaceAllowlist {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return &workspaceAllowlist{ids: append([]string(nil), ids...), set: set}
}

// filter keeps the workspaces named by the allowlist. It logs, once per
// change of outcome, how many of the account's workspaces were skipped and
// warns about listed IDs the account is not a member of. When nothing is
// left it returns an empty slice together with errNoAllowlistedWorkspaces;
// the caller still applies the empty result so previously watched
// workspaces are released.
func (a *workspaceAllowlist) filter(workspaces []WorkspaceInfo, logger *slog.Logger) ([]WorkspaceInfo, error) {
	if a == nil {
		return workspaces, nil
	}
	kept := make([]WorkspaceInfo, 0, len(a.ids))
	present := make(map[string]bool, len(workspaces))
	for _, ws := range workspaces {
		present[ws.ID] = true
		if a.set[ws.ID] {
			kept = append(kept, ws)
		}
	}
	var unknown []string
	for _, id := range a.ids {
		if !present[id] {
			unknown = append(unknown, id)
		}
	}
	sort.Strings(unknown)
	skipped := len(workspaces) - len(kept)

	a.logOnChange(logger, skipped, len(kept), unknown)

	if len(kept) == 0 {
		return kept, fmt.Errorf("%w (%s=%s)", errNoAllowlistedWorkspaces, WorkspaceAllowlistEnv, strings.Join(a.ids, ","))
	}
	return kept, nil
}

func (a *workspaceAllowlist) logOnChange(logger *slog.Logger, skipped, kept int, unknown []string) {
	report := fmt.Sprintf("%d|%d|%s", skipped, kept, strings.Join(unknown, ","))
	a.mu.Lock()
	changed := report != a.lastReport
	a.lastReport = report
	a.mu.Unlock()
	if !changed || logger == nil {
		return
	}
	if len(unknown) > 0 {
		logger.Warn("workspace allowlist names workspaces this account is not a member of; ignoring them",
			"workspace_ids", unknown)
	}
	logger.Info("workspace allowlist active: skipping workspaces outside the allowlist",
		"skipped", skipped, "kept", kept)
}

// stopDaemon records err as the reason the daemon must exit and cancels the
// daemon's run context. Called when a sync leaves no allowlisted workspace,
// so a daemon that loses its last listed workspace while running exits the
// same way a daemon that starts with none does.
func (a *workspaceAllowlist) stopDaemon(err error, cancel func()) error {
	if a == nil || err == nil {
		return err
	}
	a.mu.Lock()
	if a.exitErr == nil {
		a.exitErr = err
	}
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return err
}

// runExitErr returns the error recorded by stopDaemon, if any.
func (a *workspaceAllowlist) runExitErr() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.exitErr
}
