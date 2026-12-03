// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).

package chatiterate

import "github.com/multica-ai/multica/server/pkg/protocol"

// AlertEvent is the in-process bus event an iteration's owner alert travels
// on. The realtime layer treats it as a personal event, so it is never fanned
// out to a workspace: cmd/server checks that the owner is still a member of
// the chat's workspace and sends it to every connection of theirs, in any
// workspace, as a chat:reply_notification — the way a finished chat turn's
// reply alert reaches its owner.
const AlertEvent = "chat:iteration_alert"

// AlertPayload is the alert for an iterated chat's continuation: a reply alert
// for the new chat plus the chat it came from. Clients that do not know the
// extra field show it as a reply alert; the web also shows it in the app.
type AlertPayload struct {
	protocol.ChatReplyNotificationPayload
	IteratedFromChatSessionID string `json:"iterated_from_chat_session_id"`
}
