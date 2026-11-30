// Added by the mouse9527/multica fork: the chat message kinds the fork adds
// (M-96), kept out of upstream's switch in chat.go (M-141).

package handler

import (
	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// forkChatMessageKind is where normalizeMessageKind sends a kind upstream
// does not know. A Router event batch and a chat iteration's carryover and
// notice (M-353) keep their kinds so clients render them as collapsed cards;
// anything else degrades to 'message' as upstream's default does. A carryover
// degraded to 'message' rendered as one very long reply at the top of every
// iterated chat (M-360).
// chat.go calls it from its default branch, one line below the cases, so a
// kind upstream adds there merges without touching the fork's line.
func forkChatMessageKind(kind string) string {
	switch kind {
	case protocol.ChatMessageKindRouterBatch, chatiterate.KindCarryover, chatiterate.KindNotice:
		return kind
	}
	return protocol.ChatMessageKindMessage
}
