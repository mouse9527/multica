// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package featureflags

import (
	"context"
	"testing"

	"github.com/multica-ai/multica/server/pkg/featureflag"
)

func ownerTodoFlags(routerChat, ownerTodo bool) *featureflag.Service {
	provider := featureflag.NewStaticProvider()
	provider.Set(RouterV1, featureflag.Rule{Default: routerChat})
	provider.Set(RouterDispatch, featureflag.Rule{Default: routerChat})
	provider.Set(RouterChat, featureflag.Rule{Default: routerChat})
	provider.Set(OwnerTodoV1, featureflag.Rule{Default: ownerTodo})
	return featureflag.NewService(provider)
}

// The book is off by default, and needs router_chat: it lives in chats.
func TestOwnerTodoV1DefaultsOffAndNeedsRouterChat(t *testing.T) {
	ctx := context.Background()
	if OwnerTodoV1Enabled(ctx, featureflag.NewService(featureflag.NewStaticProvider())) {
		t.Fatal("owner_todo_v1 must default to off")
	}
	if OwnerTodoV1Enabled(ctx, ownerTodoFlags(false, true)) {
		t.Fatal("owner_todo_v1 without router_chat reads as on")
	}
	if !OwnerTodoV1Enabled(ctx, ownerTodoFlags(true, true)) {
		t.Fatal("owner_todo_v1 with router_chat reads as off")
	}
}

// The pilot list limits the book to the listed agents; without one every
// agent has it, and with the flag off none does.
func TestOwnerTodoPilotList(t *testing.T) {
	const pilot = "0190f0aa-0000-7000-8000-000000000001"
	const other = "0190f0aa-0000-7000-8000-000000000002"
	ctx := context.Background()

	t.Setenv(OwnerTodoAgentsEnv, "")
	if !OwnerTodoEnabledForAgent(ctx, ownerTodoFlags(true, true), other) {
		t.Fatal("without a pilot list every agent has the book")
	}
	t.Setenv(OwnerTodoAgentsEnv, " "+pilot+" , 0190f0aa-0000-7000-8000-000000000009")
	if !OwnerTodoEnabledForAgent(ctx, ownerTodoFlags(true, true), pilot) {
		t.Fatal("a listed agent must have the book")
	}
	if OwnerTodoEnabledForAgent(ctx, ownerTodoFlags(true, true), other) {
		t.Fatal("an agent outside the pilot list has the book")
	}
	if OwnerTodoEnabledForAgent(ctx, ownerTodoFlags(true, false), pilot) {
		t.Fatal("with owner_todo_v1 off no agent has the book")
	}
}

// The web client shows the bar only while the flag is on.
func TestFrontendOwnerTodoFollowsTheFlag(t *testing.T) {
	for _, on := range []bool{true, false} {
		got, ok := EvaluateFrontendPublicFlags(context.Background(), ownerTodoFlags(true, on))[OwnerTodoV1]
		if !ok || got != on {
			t.Errorf("owner_todo_v1=%v: published %v (present %v)", on, got, ok)
		}
	}
}
