// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package featureflags

import (
	"context"
	"os"
	"strings"

	"github.com/google/uuid"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// OwnerTodoV1 gates the owner's to-do book in chats (FF_OWNER_TODO_V1): the
// to-do API and CLI, the to-do bar in the chat, and the line every chat turn
// gets about open items. It only takes effect with RouterChat on, and only in
// the chats of the pilot (OwnerTodoSubscriptionsEnv). Off by default; off
// means upstream behavior.
const OwnerTodoV1 = "owner_todo_v1"

// OwnerTodoSubscriptionsEnv names the Super Agent chats that have the book
// while it is piloted: comma-separated Router subscription UUIDs. A chat has
// the book while one of these subscriptions is bound to it, so the pilot
// follows the chat when it is iterated (the iteration rebinds its
// subscriptions), and the agent's other chats stay outside it. Unset or empty
// means no chat has the book.
const OwnerTodoSubscriptionsEnv = "MULTICA_OWNER_TODO_SUBSCRIPTIONS"

func OwnerTodoV1Enabled(ctx context.Context, flags *featureflag.Service) bool {
	return RouterChatEnabled(ctx, flags) && flags.IsEnabled(ctx, OwnerTodoV1, false)
}

// OwnerTodoPilotSubscriptions returns the pilot's subscriptions while the
// book is on, or nil: off, or no subscription listed. Entries that are not
// UUIDs are ignored.
func OwnerTodoPilotSubscriptions(ctx context.Context, flags *featureflag.Service) []string {
	if !OwnerTodoV1Enabled(ctx, flags) {
		return nil
	}
	return parseOwnerTodoSubscriptions(os.Getenv(OwnerTodoSubscriptionsEnv))
}

func parseOwnerTodoSubscriptions(list string) []string {
	var out []string
	for _, raw := range strings.Split(list, ",") {
		id, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		out = append(out, id.String())
	}
	return out
}
