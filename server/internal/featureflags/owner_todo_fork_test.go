// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package featureflags

import (
	"context"
	"reflect"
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

// The pilot names chats; without any, no chat has the book, and with
// the flag off no chat has it, though the list still reads for iterations.
func TestOwnerTodoPilotChats(t *testing.T) {
	const chat = "0190f0aa-0000-7000-8000-000000000001"
	ctx := context.Background()

	t.Setenv(OwnerTodoChatsEnv, "")
	if got := OwnerTodoPilotChats(ctx, ownerTodoFlags(true, true)); got != nil {
		t.Fatalf("empty pilot list = %v, want none", got)
	}
	t.Setenv(OwnerTodoChatsEnv, " "+chat+" , not-a-uuid,")
	if got := OwnerTodoPilotChats(ctx, ownerTodoFlags(true, true)); !reflect.DeepEqual(got, []string{chat}) {
		t.Fatalf("pilot list = %v, want [%s]", got, chat)
	}
	if got := OwnerTodoPilotChats(ctx, ownerTodoFlags(true, false)); got != nil {
		t.Fatalf("with owner_todo_v1 off the pilot list = %v, want none", got)
	}
	// Iterations carry a listed chat's pilot while the book is off.
	if got := OwnerTodoListedChats(); !reflect.DeepEqual(got, []string{chat}) {
		t.Fatalf("listed chats = %v, want [%s] whatever the flag", got, chat)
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
