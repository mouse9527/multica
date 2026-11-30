// Added by the mouse9527/multica fork: the chat message kinds the fork adds
// (M-96, M-141).

package handler

import (
	"testing"

	"github.com/multica-ai/multica/server/internal/chatiterate"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

// TestNormalizeMessageKindKeepsRouterBatch: the API passes a Router batch and
// a chat iteration's carryover and notice through with their own kinds, keeps
// upstream's kinds, and still degrades an unknown or empty kind to 'message'.
func TestNormalizeMessageKindKeepsRouterBatch(t *testing.T) {
	for _, tc := range [][2]string{
		{protocol.ChatMessageKindRouterBatch, protocol.ChatMessageKindRouterBatch},
		{chatiterate.KindCarryover, chatiterate.KindCarryover},
		{chatiterate.KindNotice, chatiterate.KindNotice},
		{protocol.ChatMessageKindNoResponse, protocol.ChatMessageKindNoResponse},
		{protocol.ChatMessageKindWakeup, protocol.ChatMessageKindWakeup},
		{protocol.ChatMessageKindMessage, protocol.ChatMessageKindMessage},
		{"", protocol.ChatMessageKindMessage},
		{"some_future_kind", protocol.ChatMessageKindMessage},
	} {
		if got := normalizeMessageKind(tc[0]); got != tc[1] {
			t.Errorf("normalizeMessageKind(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}
