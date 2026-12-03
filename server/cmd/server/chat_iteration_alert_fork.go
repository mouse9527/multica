// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/realtime"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// registerChatIterationAlerts delivers an iterated chat's alert the way
// registerChatReplyNotifications delivers a finished turn's reply alert: to
// the chat owner's connections in every workspace, as a
// chat:reply_notification, once the owner is confirmed to still be a member
// of the chat's workspace. The alert carries only the new chat's title and a
// short summary, never chat content. registerListeners treats
// chatiterate.AlertEvent as personal, so it is not also sent to the workspace.
func registerChatIterationAlerts(bus *events.Bus, b realtime.Broadcaster, membership chatReplyMembership) {
	bus.Subscribe(chatiterate.AlertEvent, func(e events.Event) {
		p, ok := e.Payload.(chatiterate.AlertPayload)
		if !ok || p.ChatSessionID == "" || p.ChatSessionID != e.ChatSessionID || p.WorkspaceID != e.WorkspaceID ||
			e.ChatSessionOwnerID == "" || e.WorkspaceID == "" || membership == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		member, err := membership.IsMember(ctx, e.ChatSessionOwnerID, e.WorkspaceID)
		if err != nil || !member {
			if err != nil {
				slog.Warn("chat iteration alert membership lookup failed", "workspace_id", e.WorkspaceID, "error", err)
			}
			return
		}
		data, err := json.Marshal(map[string]any{
			"type": protocol.EventChatReplyNotification, "payload": p,
			"actor_id": e.ActorID, "actor_type": e.ActorType,
		})
		if err != nil {
			return
		}
		realtime.M.RecordEvent(protocol.EventChatReplyNotification)
		b.SendToUser(e.ChatSessionOwnerID, data)
	})
}
