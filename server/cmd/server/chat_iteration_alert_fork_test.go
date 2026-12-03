// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).

package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func chatIterationAlertEvent() events.Event {
	return events.Event{
		Type: chatiterate.AlertEvent, WorkspaceID: "source", ActorType: "system",
		ChatSessionID: "new-chat", ChatSessionOwnerID: "owner",
		Payload: chatiterate.AlertPayload{
			ChatReplyNotificationPayload: protocol.ChatReplyNotificationPayload{
				WorkspaceID: "source", ChatSessionID: "new-chat", MessageID: "carryover",
				Title: "Mika（续 7）", Body: "对话已从「Mika（续 6）」移到这里继续（手动迭代），原对话已归档。",
			},
			IteratedFromChatSessionID: "old-chat",
		},
	}
}

// The alert reaches the owner in whichever workspace they have open, like a
// finished turn's reply alert, and never the source workspace's other members.
func TestChatIterationAlertReachesTheOwnerInEveryWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name   string
		member bool
		err    error
	}{
		{"member", true, nil}, {"removed", false, nil}, {"lookup failure", false, errors.New("unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := events.New()
			fb := &fakeBroadcaster{}
			registerListeners(bus, fb)
			registerChatIterationAlerts(bus, fb, chatMembershipFunc(func(ctx context.Context, userID, workspaceID string) (bool, error) {
				if userID != "owner" || workspaceID != "source" {
					t.Fatalf("membership checked against %s/%s", workspaceID, userID)
				}
				if _, bounded := ctx.Deadline(); !bounded {
					t.Fatal("membership lookup must have a deadline")
				}
				return tc.member, tc.err
			}))
			bus.Publish(chatIterationAlertEvent())

			if len(fb.scopeCalls) != 0 || len(fb.workspaceCalls) != 0 || fb.broadcastCalled != 0 {
				t.Fatalf("the alert must not be fanned out to a workspace: scope %+v, workspace %+v, broadcast %d",
					fb.scopeCalls, fb.workspaceCalls, fb.broadcastCalled)
			}
			if !tc.member || tc.err != nil {
				if len(fb.userCalls) != 0 {
					t.Fatal("alert delivered without source membership")
				}
				return
			}
			if len(fb.userCalls) != 1 || fb.userCalls[0].userID != "owner" || len(fb.userCalls[0].exclude) != 0 {
				t.Fatalf("alert must reach only the owner's connections in every workspace: %+v", fb.userCalls)
			}
			var frame struct {
				Type    string         `json:"type"`
				Payload map[string]any `json:"payload"`
			}
			if err := json.Unmarshal(fb.userCalls[0].msg, &frame); err != nil {
				t.Fatal(err)
			}
			if frame.Type != protocol.EventChatReplyNotification || frame.Payload["workspace_id"] != "source" ||
				frame.Payload["chat_session_id"] != "new-chat" || frame.Payload["message_id"] != "carryover" ||
				frame.Payload["iterated_from_chat_session_id"] != "old-chat" || frame.Payload["title"] != "Mika（续 7）" {
				t.Fatalf("incorrect alert frame: %+v", frame)
			}
		})
	}
}

func TestChatIterationAlertDropsMismatchedEvents(t *testing.T) {
	for name, mutate := range map[string]func(*events.Event){
		"no owner":           func(e *events.Event) { e.ChatSessionOwnerID = "" },
		"other workspace":    func(e *events.Event) { e.WorkspaceID = "elsewhere" },
		"other chat":         func(e *events.Event) { e.ChatSessionID = "another-chat" },
		"wrong payload type": func(e *events.Event) { e.Payload = protocol.ChatReplyNotificationPayload{} },
	} {
		t.Run(name, func(t *testing.T) {
			bus := events.New()
			fb := &fakeBroadcaster{}
			registerChatIterationAlerts(bus, fb, chatMembershipFunc(func(context.Context, string, string) (bool, error) {
				return true, nil
			}))
			e := chatIterationAlertEvent()
			mutate(&e)
			bus.Publish(e)
			if len(fb.userCalls) != 0 {
				t.Fatalf("mismatched alert delivered: %+v", fb.userCalls)
			}
		})
	}
}
