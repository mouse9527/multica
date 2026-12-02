// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNextTitle(t *testing.T) {
	for _, tc := range []struct{ old, agent, want string }{
		{"Mika", "Mika", "Mika（续 2）"},
		{"Mika（续 2）", "Mika", "Mika（续 3）"},
		{"周报（续 9）", "", "周报（续 10）"},
		{"", "Mika", "Mika（续 2）"},
		{"  ", "", "Chat（续 2）"},
	} {
		if got := NextTitle(tc.old, tc.agent); got != tc.want {
			t.Errorf("NextTitle(%q, %q) = %q, want %q", tc.old, tc.agent, got, tc.want)
		}
	}
	long := NextTitle(strings.Repeat("长", 300), "")
	if n := utf8.RuneCountInString(long); n != maxTitleRunes || !strings.HasSuffix(long, "（续 2）") {
		t.Fatalf("long title = %d runes (%q…), want %d ending in the continuation", n, long[:12], maxTitleRunes)
	}
}

func history(n int, size int) []HistoryMessage {
	base := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)
	out := make([]HistoryMessage, n)
	for i := range out {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		out[i] = HistoryMessage{
			Role:      role,
			Kind:      "message",
			Content:   fmt.Sprintf("msg-%03d %s", i, strings.Repeat("x", size)),
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}
	}
	return out
}

func TestBuildCarryoverKeepsTheNewestMessagesWithinBudget(t *testing.T) {
	h := history(100, 1000)
	got := BuildCarryover(Material{OldTitle: "Mika", OldChatID: "old-id", AgentName: "Mika", Trigger: TriggerManual, History: h})

	if !strings.HasPrefix(got, CarryoverLabel+"\n") {
		t.Fatalf("carryover must open with its label: %q", got[:80])
	}
	if !strings.Contains(got, "msg-099") {
		t.Fatal("the newest message is missing")
	}
	if strings.Contains(got, "msg-000 ") {
		t.Fatal("the oldest message should not fit the budget")
	}
	if !strings.Contains(got, "old-id") || !strings.Contains(got, "手动迭代") {
		t.Fatal("the source chat and the trigger must be named")
	}
	if len(got) > RecentBudget+4096 {
		t.Fatalf("carryover is %d bytes, budget is %d", len(got), RecentBudget)
	}
	if strings.Index(got, "msg-098") > strings.Index(got, "msg-099") {
		t.Fatal("recent messages must read oldest to newest")
	}
}

func TestBuildCarryoverForSuperAgent(t *testing.T) {
	h := history(100, 1000)
	h[1].Content = "earliest reply to the owner"
	h = append(h, HistoryMessage{Role: "user", Kind: "router_batch", Content: "[Super Agent 事件批次 · 非 Owner 发言]\n" + strings.Repeat("e", 10_000), CreatedAt: time.Now()})
	h = append(h, HistoryMessage{Role: "assistant", Kind: "message", FailureReason: "agent_error.provider_server_error", CreatedAt: time.Now()})
	got := BuildCarryover(Material{
		OldTitle: "Mika", OldChatID: "old-id", AgentName: "Mika", Trigger: TriggerThreshold,
		EstimatedTokens: 350_000, Threshold: 300_000, SuperAgent: true, Subscriptions: 3, Wakeups: 2,
		History:   h,
		OpenItems: []OpenItem{{Key: "M-1", Title: "Pick a plan", StatusName: "待你决定"}},
	})
	for _, want := range []string{
		"Super Agent 订阅：3 个", "定时唤醒：2 个", "M-1 Pick a plan（待你决定）",
		"350000", "300000", "Super Agent 事件批次", "（这一轮失败：agent_error.provider_server_error）",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("carryover is missing %q", want)
		}
	}
	if strings.Count(got, "e") > 10_000 {
		t.Error("an event batch must be truncated")
	}
	if !strings.Contains(got, "更早的对 Owner 回复") {
		t.Error("older replies to the owner should be carried for a Super Agent")
	}
	// Replies already in the recent section are not repeated.
	if strings.Count(got, "msg-099") != 1 {
		t.Errorf("msg-099 appears %d times, want once", strings.Count(got, "msg-099"))
	}
}

func TestBuildCarryoverWithoutOpenItems(t *testing.T) {
	got := BuildCarryover(Material{SuperAgent: true, Subscriptions: 1})
	if !strings.Contains(got, "- 无") || !strings.Contains(got, "没有可带过来的消息") {
		t.Fatalf("empty material renders as %q", got)
	}
}

func TestTruncateBytesKeepsRunes(t *testing.T) {
	got := truncateBytes(strings.Repeat("长", 10), 7)
	if !utf8.ValidString(got) || !strings.HasPrefix(got, "长长") || strings.HasPrefix(got, "长长长") {
		t.Fatalf("truncateBytes = %q", got)
	}
}

func TestWithCarryover(t *testing.T) {
	if WithCarryover("", "hi") != "hi" || WithCarryover("c", "") != "c" {
		t.Fatal("an empty side must not add a separator")
	}
	if got := WithCarryover("c", "hi"); got != "c\n\n---\n\nhi" {
		t.Fatalf("WithCarryover = %q", got)
	}
}
