// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
//
// HTTP surface and hooks of internal/chatiterate. It lives in package handler
// only to reuse the chat access gates and event helpers; the logic is in the
// chatiterate package.

package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/logger"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func (h *Handler) chatIterate() *chatiterate.Service {
	return &chatiterate.Service{
		DB:         h.DB,
		Tx:         h.TxStarter,
		Queries:    h.Queries,
		Thresholds: chatiterate.ThresholdsFromEnv(),
	}
}

// IterateChatSessionResponse is the archived chat and the chat that continues it.
type IterateChatSessionResponse struct {
	OldSession ChatSessionResponse `json:"old_session"`
	NewSession ChatSessionResponse `json:"new_session"`
}

// IterateChatSession continues the caller's chat in a new chat
// (POST /api/chat/sessions/{sessionId}/iterate). Only the member who started
// the chat may do it, from the app: an agent run, even one the member started,
// cannot, so a Super Agent never moves its own conversation. 404 while
// chat_iterate_v1 is off.
func (h *Handler) IterateChatSession(w http.ResponseWriter, r *http.Request) {
	if !featureflags.ChatIterateV1Enabled(r.Context(), h.FeatureFlags) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	workspaceID := ctxWorkspaceID(r.Context())
	if r.Header.Get("X-Actor-Source") != "" || r.Header.Get("X-Agent-ID") != "" {
		writeError(w, http.StatusForbidden, "only the chat's owner can continue it in a new chat")
		return
	}
	session, ok := h.gatePublicChatSessionForUser(w, r, userID, workspaceID, chi.URLParam(r, "sessionId"))
	if !ok {
		return
	}
	agent, err := h.Queries.GetAgent(r.Context(), session.AgentID)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}
	if agent.ArchivedAt.Valid {
		writeError(w, http.StatusConflict, "chat agent is archived")
		return
	}
	actorType, actorID := h.resolveActor(r, userID, workspaceID)
	if !h.canInvokeAgent(r.Context(), agent, actorType, actorID, h.invokeOriginatorFromRequest(r, actorType, actorID), workspaceID) {
		writeError(w, http.StatusForbidden, "you do not have access to this agent")
		return
	}

	res, err := h.chatIterate().Iterate(r.Context(), chatiterate.Input{
		WorkspaceID:   session.WorkspaceID,
		ChatSessionID: session.ID,
		Trigger:       chatiterate.TriggerManual,
		ActorUserID:   userID,
	})
	switch {
	case errors.Is(err, chatiterate.ErrNotFound):
		writeError(w, http.StatusNotFound, "chat session not found")
		return
	case errors.Is(err, chatiterate.ErrArchived):
		writeError(w, http.StatusConflict, "chat session is archived")
		return
	case errors.Is(err, chatiterate.ErrChannelChat), errors.Is(err, chatiterate.ErrBusy):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		slog.Error("chat iteration failed", append(logger.RequestAttrs(r), "chat_session_id", uuidToString(session.ID), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to continue the chat in a new chat")
		return
	}
	h.publishChatIteration(r.Context(), res, "member", userID)
	writeJSON(w, http.StatusOK, IterateChatSessionResponse{
		OldSession: chatSessionToResponse(res.Old),
		NewSession: chatSessionToResponse(res.New),
	})
}

// ChatIterationOriginResponse is where a continued chat came from, or a null
// origin for a chat that was not continued from another one.
type ChatIterationOriginResponse struct {
	Origin *ChatIterationOrigin `json:"origin"`
}

// ChatIterationOrigin is the head of the carryover that opened a chat (see
// chatiterate.Origin).
type ChatIterationOrigin struct {
	MessageID    string `json:"message_id"`
	Head         string `json:"head"`
	OwnerReplied bool   `json:"owner_replied"`
}

// GetChatIterationOrigin tells a chat's owner where a continued chat came
// from (GET /api/chat/sessions/{sessionId}/iteration-origin), so the web can
// say so above the composer even when the carryover is pages back in the
// chat's history (M-492). Read access is the chat's own. 404 while
// chat_iterate_v1 is off.
func (h *Handler) GetChatIterationOrigin(w http.ResponseWriter, r *http.Request) {
	if !featureflags.ChatIterateV1Enabled(r.Context(), h.FeatureFlags) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return
	}
	session, ok := h.gatePublicChatSessionForUser(w, r, userID, ctxWorkspaceID(r.Context()), chi.URLParam(r, "sessionId"))
	if !ok {
		return
	}
	origin, found, err := chatiterate.OriginOf(r.Context(), h.DB, session.ID)
	if err != nil {
		slog.Error("chat iteration origin failed", append(logger.RequestAttrs(r), "chat_session_id", uuidToString(session.ID), "error", err)...)
		writeError(w, http.StatusInternalServerError, "failed to load where the chat came from")
		return
	}
	resp := ChatIterationOriginResponse{}
	if found {
		resp.Origin = &ChatIterationOrigin{MessageID: uuidToString(origin.CarryoverID), Head: origin.Head, OwnerReplied: origin.OwnerReplied}
	}
	writeJSON(w, http.StatusOK, resp)
}

// forkAutoIterateChat is the automatic trigger, called after a run reached a
// terminal status. Best effort: a failure is logged and the next finished run
// of the chat checks again.
func (h *Handler) forkAutoIterateChat(ctx context.Context, task *db.AgentTaskQueue) {
	if task == nil || !task.ChatSessionID.Valid || !featureflags.ChatIterateV1Enabled(ctx, h.FeatureFlags) {
		return
	}
	res, iterated, err := h.chatIterate().AfterRun(ctx, *task)
	if err != nil {
		slog.Warn("chat iteration: automatic check failed", "task_id", uuidToString(task.ID), "chat_session_id", uuidToString(task.ChatSessionID), "error", err)
		return
	}
	if !iterated {
		return
	}
	slog.Info("chat iteration: chat continued in a new chat", "task_id", uuidToString(task.ID),
		"old_chat_session_id", uuidToString(res.Old.ID), "new_chat_session_id", uuidToString(res.New.ID),
		"subscriptions", len(res.Subscriptions), "wakeups", len(res.Wakeups))
	h.publishChatIteration(ctx, res, "system", "")
}

// forkChatIterationClaim runs at the end of a chat claim. A turn that starts
// without a provider session gets the carryover that opened its chat, if the
// chat was iterated, ahead of its input. A turn about to resume a session past
// its chat's threshold (flag on) does not resume it: the chat is iterated and
// the turn moves to the new chat, or, when the chat cannot be iterated right
// now, the turn starts a fresh session with a carryover. Chats that were never
// iterated and are under their threshold are unchanged.
func (h *Handler) forkChatIterationClaim(ctx context.Context, task *db.AgentTaskQueue, cs db.ChatSession, resp *AgentTaskResponse) {
	if resp.PriorSessionID == "" {
		carryover, err := chatiterate.CarryoverFor(ctx, h.DB, cs.ID)
		if err != nil {
			slog.Warn("chat claim: load chat carryover failed", "chat_session_id", uuidToString(cs.ID), "error", err)
			return
		}
		resp.ChatMessage = chatiterate.WithCarryover(carryover, resp.ChatMessage)
		return
	}
	if !featureflags.ChatIterateV1Enabled(ctx, h.FeatureFlags) {
		return
	}
	decision, err := h.chatIterate().AtClaim(ctx, *task)
	if err != nil {
		// Best effort: the turn resumes as it would without the feature.
		slog.Warn("chat claim: chat iteration check failed", "task_id", uuidToString(task.ID), "chat_session_id", uuidToString(cs.ID), "error", err)
		return
	}
	switch decision.Outcome {
	case chatiterate.ClaimIterated:
		task.ChatSessionID = decision.Result.New.ID
		resp.ChatSessionID = uuidToString(decision.Result.New.ID)
		slog.Info("chat iteration: claimed turn moved to a new chat", "task_id", uuidToString(task.ID),
			"old_chat_session_id", uuidToString(decision.Result.Old.ID), "new_chat_session_id", resp.ChatSessionID)
		h.publishChatIteration(ctx, decision.Result, "system", "")
		// The handoff joined this turn's input in the iteration, after the
		// claim had read it (M-498).
		resp.ChatMessage = chatiterate.WithCarryover(resp.ChatMessage, decision.Result.Handoff)
	case chatiterate.ClaimFresh:
		slog.Info("chat iteration: claimed turn starts a fresh session", "task_id", uuidToString(task.ID), "chat_session_id", uuidToString(cs.ID))
	default:
		return
	}
	resp.PriorSessionID = ""
	resp.ChatResumeMessage = nil
	resp.PriorSessionResumeUnavailable = false
	resp.ChatMessage = chatiterate.WithCarryover(decision.Carryover, resp.ChatMessage)
}

// publishChatIteration tells the chat's owner, after the commit: the old chat
// is archived, the new chat exists, and both carry their new message. The
// owner is not alerted here: the new chat's agent writes them its first reply,
// which raises the chat's ordinary reply alert (M-498). When no turn moved to
// carry the handoff that asks for that reply, a turn is queued for it; this is
// best effort, like the iteration's other follow-ups.
func (h *Handler) publishChatIteration(ctx context.Context, res chatiterate.Result, actorType, actorID string) {
	workspaceID := uuidToString(res.New.WorkspaceID)
	ownerID := uuidToString(res.New.CreatorID)
	oldID := uuidToString(res.Old.ID)
	newID := uuidToString(res.New.ID)
	publish := func(eventType, chatSessionID string, payload any) {
		h.Bus.Publish(events.Event{
			Type:               eventType,
			WorkspaceID:        workspaceID,
			ActorType:          actorType,
			ActorID:            actorID,
			ChatSessionID:      chatSessionID,
			ChatSessionOwnerID: ownerID,
			Payload:            payload,
		})
	}
	status := res.Old.Status
	publish(protocol.EventChatSessionUpdated, oldID, protocol.ChatSessionUpdatedPayload{
		ChatSessionID: oldID,
		Title:         res.Old.Title,
		Status:        &status,
		UpdatedAt:     timestampToString(res.Old.UpdatedAt),
	})
	publish(protocol.EventChatSessionCreated, newID, protocol.ChatSessionCreatedPayload{
		WorkspaceID:   workspaceID,
		ChatSessionID: newID,
		AgentID:       uuidToString(res.New.AgentID),
		CreatorID:     ownerID,
		Title:         res.New.Title,
	})
	for _, m := range []db.ChatMessage{res.Notice, res.Carryover} {
		publish(protocol.EventChatMessage, uuidToString(m.ChatSessionID), protocol.ChatMessagePayload{
			ChatSessionID: uuidToString(m.ChatSessionID),
			MessageID:     uuidToString(m.ID),
			Role:          m.Role,
			Content:       m.Content,
			CreatedAt:     m.CreatedAt.Time.UTC().Format(time.RFC3339Nano),
		})
	}
	if res.HandoffAttached || res.Handoff == "" || h.TaskService == nil {
		return
	}
	handoff, err := h.TaskService.StartChatIterationHandoff(ctx, res.New.ID, res.Handoff)
	if err != nil {
		slog.Warn("chat iteration: could not start the new chat's first reply", "chat_session_id", newID, "error", err)
		return
	}
	if handoff.Task.ID.Valid {
		slog.Info("chat iteration: queued the new chat's first reply", "chat_session_id", newID, "task_id", uuidToString(handoff.Task.ID))
	}
}
