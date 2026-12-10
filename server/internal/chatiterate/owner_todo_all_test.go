// Added by the mouse9527/multica fork: the handoff of a chat with the owner's to-do book (M-714).

package chatiterate

import (
	"context"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/internal/util"
)

const (
	handoffAsksForTheList = "结尾单独一节「需要你处理」"
	handoffPointsAtBook   = "这个对话有待办账本"
)

// A chat with the book asks its first reply for no 「需要你处理」 list: the
// cards moved along, and what has no card yet becomes one.
func TestBuildHandoffWithTheBook(t *testing.T) {
	asks := "## 需要你处理\n1. M-20 是否合并：A 现在合并；B 等复审。"
	book := BuildHandoff(Material{OldTitle: "Mika", Trigger: TriggerManual, SuperAgent: true, OwnerAsks: asks, OwnerTodoBook: true})
	for _, want := range []string{handoffPointsAtBook, "`multica todo list`", "`multica todo add`", "「Owner 待办账本」", "结尾不写「需要你处理」", asks} {
		if !strings.Contains(book, want) {
			t.Errorf("handoff with the book lacks %q:\n%s", want, book)
		}
	}
	if strings.Contains(book, handoffAsksForTheList) || strings.Contains(book, "写「目前没有」") {
		t.Errorf("handoff with the book still asks for the list:\n%s", book)
	}
	without := BuildHandoff(Material{OldTitle: "Mika", Trigger: TriggerManual, SuperAgent: true, OwnerAsks: asks})
	if !strings.Contains(without, handoffAsksForTheList) || strings.Contains(without, handoffPointsAtBook) {
		t.Errorf("handoff without the book changed:\n%s", without)
	}
}

// The iteration asks the hook about the new chat, after the bindings moved
// there, so a Super Agent chat's continuation gets the book's handoff and a
// plain chat's does not.
func TestIterateHandoffFollowsTheBookOfTheNewChat(t *testing.T) {
	e := newEnv(t)
	var asked []string
	e.svc.OwnerTodoBook = func(ctx context.Context, q Querier, workspaceID, chatSessionID string) (bool, error) {
		asked = append(asked, chatSessionID)
		return agentrouter.ChatHasOwnerTodoRules(ctx, q, workspaceID, chatSessionID, agentrouter.OwnerTodoScope{All: true})
	}

	old := e.chat()
	e.message(old, "user", "hello")
	e.superAgent(old)
	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	if newChat := util.UUIDToString(res.New.ID); len(asked) != 1 || asked[0] != newChat {
		t.Fatalf("asked about %v, want only the new chat %s", asked, newChat)
	}
	if !strings.Contains(res.Handoff, handoffPointsAtBook) || strings.Contains(res.Handoff, handoffAsksForTheList) {
		t.Fatalf("handoff of a Super Agent chat with the book:\n%s", res.Handoff)
	}

	plain := e.chat()
	e.message(plain, "user", "hello")
	res, err = e.iterate(plain)
	if err != nil {
		t.Fatalf("iterate a plain chat: %v", err)
	}
	if strings.Contains(res.Handoff, handoffPointsAtBook) {
		t.Fatalf("handoff of a chat without the book:\n%s", res.Handoff)
	}
}
