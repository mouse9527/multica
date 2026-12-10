// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), in every Super Agent chat (M-714).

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
// the chats of the pilot (OwnerTodoChatsEnv). Off by default; off means
// upstream behavior.
const OwnerTodoV1 = "owner_todo_v1"

// OwnerTodoChatsEnv names the chats that have the book while it is piloted:
// comma-separated chat session UUIDs. The pilot of a listed chat moves with
// its book when the chat is iterated (router_owner_todo_pilot), so it follows
// the conversation whatever happens to the chat's Router subscriptions, and
// the agent's other chats stay outside it. Unset or empty means no chat has
// the book.
const OwnerTodoChatsEnv = "MULTICA_OWNER_TODO_CHATS"

func OwnerTodoV1Enabled(ctx context.Context, flags *featureflag.Service) bool {
	return RouterChatEnabled(ctx, flags) && flags.IsEnabled(ctx, OwnerTodoV1, false)
}

// OwnerTodoAll gives the book to every Super Agent chat (FF_OWNER_TODO_ALL),
// not only the pilot's: every chat a Router subscription is bound to, and the
// chats they are iterated into. Those chats ask the owner through the book
// and stop ending replies with the numbered 「需要你处理」 list. It only takes
// effect with OwnerTodoV1 on. Off by default; turning it off brings back the
// pilot alone and the earlier rules in every other chat.
const OwnerTodoAll = "owner_todo_all"

func OwnerTodoAllEnabled(ctx context.Context, flags *featureflag.Service) bool {
	return OwnerTodoV1Enabled(ctx, flags) && flags.IsEnabled(ctx, OwnerTodoAll, false)
}

// OwnerTodoPilotChats returns the chats listed for the pilot while the book
// is on, or nil: off, or no chat listed. Entries that are not UUIDs are
// ignored.
func OwnerTodoPilotChats(ctx context.Context, flags *featureflag.Service) []string {
	if !OwnerTodoV1Enabled(ctx, flags) {
		return nil
	}
	return OwnerTodoListedChats()
}

// OwnerTodoListedChats returns the listed chats whether or not the book is
// on: an iteration while it is off still carries a listed chat's pilot to
// the new chat, so turning it back on finds the book there.
func OwnerTodoListedChats() []string {
	return parseOwnerTodoChats(os.Getenv(OwnerTodoChatsEnv))
}

func parseOwnerTodoChats(list string) []string {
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
