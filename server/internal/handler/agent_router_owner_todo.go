// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), in every Super Agent chat, with approval cards and choices the agent records for the owner (M-714), a choice the owner can undo before it reaches the agent (M-741), the owner's own words with a choice (M-795).

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/featureflags"
	"github.com/multica-ai/multica/server/internal/logger"
	"github.com/multica-ai/multica/server/internal/service"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// ownerTodoChangedEvent tells the chat's creator that the chat's book
// changed. Like every chat:* event it reaches only the chat's creator. The
// payload carries ids only; the client reads the book back through the API.
const ownerTodoChangedEvent = "chat:owner_todo"

// Wake outcomes of a decision, in the decide response. A choice on the card
// is handed to the agent once the owner can no longer undo it, so the
// response says scheduled; sent, skipped and failed are what the hand-over
// itself comes to.
const (
	ownerTodoWakeScheduled = "scheduled"
	ownerTodoWakeSent      = "sent"
	ownerTodoWakeSkipped   = "skipped"
	ownerTodoWakeFailed    = "failed"
)

// ownerTodoAfter runs f after d, off the request: the decision message waits
// for the owner's undo window. Tests replace it to run the hand-over when
// they choose.
var ownerTodoAfter = func(d time.Duration, f func()) { time.AfterFunc(d, f) }

// ownerTodoMarkHandedOver marks a hand-over's message sent
// (agentrouter.Store.MarkOwnerTodoHandedOver). Tests replace it to fail the
// mark after the message was sent.
var ownerTodoMarkHandedOver = (*agentrouter.Store).MarkOwnerTodoHandedOver

// ownerTodoHandOverTimeout bounds the hand-over of one decision.
const ownerTodoHandOverTimeout = 30 * time.Second

// The hand-over sweep (RunOwnerTodoHandOvers) picks up the choices whose
// hand-over did not run, because the server that scheduled it stopped inside
// the undo window: every ownerTodoSweepEvery, all of those made within the
// last ownerTodoSweepWithin, read ownerTodoSweepBatch at a time.
const (
	ownerTodoSweepEvery  = 15 * time.Second
	ownerTodoSweepWithin = time.Hour
)

// ownerTodoSweepBatch is how many choices the sweep reads at a time. Tests
// make it small to page.
var ownerTodoSweepBatch = 50

// mountOwnerTodos registers the book. The owner reads and decides through
// the chat (/chats/{chatId}/todos); an agent writes and reads the book of the
// chat its run is in (/todos). Every route answers 404 while owner_todo_v1
// is off.
func (h *Handler) mountOwnerTodos(r chi.Router) {
	r.Get("/chats/{chatId}/todos", h.ListChatOwnerTodos)
	r.With(RequireHumanActor).Post("/chats/{chatId}/todos/{todoId}/decide", h.DecideOwnerTodo)
	r.With(RequireHumanActor).Post("/chats/{chatId}/todos/{todoId}/undo", h.UndoOwnerTodoDecision)
	r.With(RequireHumanActor).Post("/chats/{chatId}/todos/view", h.RecordOwnerTodoView)
	// The same report with numbers counted by place (M-746). A server from
	// before place numbers has no such route and refuses it, so a client
	// whose cache still says place_numbers after a rollback gets no report
	// in, instead of one that server would read against its stored numbers.
	r.With(RequireHumanActor).Post("/chats/{chatId}/todos/view/places", h.RecordOwnerTodoView)
	r.Get("/todos", h.ListAgentOwnerTodos)
	r.Post("/todos", h.AddOwnerTodo)
	r.Get("/todos/{todoId}", h.GetAgentOwnerTodo)
	r.Patch("/todos/{todoId}", h.UpdateOwnerTodo)
	r.Post("/todos/{todoId}/withdraw", h.WithdrawOwnerTodo)
	r.Post("/todos/{todoId}/ack", h.AckOwnerTodo)
	r.Post("/todos/{todoId}/record", h.RecordOwnerTodoChoice)
}

func (h *Handler) ownerTodoFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, agentrouter.ErrTodoNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, agentrouter.ErrTodoStale), errors.Is(err, agentrouter.ErrTodoNotOpen),
		errors.Is(err, agentrouter.ErrTodoNotDecided), errors.Is(err, agentrouter.ErrTodoChatInactive),
		errors.Is(err, agentrouter.ErrTodoNoOwnerAnswer), errors.Is(err, agentrouter.ErrTodoChoiceUnclear),
		errors.Is(err, agentrouter.ErrTodoUndoClosed), errors.Is(err, agentrouter.ErrTodoSettling):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, agentrouter.ErrTodoInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		if writeQueryCancellation(w, r, err) {
			return
		}
		slog.Error("owner to-do request failed", append(logger.RequestAttrs(r), "error", err)...)
		writeError(w, http.StatusInternalServerError, "owner to-do request failed")
	}
}

// ownerTodoChat loads the chat named in the URL for its creator, as a member
// (not an agent run). A chat of someone else answers 404, as an unknown one.
func (h *Handler) ownerTodoChat(w http.ResponseWriter, r *http.Request) (db.ChatSession, agentrouter.OwnerTodoChat, bool) {
	ctx := r.Context()
	if !featureflags.OwnerTodoV1Enabled(ctx, h.FeatureFlags) {
		writeError(w, http.StatusNotFound, "not found")
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	userID, ok := requireUserID(w, r)
	if !ok {
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	workspaceID := h.resolveWorkspaceID(r)
	if workspaceID == "" {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	id, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "chatId"), "chat id")
	if !ok {
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	chat, err := h.Queries.GetChatSessionInWorkspace(ctx, db.GetChatSessionInWorkspaceParams{ID: id, WorkspaceID: parseUUID(workspaceID)})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		h.ownerTodoFail(w, r, err)
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	if err != nil || uuidToString(chat.CreatorID) != userID {
		writeError(w, http.StatusNotFound, "chat session not found")
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	// The owner's side: an agent run never reads it or decides for the
	// owner, whoever started the run. Agents use /todos.
	if actorType, _ := h.resolveActor(r, userID, workspaceID); actorType == "agent" {
		writeError(w, http.StatusForbidden, "only the owner can open the chat's to-do bar; agents use multica todo")
		return db.ChatSession{}, agentrouter.OwnerTodoChat{}, false
	}
	return chat, todoChatOf(chat), true
}

// agentTodoChat is the chat of the calling agent's run. The book of another
// chat, and of a chat outside the pilot, cannot be reached from a run.
func (h *Handler) agentTodoChat(w http.ResponseWriter, r *http.Request) (agentrouter.OwnerTodoChat, string, bool) {
	ctx := r.Context()
	if !featureflags.OwnerTodoV1Enabled(ctx, h.FeatureFlags) {
		writeError(w, http.StatusNotFound, "not found")
		return agentrouter.OwnerTodoChat{}, "", false
	}
	workspaceID := h.resolveWorkspaceID(r)
	if workspaceID == "" {
		writeError(w, http.StatusBadRequest, "workspace_id is required")
		return agentrouter.OwnerTodoChat{}, "", false
	}
	actorType, actorID := h.resolveActor(r, requestUserID(r), workspaceID)
	task, ok := h.taskFromRequestHeader(r)
	if actorType != "agent" || !ok || uuidToString(task.AgentID) != actorID || isTerminalTaskStatus(task.Status) || !task.ChatSessionID.Valid {
		writeError(w, http.StatusBadRequest, "the to-do book is only reachable from a running chat run")
		return agentrouter.OwnerTodoChat{}, "", false
	}
	chat, err := h.Queries.GetChatSessionInWorkspace(ctx, db.GetChatSessionInWorkspaceParams{ID: task.ChatSessionID, WorkspaceID: parseUUID(workspaceID)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, "chat session not found")
		} else {
			h.ownerTodoFail(w, r, err)
		}
		return agentrouter.OwnerTodoChat{}, "", false
	}
	if uuidToString(chat.AgentID) != actorID {
		writeError(w, http.StatusNotFound, "chat session not found")
		return agentrouter.OwnerTodoChat{}, "", false
	}
	todoChat := todoChatOf(chat)
	if in, err := h.ownerTodoEnabledForChat(ctx, todoChat); err != nil {
		h.ownerTodoFail(w, r, err)
		return agentrouter.OwnerTodoChat{}, "", false
	} else if !in {
		writeError(w, http.StatusNotFound, "this chat has no to-do book")
		return agentrouter.OwnerTodoChat{}, "", false
	}
	return todoChat, uuidToString(task.ID), true
}

// ownerTodoEnabledForChat reports whether the chat has the book: the flag is
// on and the chat is a Super Agent chat with owner_todo_all on, or a pilot
// chat or one that continues it through iterations.
func (h *Handler) ownerTodoEnabledForChat(ctx context.Context, chat agentrouter.OwnerTodoChat) (bool, error) {
	return agentrouter.ChatHasOwnerTodoBook(ctx, h.routerStore().DB, chat.WorkspaceID, chat.ChatSessionID,
		agentrouter.OwnerTodoScopeFromFlags(ctx, h.FeatureFlags))
}

// ownerTodoRulesForChat reports whether the chat runs on the book's rules:
// owner_todo_all is on and the chat has the book. A pilot chat with
// owner_todo_all off has the book without them, as in the pilot.
func (h *Handler) ownerTodoRulesForChat(ctx context.Context, chat agentrouter.OwnerTodoChat) (bool, error) {
	return agentrouter.ChatHasOwnerTodoRules(ctx, h.routerStore().DB, chat.WorkspaceID, chat.ChatSessionID,
		agentrouter.OwnerTodoScopeFromFlags(ctx, h.FeatureFlags))
}

func todoChatOf(chat db.ChatSession) agentrouter.OwnerTodoChat {
	return agentrouter.OwnerTodoChat{
		WorkspaceID:   uuidToString(chat.WorkspaceID),
		ChatSessionID: uuidToString(chat.ID),
		AgentID:       uuidToString(chat.AgentID),
		OwnerUserID:   uuidToString(chat.CreatorID),
	}
}

func (h *Handler) publishOwnerTodoChanged(chat agentrouter.OwnerTodoChat, todoID, action, actorType, actorID string) {
	h.Bus.Publish(events.Event{
		Type:               ownerTodoChangedEvent,
		WorkspaceID:        chat.WorkspaceID,
		ActorType:          actorType,
		ActorID:            actorID,
		ChatSessionID:      chat.ChatSessionID,
		ChatSessionOwnerID: chat.OwnerUserID,
		Payload: map[string]any{
			"chat_session_id": chat.ChatSessionID,
			"todo_id":         todoID,
			"action":          action,
		},
	})
}

// ListChatOwnerTodos is the chat's book for the to-do bar. enabled is false
// for a chat without the book; the bar shows nothing then. book_rules is true
// for a chat on the book's rules, where the bar shows even while empty and
// numbers the cards; a pilot chat with owner_todo_all off gets false and the
// bar it had in the pilot. chat_active is false for an archived chat, where
// the bar offers no choice. place_numbers says a card's number is its place
// among the open cards and a report keeps the numbers the owner's bar showed
// (M-746): a client numbers its bar by places only when the server says so,
// and otherwise keeps the stored numbers an earlier server reads reports
// against.
func (h *Handler) ListChatOwnerTodos(w http.ResponseWriter, r *http.Request) {
	chat, todoChat, ok := h.ownerTodoChat(w, r)
	if !ok {
		return
	}
	active := chat.Status == "active"
	in, err := h.ownerTodoEnabledForChat(r.Context(), todoChat)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	if !in {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "book_rules": false, "chat_active": active, "place_numbers": true, "todos": []agentrouter.OwnerTodo{}})
		return
	}
	rules, err := h.ownerTodoRulesForChat(r.Context(), todoChat)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	todos, err := h.routerStore().ListOwnerTodos(r.Context(), todoChat.WorkspaceID, todoChat.ChatSessionID, r.URL.Query().Get("all") == "true")
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "book_rules": rules, "chat_active": active, "place_numbers": true, "todos": todos})
}

type DecideOwnerTodoRequest struct {
	OptionKey string `json:"option_key"`
	// Revision is the revision of the card the owner chose on.
	Revision int `json:"revision"`
	// Note is what the owner wrote with the choice (M-795): a note to the
	// option, or, with option_key agentrouter.OwnerTodoOtherKey, their own
	// answer, which then cannot be empty. Optional otherwise.
	Note string `json:"note"`
}

// DecideOwnerTodo records the owner's choice and, once the owner can no
// longer undo it (agentrouter.OwnerTodoUndoWindow), writes it into the chat
// as the owner's message so the agent starts a turn on it. The choice is
// committed first: when the message cannot be sent, or the server stops
// before the window ends, the decision stays and the agent reads it on its
// next turn (the turn note counts settled decisions).
func (h *Handler) DecideOwnerTodo(w http.ResponseWriter, r *http.Request) {
	chat, todoChat, ok := h.ownerTodoChat(w, r)
	if !ok {
		return
	}
	if in, err := h.ownerTodoEnabledForChat(r.Context(), todoChat); err != nil {
		h.ownerTodoFail(w, r, err)
		return
	} else if !in {
		writeError(w, http.StatusNotFound, "this chat has no to-do book")
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	var req DecideOwnerTodoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	todo, err := h.routerStore().DecideOwnerTodoWithNote(r.Context(), todoChat, uuidToString(todoID), req.OptionKey, req.Revision, req.Note)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(todoChat, todo.ID, "decided", "member", todoChat.OwnerUserID)
	wake := h.scheduleOwnerTodoHandOver(r.Context(), chat, todo)
	writeJSON(w, http.StatusOK, map[string]any{"todo": todo, "wake": wake})
}

// UndoOwnerTodoDecisionRequest names the choice the owner takes back: its
// decided_at, as the card they pressed undo on showed it.
type UndoOwnerTodoDecisionRequest struct {
	DecidedAt string `json:"decided_at"`
}

// UndoOwnerTodoDecision takes back the owner's choice on a card while it
// settles: the card is open again, and the decision message the choice
// scheduled finds nothing to hand over. Once the choice settled, was
// acknowledged, or was recorded by the agent from the owner's words, it
// answers 409, as it does when the card holds another choice than the one
// named (made again after an undo in another tab).
func (h *Handler) UndoOwnerTodoDecision(w http.ResponseWriter, r *http.Request) {
	_, todoChat, ok := h.ownerTodoChat(w, r)
	if !ok {
		return
	}
	if in, err := h.ownerTodoEnabledForChat(r.Context(), todoChat); err != nil {
		h.ownerTodoFail(w, r, err)
		return
	} else if !in {
		writeError(w, http.StatusNotFound, "this chat has no to-do book")
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	var req UndoOwnerTodoDecisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	decidedAt, err := time.Parse(time.RFC3339Nano, req.DecidedAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "decided_at of the choice to undo is required")
		return
	}
	todo, err := h.routerStore().UndoOwnerTodoDecision(r.Context(), todoChat, uuidToString(todoID), decidedAt)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(todoChat, todo.ID, "undone", "member", todoChat.OwnerUserID)
	writeJSON(w, http.StatusOK, map[string]any{"todo": todo})
}

// scheduleOwnerTodoHandOver hands the owner's choice to the agent once it
// settles. What would skip the hand-over now (an archived agent, one the
// owner may no longer invoke) answers at once, so the owner hears it; the
// hand-over checks it again when it runs.
func (h *Handler) scheduleOwnerTodoHandOver(ctx context.Context, chat db.ChatSession, todo agentrouter.OwnerTodo) string {
	if wake := h.ownerTodoWakeBlocked(ctx, chat, todo); wake != "" {
		return wake
	}
	if todo.DecidedAt == nil {
		return ownerTodoWakeFailed
	}
	h.afterOwnerTodoSettles(chat, todo.ID, *todo.DecidedAt, time.Duration(todo.UndoLeftMs)*time.Millisecond)
	return ownerTodoWakeScheduled
}

// afterOwnerTodoSettles hands the choice made at decidedAt over after wait,
// unless it was undone meanwhile. When the database still has it settling
// (its clock runs behind this server's), it waits the rest. A server that
// stops before then leaves it to the sweep (RunOwnerTodoHandOvers).
func (h *Handler) afterOwnerTodoSettles(chat db.ChatSession, todoID string, decidedAt time.Time, wait time.Duration) {
	ownerTodoAfter(wait, func() {
		ctx, cancel := context.WithTimeout(context.Background(), ownerTodoHandOverTimeout)
		defer cancel()
		if rest := h.handOverOwnerTodoDecision(ctx, chat, todoID, decidedAt); rest > 0 {
			h.afterOwnerTodoSettles(chat, todoID, decidedAt, rest)
		}
	})
}

// handOverOwnerTodoDecision writes the choice made at decidedAt into the chat
// as the owner's message once it settled, together with the other choices of
// its round (agentrouter.Store.OwnerTodoHandOverRound), and returns how long to wait while the owner can still undo it. Nothing is
// sent for a choice undone, made again or acknowledged meanwhile, or while
// the agent cannot be woken; a failure is logged and the agent reads the
// decision on its next turn. The hand-over claims the cards first and sends
// under the round's submission (sendOwnerTodoDecisions), so the timers, the
// sweep and another server handing the same round over write it once.
func (h *Handler) handOverOwnerTodoDecision(ctx context.Context, chat db.ChatSession, todoID string, decidedAt time.Time) time.Duration {
	todo, rest, err := h.routerStore().SettleOwnerTodoDecision(ctx, todoChatOf(chat), todoID, decidedAt)
	switch {
	case errors.Is(err, agentrouter.ErrTodoUndoClosed):
		return 0
	case err != nil:
		slog.Warn("owner to-do: reading the settled decision failed; the agent reads it on its next turn", "todo_id", todoID, "error", err)
		return 0
	case rest > 0:
		return rest
	}
	// The chat may have been archived while the choice settled.
	current, err := h.Queries.GetChatSessionInWorkspace(ctx, db.GetChatSessionInWorkspaceParams{ID: chat.ID, WorkspaceID: chat.WorkspaceID})
	if err != nil {
		slog.Warn("owner to-do: loading the chat for the decision message failed; the agent reads it on its next turn", "todo_id", todoID, "error", err)
		return 0
	}
	if wake := h.ownerTodoWakeBlocked(ctx, current, todo); wake != "" {
		return 0
	}
	// The choice goes out with the others of its round in one message
	// (agentrouter.Store.OwnerTodoHandOverRound, M-794).
	round, roundAt, rest, err := h.routerStore().OwnerTodoHandOverRound(ctx, todoChatOf(current), todoID, decidedAt)
	switch {
	case err != nil:
		slog.Warn("owner to-do: reading the decisions to hand over failed; the sweep tries again", "todo_id", todoID, "error", err)
		return 0
	case rest > 0:
		return rest
	case len(round) > 0:
		h.sendOwnerTodoDecisions(ctx, current, roundAt, round)
	}
	return 0
}

// RunOwnerTodoHandOvers hands over, every ownerTodoSweepEvery until ctx ends,
// the owner's settled choices that never reached the agent: the hand-over a
// decision schedules lives in the server that took it, and is lost when that
// server stops inside the undo window. It does nothing while owner_todo_v1
// is off. Every server runs it; the hand-over's claim on the card keeps the
// message to one.
func (h *Handler) RunOwnerTodoHandOvers(ctx context.Context) {
	ticker := time.NewTicker(ownerTodoSweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if featureflags.OwnerTodoV1Enabled(ctx, h.FeatureFlags) {
				h.sweepOwnerTodoHandOvers(ctx, "")
			}
		}
	}
}

// sweepOwnerTodoHandOvers runs one pass of RunOwnerTodoHandOvers over every
// choice due, page by page, so choices that cannot be handed over (an agent
// the owner may no longer invoke, a chat without the book) never keep the
// ones after them from their turn. workspaceID keeps the pass to one
// workspace; "" covers all.
func (h *Handler) sweepOwnerTodoHandOvers(ctx context.Context, workspaceID string) {
	q := agentrouter.OwnerTodoHandOverQuery{Within: ownerTodoSweepWithin, Limit: ownerTodoSweepBatch, WorkspaceID: workspaceID}
	for ctx.Err() == nil {
		page, err := h.routerStore().ListOwnerTodoHandOvers(ctx, q)
		if err != nil {
			slog.Warn("owner to-do: listing decisions to hand over failed", "error", err)
			return
		}
		for _, d := range page.Due {
			one, cancel := context.WithTimeout(ctx, ownerTodoHandOverTimeout)
			if err := h.handOverOwnerTodoDue(one, d); err != nil {
				slog.Warn("owner to-do: handing over a decision failed; the agent reads it on its next turn", "todo_id", d.TodoID, "error", err)
			}
			cancel()
		}
		if !page.More {
			return
		}
		q.After = page.Next
	}
}

// handOverOwnerTodoDue hands over one choice the sweep found, in a chat that
// still has the book.
func (h *Handler) handOverOwnerTodoDue(ctx context.Context, d agentrouter.OwnerTodoHandOver) error {
	chat, err := h.Queries.GetChatSessionInWorkspace(ctx, db.GetChatSessionInWorkspaceParams{
		ID: parseUUID(d.ChatSessionID), WorkspaceID: parseUUID(d.WorkspaceID),
	})
	if err != nil {
		return err
	}
	if in, err := h.ownerTodoEnabledForChat(ctx, todoChatOf(chat)); err != nil || !in {
		return err
	}
	h.handOverOwnerTodoDecision(ctx, chat, d.TodoID, d.DecidedAt)
	return nil
}

// ownerTodoDecisionMessage is the owner's message a decision writes into the
// chat. It names the to-do by its title, the option (its key and label), the
// to-do's id and its revision, so the agent can tell it from any other:
//
//	Decided in the to-do book: to-do "Merge?" → option "B": "No, wait" (to-do <id>, revision 3). Act on it, then run `multica todo ack <id>`.
//
// What the owner wrote with the choice on the to-do bar (M-795) comes with
// it, word for word, and the instruction asks the agent to keep it in the
// decision it records: a note to the option,
//
//	… → option "B": "No, wait", note "until Friday" (to-do <id>, revision 3). Act on it and keep the owner's note word for word in the decision you record, then run `multica todo ack <id>`.
//
// or their own answer instead of an option, which the agent asks about
// before acting when it is unclear:
//
//	… → own answer "Ship B to staging only" (to-do <id>, revision 3). Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record, then run `multica todo ack <id>`.
//
// It carries no number from the to-do bar: the owner reads to-dos by what
// they decide, and an agent echoing a number back tells them nothing (M-746).
// The title, key, label and the owner's words are JSON strings, so a " → "
// or a quote inside them never blurs where one ends (M-732). The owner's
// chat shows the message as one line instead, read from this exact form by
// packages/core/router/owner-todo-message.ts: keep the two in step. Choices
// made together go out in one message (ownerTodoDecisionsMessage).
func ownerTodoDecisionMessage(todo agentrouter.OwnerTodo) string {
	return agentrouter.OwnerTodoDecisionMessagePrefix + ownerTodoDecisionLine(todo)
}

// ownerTodoDecisionLine is one decision as the decision message words it,
// after the prefix.
func ownerTodoDecisionLine(todo agentrouter.OwnerTodo) string {
	// The owner's words go as they wrote them; blank words are none.
	note := ""
	if todo.OwnerNote != nil && strings.TrimSpace(*todo.OwnerNote) != "" {
		note = *todo.OwnerNote
	}
	var choice, act string
	switch {
	case todo.ChoseOther():
		choice, act = "own answer "+ownerTodoQuote(note), ownerTodoActOther
	default:
		option, _ := todo.Chosen()
		choice, act = "option "+ownerTodoQuote(option.Key), ownerTodoActPlain
		if option.Label != "" {
			choice += ": " + ownerTodoQuote(option.Label)
		}
		if note != "" {
			choice += ", note " + ownerTodoQuote(note)
			act = ownerTodoActNote
		}
	}
	return fmt.Sprintf("to-do %s → %s (to-do %s, revision %d). "+
		"%s, then run `multica todo ack %s`.",
		ownerTodoQuote(strings.TrimSpace(todo.Title)), choice, todo.ID, todo.Revision, act, todo.ID)
}

// What a decision message asks of the agent: act on the option; act on it
// and keep the owner's note; or act on the owner's own answer (M-795).
// packages/core/router/owner-todo-message.ts reads these exact phrases.
const (
	ownerTodoActPlain = "Act on it"
	ownerTodoActNote  = "Act on it and keep the owner's note word for word in the decision you record"
	ownerTodoActOther = "Act on what the owner wrote, asking them in the chat first if it is unclear, " +
		"and keep their answer word for word in the decision you record"
)

// ownerTodoQuote writes s as a JSON string, keeping non-ASCII text and
// <, >, & as they are.
func ownerTodoQuote(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// ownerTodoWakeBlocked says why the decision message cannot be sent: the
// agent is archived, the chat is no longer active, or the owner may no longer
// invoke the agent (skipped), or the agent cannot be read (failed). "" when
// nothing stands in the way. The decision then waits for the agent's next
// turn. Only the chat's owner, as a member, decides on its cards, so the
// message is theirs.
func (h *Handler) ownerTodoWakeBlocked(ctx context.Context, chat db.ChatSession, todo agentrouter.OwnerTodo) string {
	agent, err := h.Queries.GetAgent(ctx, chat.AgentID)
	if err != nil {
		slog.Warn("owner to-do: load chat agent for the decision message failed", "todo_id", todo.ID, "error", err)
		return ownerTodoWakeFailed
	}
	if agent.ArchivedAt.Valid || chat.Status != "active" {
		return ownerTodoWakeSkipped
	}
	owner := uuidToString(chat.CreatorID)
	if !h.canInvokeAgent(ctx, agent, "member", owner, owner, uuidToString(chat.WorkspaceID)) {
		return ownerTodoWakeSkipped
	}
	return ""
}

// sendOwnerTodoDecisions sends the decisions of the round started at
// roundAt into the chat as one message of the owner's, through the same path
// as the owner typing it. It first claims the hand-over on every card
// (agentrouter.Store.ClaimOwnerTodoHandOver) and sends only the cards it
// claimed, under the round's submission
// (agentrouter.OwnerTodoHandOverRoundSubmission): a card claimed for another
// chat or already marked sent is left out, and any second send for the round
// into the same chat, whatever cards it claimed, writes nothing. A server that stops between the
// claims and the send leaves the cards to the sweep, which claims them again;
// one that stops after the send, before the marks, leaves claims that keep
// each card to one message even once the chat is iterated and the old chat
// deleted. A hand-over that claimed other cards than the round's message
// holds marks those it holds with it and sends the rest on their own.
// Callers check ownerTodoWakeBlocked first.
func (h *Handler) sendOwnerTodoDecisions(ctx context.Context, chat db.ChatSession, roundAt time.Time, todos []agentrouter.OwnerTodo) string {
	userID := uuidToString(chat.CreatorID)
	workspaceID := uuidToString(chat.WorkspaceID)
	chatID := uuidToString(chat.ID)
	agent, err := h.Queries.GetAgent(ctx, chat.AgentID)
	if err != nil {
		slog.Warn("owner to-do: load chat agent for the decision message failed", "chat_session_id", chatID, "error", err)
		return ownerTodoWakeFailed
	}
	claimed := make([]agentrouter.OwnerTodo, 0, len(todos))
	claims := make([]string, 0, len(todos))
	for _, todo := range todos {
		if todo.DecidedAt == nil {
			continue
		}
		claim, err := h.routerStore().ClaimOwnerTodoHandOver(ctx, workspaceID, chatID, todo.ID, *todo.DecidedAt)
		if err != nil {
			slog.Warn("owner to-do: claiming the decision message failed; nothing sent, the sweep tries again", "todo_id", todo.ID, "error", err)
			return ownerTodoWakeFailed
		}
		if claim == "" {
			continue
		}
		claimed = append(claimed, todo)
		claims = append(claims, claim)
	}
	if len(claimed) == 0 {
		return ownerTodoWakeSkipped
	}
	submission := agentrouter.OwnerTodoHandOverRoundSubmission(chatID, roundAt)
	var content string
	var sent *service.DirectChatSendResult
	for tries := 0; ; tries++ {
		content = ownerTodoDecisionsMessage(claimed)
		sent, err = h.TaskService.SendDirectChatMessageWithSubmission(ctx, chat, agent, chat.CreatorID, content, nil, "member", chat.CreatorID, parseUUID(submission), service.ChatSendMode{})
		if !errors.Is(err, service.ErrChatSubmissionConflict) || tries == ownerTodoRoundSendTries {
			break
		}
		// Another hand-over of the round sent its message first, for the
		// cards it claimed: one that had claimed a card this one found
		// marked, or a sweep after a server stopped between the send and the
		// marks. The cards that message holds are marked with it; any left
		// go in a message of their own (OwnerTodoHandOverRestSubmission).
		messageID, held, err := h.ownerTodoRoundMessage(ctx, chat, submission)
		if err != nil {
			slog.Warn("owner to-do: reading the round's decision message failed; the sweep tries again",
				"chat_session_id", chatID, "todos", len(claimed), "error", err)
			return ownerTodoWakeFailed
		}
		var rest []agentrouter.OwnerTodo
		var restClaims, restIDs []string
		for i, todo := range claimed {
			if strings.Contains(held, "(to-do "+todo.ID+", revision ") {
				h.markOwnerTodoHandedOver(ctx, chat, todo, claims[i], messageID)
				continue
			}
			rest, restClaims, restIDs = append(rest, todo), append(restClaims, claims[i]), append(restIDs, todo.ID)
		}
		if len(rest) == 0 {
			return ownerTodoWakeSent
		}
		claimed, claims = rest, restClaims
		submission = agentrouter.OwnerTodoHandOverRestSubmission(submission, restIDs)
	}
	if err != nil {
		slog.Warn("owner to-do: decision message failed; the sweep tries again, or the agent reads the decision on its next turn",
			"chat_session_id", chatID, "todos", len(claimed), "error", err)
		return ownerTodoWakeFailed
	}
	markAll := func(messageID string) {
		for i, todo := range claimed {
			h.markOwnerTodoHandedOver(ctx, chat, todo, claims[i], messageID)
		}
	}
	if sent.Replayed {
		if sent.Acceptance != nil {
			markAll(sent.Acceptance.MessageID)
		}
		return ownerTodoWakeSent
	}
	markAll(uuidToString(sent.Message.ID))
	if sent.Steered {
		h.notifyTaskSupplementAvailable(ctx, sent.Task)
	}
	h.publishChat(protocol.EventChatMessage, workspaceID, "member", userID, chatID, protocol.ChatMessagePayload{
		ChatSessionID: chatID,
		MessageID:     uuidToString(sent.Message.ID),
		Role:          "user",
		Content:       content,
		TaskID:        uuidToString(sent.Message.TaskID),
		CreatedAt:     timestampToString(sent.Message.CreatedAt),
	})
	return ownerTodoWakeSent
}

// markOwnerTodoHandedOver marks the hand-over claimed under claim sent, in
// messageID. A failure is logged and changes nothing that matters: the claim
// already keeps the message to one, and the sweep finds the message while its
// chat stands.
func (h *Handler) markOwnerTodoHandedOver(ctx context.Context, chat db.ChatSession, todo agentrouter.OwnerTodo, claim, messageID string) {
	if messageID == "" {
		return
	}
	if err := ownerTodoMarkHandedOver(h.routerStore(), ctx, uuidToString(chat.WorkspaceID), todo.ID, claim, messageID); err != nil {
		slog.Warn("owner to-do: marking the decision message sent failed", "todo_id", todo.ID, "error", err)
	}
}

// ListAgentOwnerTodos is the book of the calling run's chat. With all=true it
// includes the latest acked and withdrawn items. A choice the owner can
// still undo shows as settling, without the option (OwnerTodo.ForAgent).
func (h *Handler) ListAgentOwnerTodos(w http.ResponseWriter, r *http.Request) {
	chat, _, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	todos, err := h.routerStore().ListOwnerTodos(r.Context(), chat.WorkspaceID, chat.ChatSessionID, r.URL.Query().Get("all") == "true")
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	for i := range todos {
		todos[i] = todos[i].ForAgent()
	}
	writeJSON(w, http.StatusOK, map[string]any{"chat_session_id": chat.ChatSessionID, "todos": todos})
}

func (h *Handler) GetAgentOwnerTodo(w http.ResponseWriter, r *http.Request) {
	chat, _, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	todo, err := h.routerStore().GetOwnerTodo(r.Context(), chat.WorkspaceID, chat.ChatSessionID, uuidToString(todoID))
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, todo.ForAgent())
}

// OwnerTodoRequest is what an agent writes. Issue is an issue id or
// identifier; "" clears it on an update.
type OwnerTodoRequest struct {
	Title          *string                       `json:"title"`
	Why            *string                       `json:"why"`
	Options        []agentrouter.OwnerTodoOption `json:"options"`
	Recommendation *string                       `json:"recommendation"`
	NotCovered     *string                       `json:"not_covered"`
	Scope          *string                       `json:"scope"`
	Issue          *string                       `json:"issue"`
	// Kind is decision (the default), merge or deploy; Head the commit SHA
	// a merge or deploy approval is for ("" clears it on an update).
	Kind *string `json:"kind"`
	Head *string `json:"head"`
	// Revision, on an update, is the revision the agent read; 0 skips the
	// check.
	Revision int `json:"revision"`
}

// todoInput resolves the request's issue and returns the store input.
func (h *Handler) todoInput(w http.ResponseWriter, r *http.Request, req OwnerTodoRequest) (agentrouter.OwnerTodoInput, bool) {
	in := agentrouter.OwnerTodoInput{
		Title: req.Title, Why: req.Why, Options: req.Options, Recommendation: req.Recommendation,
		NotCovered: req.NotCovered, Scope: req.Scope, Kind: req.Kind, Head: req.Head,
	}
	if req.Issue != nil {
		ref := strings.TrimSpace(*req.Issue)
		id := ""
		if ref != "" {
			issue, ok := h.loadIssueForUser(w, r, ref)
			if !ok {
				return agentrouter.OwnerTodoInput{}, false
			}
			id = uuidToString(issue.ID)
		}
		in.IssueID = &id
	}
	return in, true
}

func (h *Handler) AddOwnerTodo(w http.ResponseWriter, r *http.Request) {
	chat, taskID, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	var req OwnerTodoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in, ok := h.todoInput(w, r, req)
	if !ok {
		return
	}
	todo, err := h.routerStore().AddOwnerTodo(r.Context(), chat, taskID, in)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(chat, todo.ID, "added", "agent", chat.AgentID)
	writeJSON(w, http.StatusCreated, todo)
}

func (h *Handler) UpdateOwnerTodo(w http.ResponseWriter, r *http.Request) {
	chat, _, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	var req OwnerTodoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in, ok := h.todoInput(w, r, req)
	if !ok {
		return
	}
	todo, err := h.routerStore().UpdateOwnerTodo(r.Context(), chat, uuidToString(todoID), req.Revision, in)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(chat, todo.ID, "updated", "agent", chat.AgentID)
	writeJSON(w, http.StatusOK, todo)
}

func (h *Handler) WithdrawOwnerTodo(w http.ResponseWriter, r *http.Request) {
	chat, _, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	todo, err := h.routerStore().WithdrawOwnerTodo(r.Context(), chat, uuidToString(todoID), req.Reason)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(chat, todo.ID, "withdrawn", "agent", chat.AgentID)
	writeJSON(w, http.StatusOK, todo)
}

func (h *Handler) AckOwnerTodo(w http.ResponseWriter, r *http.Request) {
	chat, _, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	todo, err := h.routerStore().AckOwnerTodo(r.Context(), chat, uuidToString(todoID))
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(chat, todo.ID, "acked", "agent", chat.AgentID)
	writeJSON(w, http.StatusOK, todo)
}

// RecordOwnerTodoChoiceRequest is a choice the owner typed in the chat, which
// the agent records on its card. The server finds the owner's message
// itself; key and revision are what the agent read.
type RecordOwnerTodoChoiceRequest struct {
	OptionKey string `json:"option_key"`
	// Revision is the revision of the card the agent read.
	Revision int `json:"revision"`
}

// RecordOwnerTodoChoice records, for the owner, a choice they typed in the
// chat instead of choosing on the card. The agent is already in the turn
// that read the owner's message, so unlike the owner's own choice it sends no
// message into the chat; the bar refreshes and marks the decision as recorded
// by the agent. Only a chat on the book's rules records: a pilot chat with
// owner_todo_all off answers 404, as it did in the pilot.
func (h *Handler) RecordOwnerTodoChoice(w http.ResponseWriter, r *http.Request) {
	chat, taskID, ok := h.agentTodoChat(w, r)
	if !ok {
		return
	}
	if rules, err := h.ownerTodoRulesForChat(r.Context(), chat); err != nil {
		h.ownerTodoFail(w, r, err)
		return
	} else if !rules {
		writeError(w, http.StatusNotFound, "this chat does not record typed choices; ask the owner to choose in the to-do bar")
		return
	}
	todoID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "todoId"), "to-do id")
	if !ok {
		return
	}
	var req RecordOwnerTodoChoiceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	todo, err := h.routerStore().RecordOwnerTodoChoice(r.Context(), chat, uuidToString(todoID), req.OptionKey, req.Revision, taskID)
	if err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	h.publishOwnerTodoChanged(chat, todo.ID, "decided", "agent", chat.AgentID)
	writeJSON(w, http.StatusOK, todo)
}

// RecordOwnerTodoViewRequest is the to-do bar the owner's client showed while
// they wrote a chat message, the text it is about to send and the
// submission_id it will send it with: the cards with their revision, option
// keys and whether each is confirmed (on the bar, unchanged, from when they
// began writing until the send).
type RecordOwnerTodoViewRequest struct {
	SubmissionID string                          `json:"submission_id"`
	Content      string                          `json:"content"`
	Cards        []agentrouter.OwnerTodoViewCard `json:"cards"`
}

// RecordOwnerTodoView records, right before the owner's client sends a chat
// message under submission_id, what its to-do bar showed while they wrote
// it, so a choice typed in that message is recorded only on a card that
// stayed unchanged while they wrote, at its revision. It commits before the send, so the report is
// there before the message's turn can start, and it belongs to that one
// send. Only the chat's owner, and only in a chat on the book's rules.
func (h *Handler) RecordOwnerTodoView(w http.ResponseWriter, r *http.Request) {
	_, todoChat, ok := h.ownerTodoChat(w, r)
	if !ok {
		return
	}
	if rules, err := h.ownerTodoRulesForChat(r.Context(), todoChat); err != nil {
		h.ownerTodoFail(w, r, err)
		return
	} else if !rules {
		writeError(w, http.StatusNotFound, "this chat does not record typed choices")
		return
	}
	var req RecordOwnerTodoViewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := h.routerStore().RecordOwnerTodoView(r.Context(), todoChat, req.SubmissionID, req.Content, req.Cards); err != nil {
		h.ownerTodoFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ownerTodoBook is what a chat turn knows of its chat's book.
type ownerTodoBook struct {
	// has: the chat has the book (the to-do line).
	has bool
	// rules: the chat runs on the book's rules (its Super Agent note).
	rules bool
}

// ownerTodoBookOfTask reads the book of a chat task's chat. A failed read
// counts as no book: it must not cost the turn, which then gets the rules of
// a chat without the book.
func (h *Handler) ownerTodoBookOfTask(ctx context.Context, task *db.AgentTaskQueue, agent db.Agent) ownerTodoBook {
	if !task.ChatSessionID.Valid {
		return ownerTodoBook{}
	}
	chat := agentrouter.OwnerTodoChat{WorkspaceID: uuidToString(agent.WorkspaceID), ChatSessionID: uuidToString(task.ChatSessionID)}
	has, err := h.ownerTodoEnabledForChat(ctx, chat)
	if err == nil && has {
		var rules bool
		if rules, err = h.ownerTodoRulesForChat(ctx, chat); err == nil {
			return ownerTodoBook{has: true, rules: rules}
		}
	}
	if err != nil {
		slog.Warn("owner to-do: book lookup failed; claiming as a chat without the book",
			"task_id", uuidToString(task.ID), "chat_session_id", uuidToString(task.ChatSessionID), "error", err)
	}
	return ownerTodoBook{}
}

// ownerTodoTurnNote is the to-do line of a chat turn, or "" when the chat
// has no book or the read fails, which must not cost the turn.
func (h *Handler) ownerTodoTurnNote(ctx context.Context, task *db.AgentTaskQueue, agent db.Agent, book ownerTodoBook) string {
	if !book.has {
		return ""
	}
	chat := agentrouter.OwnerTodoChat{WorkspaceID: uuidToString(agent.WorkspaceID), ChatSessionID: uuidToString(task.ChatSessionID)}
	open, decided, settling, err := h.routerStore().OwnerTodoCounts(ctx, chat.WorkspaceID, chat.ChatSessionID)
	if err != nil {
		slog.Warn("owner to-do: turn note read failed; claiming without it",
			"task_id", uuidToString(task.ID), "chat_session_id", uuidToString(task.ChatSessionID), "error", err)
		return ""
	}
	return agentrouter.OwnerTodoTurnNote(open, decided, settling, book.rules)
}
