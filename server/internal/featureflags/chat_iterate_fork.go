// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package featureflags

import (
	"context"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

// ChatIterateV1 gates the fork's chat iteration (FF_CHAT_ITERATE_V1): the
// "Continue in a new chat" action and its API, and the server's automatic
// iteration of a chat whose context grew past its token threshold. Off by
// default; off means upstream behavior.
const ChatIterateV1 = "chat_iterate_v1"

func ChatIterateV1Enabled(ctx context.Context, flags *featureflag.Service) bool {
	return flags.IsEnabled(ctx, ChatIterateV1, false)
}
