// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package featureflags

import (
	"context"
	"testing"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

func TestChatIterateV1DefaultsOff(t *testing.T) {
	ctx := context.Background()
	if ChatIterateV1Enabled(ctx, featureflag.NewService(featureflag.NewStaticProvider())) {
		t.Fatal("chat_iterate_v1 must default to off")
	}
	provider := featureflag.NewStaticProvider()
	provider.Set(ChatIterateV1, featureflag.Rule{Default: true})
	if !ChatIterateV1Enabled(ctx, featureflag.NewService(provider)) {
		t.Fatal("chat_iterate_v1 switched on reads as off")
	}
}

// The chat header offers "Continue in a new chat" only while the flag is on.
func TestFrontendChatIterateFollowsTheFlag(t *testing.T) {
	for _, on := range []bool{true, false} {
		provider := featureflag.NewStaticProvider()
		provider.Set(ChatIterateV1, featureflag.Rule{Default: on})
		got, ok := EvaluateFrontendPublicFlags(context.Background(), featureflag.NewService(provider))[ChatIterateV1]
		if !ok || got != on {
			t.Errorf("chat_iterate_v1=%v: published %v (present %v)", on, got, ok)
		}
	}
}
