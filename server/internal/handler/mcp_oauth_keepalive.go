// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/mcpoauth"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

const (
	// mcpOAuthKeepAliveEvery is the longest pause between two looks at the
	// schedule; the loop also wakes when the next connection is due. It is
	// shorter than mcpoauth.DefaultRetryAfterFailure, so that every server has
	// seen a failure, whichever had it, before its quick retry is due, and
	// than half of mcpoauth.ShortestKeptIdleLimit, so that a new connection is
	// seen before it is due.
	mcpOAuthKeepAliveEvery = 20 * time.Second
	// mcpOAuthKeepAlivePause is the shortest one.
	mcpOAuthKeepAlivePause = time.Second
	// mcpOAuthKeepAliveUnusedAfter: a connection none of whose agents has been
	// given a task for this long is left to expire.
	mcpOAuthKeepAliveUnusedAfter = 7 * 24 * time.Hour
	// mcpOAuthKeepAliveRecheck is how long a connection that is not worth
	// refreshing, and is past its idle limit, is passed over before it is
	// looked up again.
	mcpOAuthKeepAliveRecheck = 5 * time.Minute
	// mcpOAuthKeepAliveParallel is how many refreshes one pass runs; each
	// holds a database connection while the authorization server answers.
	mcpOAuthKeepAliveParallel = 4
	// mcpOAuthKeepAliveStopWait covers a refresh in flight: its request
	// (mcpoauth.DefaultRefreshTimeout) and saving the answer.
	mcpOAuthKeepAliveStopWait = 15 * time.Second
)

func (h *Handler) mcpOAuthKeepAliveEnabled(ctx context.Context) bool {
	return featureflags.MCPOAuthKeepAliveV1Enabled(ctx, h.FeatureFlags)
}

// StartMCPOAuthKeepAlive refreshes idle OAuth MCP connections before their
// refresh tokens expire (mcpoauth.KeepAlive), from now until ctx ends. It does
// nothing while mcp_oauth_keepalive_v1 is off. Every server may run it: the
// schedule is in the database, and the connection's row lock keeps a refresh
// to one. It has its own goroutine rather than a scheduler job, because
// scheduler jobs run one after another and would all wait for a slow
// authorization server.
//
// The returned function waits for a refresh in flight, so that shutting down
// does not lose the refresh token it is about to be given.
func (h *Handler) StartMCPOAuthKeepAlive(ctx context.Context) (wait func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		loop := mcpOAuthKeepAliveLoop{h: h}
		for {
			pause := loop.run(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
		}
	}()
	return func() {
		select {
		case <-done:
		case <-time.After(mcpOAuthKeepAliveStopWait):
			slog.Warn("mcp oauth keep-alive: a refresh did not finish within the shutdown timeout")
		}
	}
}

// mcpOAuthKeepAliveLoop is one server's loop. It is used by one goroutine.
type mcpOAuthKeepAliveLoop struct {
	h *Handler
	// passedOver holds the due connections found not worth refreshing, until
	// when. Only those past their idle limit: they stay due for good, and
	// would otherwise be looked up on every pass. Before the limit every pass
	// looks again, since a connection put back to use may have little time
	// left; so it does while a quick retry is pending, whatever was found
	// before the failure. Losing it changes nothing.
	passedOver map[mcpOAuthKeepAliveKey]time.Time
}

// mcpOAuthKeepAliveKey is a connection with the token it has now.
type mcpOAuthKeepAliveKey struct {
	ref, userID string
	issuedAt    int64
}

// run is one pass with the server's settings as they are now. It returns how
// long to pause before the next.
func (l *mcpOAuthKeepAliveLoop) run(ctx context.Context) time.Duration {
	if !l.h.mcpOAuthKeepAliveEnabled(ctx) {
		return mcpOAuthKeepAliveEvery
	}
	box, err := mcpOAuthBox()
	if err != nil {
		return mcpOAuthKeepAliveEvery // no deployment key: there is no connection to refresh
	}
	store, err := mcpoauth.NewStore(mcpOAuthDatabase{l.h.DB, l.h.TxStarter}, box)
	if err != nil {
		return mcpOAuthKeepAliveEvery
	}
	source := mcpoauth.NewTokenSource(store, mcpoauth.Refresh, slog.Default())
	source.Track = true
	return l.pass(ctx, store, source)
}

// pass refreshes the most urgent connections that are due, at most
// mcpOAuthKeepAliveParallel, so that one slow authorization server holds up a
// quick retry that comes due meanwhile by no more than one round. When more
// are waiting it asks for the shortest pause.
func (l *mcpOAuthKeepAliveLoop) pass(ctx context.Context, store *mcpoauth.Store, source *mcpoauth.TokenSource) time.Duration {
	due, next, err := store.ListKeepAliveDue(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("mcp oauth keep-alive: listing connections failed", "error", err)
		}
		return mcpOAuthKeepAliveEvery
	}
	now := time.Now()
	passedOver := map[mcpOAuthKeepAliveKey]time.Time{}
	passOver := func(connection mcpoauth.KeepAliveDue) {
		if !now.Before(connection.IssuedAt.Add(connection.Limit)) {
			passedOver[mcpOAuthKeepAliveKeyOf(connection)] = now.Add(mcpOAuthKeepAliveRecheck)
		}
	}
	var batch []mcpoauth.KeepAliveDue
	more := false
	for _, connection := range due {
		key := mcpOAuthKeepAliveKeyOf(connection)
		if until, ok := l.passedOver[key]; ok && now.Before(until) && !connection.QuickRetryPending(now) {
			passedOver[key] = until
			continue
		}
		if len(batch) == mcpOAuthKeepAliveParallel {
			more = true
			continue
		}
		// KeepAlive asks again once it holds the connection; asking first
		// keeps the ones not worth it from being locked at all.
		_, ok, err := l.h.mcpOAuthKeepAliveTarget(ctx, l.h.Queries, l.h.DB, connection)
		if ctx.Err() != nil {
			return mcpOAuthKeepAliveEvery
		}
		if err != nil {
			slog.Warn("mcp oauth keep-alive: loading the entry failed", "server_ref", connection.Ref, "error", err)
		}
		if err != nil || !ok {
			passOver(connection)
			continue
		}
		batch = append(batch, connection)
	}
	targetInTx := func(ctx context.Context, tx pgx.Tx, connection mcpoauth.KeepAliveDue) (mcpoauth.Target, bool, error) {
		return l.h.mcpOAuthKeepAliveTarget(ctx, l.h.Queries.WithTx(tx), tx, connection)
	}
	outcomes := make([]mcpoauth.KeepAliveOutcome, len(batch))
	var group errgroup.Group
	for i, connection := range batch {
		group.Go(func() error {
			outcome, err := source.KeepAlive(ctx, connection, targetInTx)
			if err != nil {
				slog.Warn("mcp oauth keep-alive: refresh could not be run", "server_ref", connection.Ref, "error", err)
			}
			outcomes[i] = outcome
			return nil
		})
	}
	_ = group.Wait()
	for i, connection := range batch {
		if outcomes[i] == mcpoauth.KeepAliveUnfit {
			passOver(connection)
		}
	}
	l.passedOver = passedOver
	if more {
		return mcpOAuthKeepAlivePause
	}
	return mcpOAuthKeepAlivePauseUntil(next, time.Now())
}

func mcpOAuthKeepAliveKeyOf(due mcpoauth.KeepAliveDue) mcpOAuthKeepAliveKey {
	return mcpOAuthKeepAliveKey{ref: due.Ref, userID: due.UserID, issuedAt: due.IssuedAt.UnixNano()}
}

// mcpOAuthKeepAlivePauseUntil is the pause until next, when the first
// connection not due yet will be (zero for none), within the two bounds.
func mcpOAuthKeepAlivePauseUntil(next, now time.Time) time.Duration {
	if next.IsZero() {
		return mcpOAuthKeepAliveEvery
	}
	return max(mcpOAuthKeepAlivePause, min(mcpOAuthKeepAliveEvery, next.Sub(now)))
}

// mcpOAuthKeepAliveTarget is the entry a connection is for, as it is now, and
// whether the connection is still worth refreshing: its user is a member of
// the workspace, and has an agent that runs with the entry (resolved as a
// claim does, so an entry that is switched off, unbound or shadowed by the
// agent's own does not count) and was given a task within
// mcpOAuthKeepAliveUnusedAfter. Every task checks the credential of each OAuth
// entry it runs with, so that is when the connection was last used. It reads
// only through queries and q, which are of one transaction or both the pool.
func (h *Handler) mcpOAuthKeepAliveTarget(ctx context.Context, queries *db.Queries, q mcpoauth.Querier, due mcpoauth.KeepAliveDue) (mcpoauth.Target, bool, error) {
	ref, ok := mcpoauth.ParseRef(due.Ref)
	if !ok {
		return mcpoauth.Target{}, false, nil
	}
	workspaceUUID, err := parseUUIDStrict(due.WorkspaceID)
	if err != nil {
		return mcpoauth.Target{}, false, err
	}
	userUUID, err := parseUUIDStrict(due.UserID)
	if err != nil {
		return mcpoauth.Target{}, false, err
	}
	member, err := queries.GetMemberByUserAndWorkspace(ctx, db.GetMemberByUserAndWorkspaceParams{UserID: userUUID, WorkspaceID: workspaceUUID})
	if errors.Is(err, pgx.ErrNoRows) {
		return mcpoauth.Target{}, false, nil
	}
	if err != nil {
		return mcpoauth.Target{}, false, err
	}
	if member.Role == "guest" {
		return mcpoauth.Target{}, false, nil
	}
	// One of the two is NULL and matches nothing.
	var agentUUID, serverUUID pgtype.UUID
	if ref.AgentID != "" {
		agentUUID, err = parseUUIDStrict(ref.AgentID)
	} else {
		serverUUID, err = parseUUIDStrict(ref.WorkspaceServerID)
	}
	if err != nil {
		return mcpoauth.Target{}, false, err
	}
	agents, err := recentlyUsedMCPOAuthAgents(ctx, q, workspaceUUID, userUUID, agentUUID, serverUUID)
	if err != nil {
		return mcpoauth.Target{}, false, err
	}
	var unreadable error
	for _, id := range agents {
		agent, err := queries.GetAgent(ctx, id)
		if err != nil {
			unreadable = err
			continue
		}
		entries, err := h.agentMCPOAuthEntriesIn(ctx, queries, agent)
		if err != nil {
			unreadable = err
			continue
		}
		for _, entry := range entries {
			if entry.Ref == due.Ref && entry.Err == nil && !entry.Entry.Disabled {
				return mcpoauth.NewTarget(due.WorkspaceID, due.Ref, entry.Entry), true, nil
			}
		}
	}
	return mcpoauth.Target{}, false, unreadable
}

// recentlyUsedMCPOAuthAgents are the user's agents in the workspace that are
// agentID or have serverID enabled, and were given a task recently.
func recentlyUsedMCPOAuthAgents(ctx context.Context, q mcpoauth.Querier, workspaceID, userID, agentID, serverID pgtype.UUID) ([]pgtype.UUID, error) {
	rows, err := q.Query(ctx, `
		SELECT a.id FROM agent a
		WHERE a.workspace_id = $1 AND a.owner_id = $2 AND a.archived_at IS NULL
			AND (a.id = $3::uuid OR EXISTS (
				SELECT 1 FROM agent_mcp_server ams
				WHERE ams.agent_id = a.id AND ams.server_id = $4::uuid AND ams.enabled))
			AND EXISTS (
				SELECT 1 FROM agent_task_queue t
				WHERE t.agent_id = a.id AND t.dispatched_at >= $5)
		ORDER BY a.id`, workspaceID, userID, agentID, serverID, time.Now().Add(-mcpOAuthKeepAliveUnusedAfter))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[pgtype.UUID])
}

// The idle limit of an OAuth MCP entry: how long its authorization server lets
// a refresh token go unused, for servers that do not say so themselves.
//
//	PUT|DELETE /api/agents/{id}/mcp-oauth/{name}/idle-limit
//	PUT|DELETE /api/workspaces/{id}/mcp-oauth/{serverId}/idle-limit
//
// Writing takes whoever may edit the entry, in a signed-in session, as for the
// client secret; unlike it, a change leaves connections alone. It is stored
// outside the entry (mcp_oauth_keepalive): a server without this feature
// refuses an auth key it does not know. 404 while mcp_oauth_keepalive_v1 is
// off.

func (h *Handler) requireMCPOAuthKeepAliveV1(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.mcpOAuthKeepAliveEnabled(r.Context()) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type setMCPOAuthIdleLimitRequest struct {
	IdleLimitSeconds int64 `json:"idle_limit_seconds"`
}

// SetAgentMCPOAuthIdleLimit sets the idle limit of one of the agent's own
// entries.
func (h *Handler) SetAgentMCPOAuthIdleLimit(w http.ResponseWriter, r *http.Request) {
	agent, entry, _, ok := h.agentMCPOAuthClientEntry(w, r)
	if !ok {
		return
	}
	h.setMCPOAuthIdleLimit(w, r, entry.Err, uuidToString(agent.WorkspaceID), entry.Ref)
}

// DeleteAgentMCPOAuthIdleLimit goes back to working it out.
func (h *Handler) DeleteAgentMCPOAuthIdleLimit(w http.ResponseWriter, r *http.Request) {
	agent, entry, _, ok := h.agentMCPOAuthClientEntry(w, r)
	if !ok {
		return
	}
	h.clearMCPOAuthIdleLimit(w, r, uuidToString(agent.WorkspaceID), entry.Ref)
}

// SetWorkspaceMCPOAuthIdleLimit sets the idle limit of a workspace library
// entry.
func (h *Handler) SetWorkspaceMCPOAuthIdleLimit(w http.ResponseWriter, r *http.Request) {
	entry, _, ok := h.workspaceMCPOAuthClientEntry(w, r)
	if !ok {
		return
	}
	target := entry.target()
	h.setMCPOAuthIdleLimit(w, r, entry.err, target.WorkspaceID, target.Ref)
}

// DeleteWorkspaceMCPOAuthIdleLimit goes back to working it out.
func (h *Handler) DeleteWorkspaceMCPOAuthIdleLimit(w http.ResponseWriter, r *http.Request) {
	entry, _, ok := h.workspaceMCPOAuthClientEntry(w, r)
	if !ok {
		return
	}
	target := entry.target()
	h.clearMCPOAuthIdleLimit(w, r, target.WorkspaceID, target.Ref)
}

func (h *Handler) setMCPOAuthIdleLimit(w http.ResponseWriter, r *http.Request, entryErr error, workspaceID, ref string) {
	if entryErr != nil {
		writeErrorCode(w, http.StatusBadRequest, "mcp_oauth_invalid_entry", entryErr.Error())
		return
	}
	var req setMCPOAuthIdleLimitRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := mcpoauth.ValidateIdleLimit(req.IdleLimitSeconds); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := mcpoauth.SetIdleLimit(r.Context(), h.DB, workspaceID, ref, req.IdleLimitSeconds); err != nil {
		slog.Error("mcp oauth: set idle limit failed", "server_ref", ref, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to save the idle limit")
		return
	}
	slog.Info("mcp oauth: idle limit set", "server_ref", ref, "user_id", requestUserID(r), "idle_limit_seconds", req.IdleLimitSeconds)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) clearMCPOAuthIdleLimit(w http.ResponseWriter, r *http.Request, workspaceID, ref string) {
	if err := mcpoauth.ClearIdleLimit(r.Context(), h.DB, workspaceID, ref); err != nil {
		slog.Error("mcp oauth: clear idle limit failed", "server_ref", ref, "error", err)
		writeError(w, http.StatusInternalServerError, "failed to clear the idle limit")
		return
	}
	slog.Info("mcp oauth: idle limit cleared", "server_ref", ref, "user_id", requestUserID(r))
	w.WriteHeader(http.StatusNoContent)
}

// mcpOAuthIdleLimits returns the idle limits set for refs; none while the
// feature is off.
func (h *Handler) mcpOAuthIdleLimits(ctx context.Context, workspaceID string, refs []string) (map[string]int64, error) {
	if !h.mcpOAuthKeepAliveEnabled(ctx) {
		return nil, nil
	}
	return mcpoauth.IdleLimits(ctx, h.DB, workspaceID, refs)
}
