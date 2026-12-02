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
		EstimatedTokens: 200_000, Threshold: 150_000, SuperAgent: true, Subscriptions: 3, Wakeups: 2,
		History:   h,
		OpenItems: []OpenItem{{Key: "M-1", Title: "Pick a plan", StatusName: "待你决定"}},
	})
	for _, want := range []string{
		"Super Agent 订阅：3 个", "定时唤醒：2 个", "M-1 Pick a plan（待你决定）",
		"200000", "150000", "Super Agent 事件批次", "（这一轮失败：agent_error.provider_server_error）",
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

// quietFoldHistory is a Super Agent chat: batches answered quietly, a batch
// the owner has to act on, an owner turn, a turn that ran two queued batches
// quietly, a batch whose turn failed, and a batch still waiting.
func quietFoldHistory() []HistoryMessage {
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	var h []HistoryMessage
	add := func(role, kind, content, failure string) {
		h = append(h, HistoryMessage{Role: role, Kind: kind, Content: content, FailureReason: failure,
			CreatedAt: base.Add(time.Duration(len(h)) * time.Minute)})
	}
	batch := func(n int) string {
		return fmt.Sprintf("[Super Agent 事件批次 · 非 Owner 发言]\nbatch-%02d %s", n, strings.Repeat("b", 1400))
	}
	add("user", "router_batch", batch(1), "")
	add("assistant", "message", "[无需你处理]\nquiet-01\n\n## 需要你处理\n目前没有。", "")
	add("user", "router_batch", batch(2), "")
	add("assistant", "message", "**[无需你处理]**\nquiet-02", "")
	add("user", "router_batch", batch(3), "")
	add("assistant", "message", "M-20 验收通过，请批准合并。\n\n## 需要你处理\n1. 批准 M-20 合并", "")
	add("user", "message", "owner-01 [无需你处理] 这句不该被折叠", "")
	add("assistant", "message", "[无需你处理]\nreply-to-owner-01", "")
	add("user", "router_batch", batch(4), "")
	add("user", "router_batch", batch(5), "")
	add("assistant", "message", "[无需你处理]\nquiet-45", "")
	add("user", "router_batch", batch(6), "")
	add("assistant", "message", "", "agent_error.provider_server_error")
	add("user", "router_batch", batch(7), "")
	add("assistant", "message", "[无需你处理]\nquiet-07", "")
	add("user", "router_batch", batch(8), "")
	return h
}

// Batches that needed nothing from the owner fold, with their quiet replies,
// into one count where they stood; everything else stays word for word
// (M-423).
func TestBuildCarryoverFoldsQuietBatches(t *testing.T) {
	m := Material{OldTitle: "Mika", OldChatID: "old-id", AgentName: "Mika", Trigger: TriggerThreshold,
		SuperAgent: true, Subscriptions: 1, History: quietFoldHistory()}
	got := BuildCarryover(m)
	recent := got[strings.Index(got, "## 最近的对话"):]

	for _, gone := range []string{"batch-01", "quiet-01", "batch-02", "quiet-02", "batch-04", "batch-05", "quiet-45", "batch-07", "quiet-07"} {
		if strings.Contains(recent, gone) {
			t.Errorf("%s should be folded:\n%s", gone, recent)
		}
	}
	for _, kept := range []string{
		"batch-03", "M-20 验收通过，请批准合并。", // the owner has to act
		"owner-01 [无需你处理] 这句不该被折叠", // the owner's own message
		"reply-to-owner-01",                                     // a quiet-looking reply to the owner follows no batch
		"batch-06", "（这一轮失败：agent_error.provider_server_error）", // a failed turn
		"batch-08", // no reply yet
	} {
		if !strings.Contains(recent, kept) {
			t.Errorf("%q should be kept:\n%s", kept, recent)
		}
	}

	// Counts stand where the batches were, in order: 2 before batch-03, 2
	// (one turn, two batches) after the owner's turn, 1 between the failed
	// turn and the waiting batch.
	order := []string{
		"（此处折叠 2 条无需处理的事件批次）", "batch-03", "owner-01", "reply-to-owner-01",
		"（此处折叠 2 条无需处理的事件批次）", "batch-06", "（此处折叠 1 条无需处理的事件批次）", "batch-08",
	}
	at := 0
	for _, want := range order {
		i := strings.Index(recent[at:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order after byte %d:\n%s", want, at, recent)
		}
		at += i + len(want)
	}
	if n := strings.Count(recent, "（此处折叠"); n != 3 {
		t.Errorf("%d fold lines, want 3:\n%s", n, recent)
	}

	unfolded := 0
	for _, e := range foldQuietBatches(m.History) {
		if e.folded == 0 {
			unfolded++
		}
	}
	if unfolded != len(m.History)-9 {
		t.Errorf("%d messages left, want %d", unfolded, len(m.History)-9)
	}
	t.Logf("recent conversation: %d bytes with folding", len(recent))
}

// A chat without batches, or whose batches all needed the owner, renders as
// before.
func TestFoldQuietBatchesLeavesOtherChatsAlone(t *testing.T) {
	h := history(10, 100)
	h = append(h,
		HistoryMessage{Role: "user", Kind: "router_batch", Content: "batch"},
		HistoryMessage{Role: "assistant", Kind: "message", Content: "请决定 M-1\n[无需你处理]"},
	)
	entries := foldQuietBatches(h)
	if len(entries) != len(h) {
		t.Fatalf("%d entries for %d messages", len(entries), len(h))
	}
	for i, e := range entries {
		if e.folded != 0 || e.msg.Content != h[i].Content {
			t.Fatalf("entry %d changed: %+v", i, e)
		}
	}
	if len(foldQuietBatches(nil)) != 0 {
		t.Fatal("no history must give no entries")
	}
}
