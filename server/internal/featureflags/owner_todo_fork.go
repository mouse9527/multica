// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package featureflags

import (
	"context"
	"os"
	"strings"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// OwnerTodoV1 gates the owner's to-do book in chats (FF_OWNER_TODO_V1): the
// to-do API and CLI, the to-do bar in the chat, and the line every chat turn
// gets about open items. It only takes effect with RouterChat on. Off by
// default; off means upstream behavior.
const OwnerTodoV1 = "owner_todo_v1"

// OwnerTodoAgentsEnv limits the book to the chats of the listed agents
// (comma-separated agent UUIDs) while it is piloted. Unset or empty means
// every agent's chats.
const OwnerTodoAgentsEnv = "MULTICA_OWNER_TODO_AGENTS"

func OwnerTodoV1Enabled(ctx context.Context, flags *featureflag.Service) bool {
	return RouterChatEnabled(ctx, flags) && flags.IsEnabled(ctx, OwnerTodoV1, false)
}

// OwnerTodoEnabledForAgent reports whether the chats of agentID have the
// book: the flag is on and the agent is in the pilot list, when there is one.
func OwnerTodoEnabledForAgent(ctx context.Context, flags *featureflag.Service, agentID string) bool {
	if !OwnerTodoV1Enabled(ctx, flags) {
		return false
	}
	return ownerTodoAgentListed(os.Getenv(OwnerTodoAgentsEnv), agentID)
}

func ownerTodoAgentListed(list, agentID string) bool {
	if strings.TrimSpace(list) == "" {
		return true
	}
	for _, id := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(id), agentID) {
			return true
		}
	}
	return false
}
