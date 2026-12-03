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

// batchTurn appends a batch answered by a reply the owner reads, or, with an
// empty reply, a batch still waiting.
func batchTurn(h []HistoryMessage, n int, reply string) []HistoryMessage {
	base := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
	at := func() time.Time { return base.Add(time.Duration(len(h)) * time.Minute) }
	h = append(h, HistoryMessage{Role: "user", Kind: "router_batch", CreatedAt: at(),
		Content: fmt.Sprintf("[Super Agent 事件批次 · 非 Owner 发言]\nbatch-%02d %s", n, strings.Repeat("b", 1400))})
	if reply != "" {
		h = append(h, HistoryMessage{Role: "assistant", Kind: "message", Content: reply, CreatedAt: at()})
	}
	return h
}

func countBatches(entries []recentEntry) (text, quiet int) {
	for _, e := range entries {
		switch {
		case e.folded > 0:
			quiet += e.folded
		case e.msg.Kind == "router_batch":
			text++
		}
	}
	return text, quiet
}

// Up to three batches keep their text; a chat with none is left alone
// (M-450).
func TestFoldOlderBatchesKeepsThreeOrFewer(t *testing.T) {
	for _, n := range []int{0, 1, 3} {
		h := history(4, 100)
		for i := 1; i <= n; i++ {
			h = batchTurn(h, i, fmt.Sprintf("handled-%02d", i))
		}
		entries, older := foldOlderBatches(foldQuietBatches(h), maxCarriedBatches)
		if older != 0 || len(entries) != len(h) {
			t.Fatalf("%d batches: %d dropped, %d entries for %d messages", n, older, len(entries), len(h))
		}
		got := BuildCarryover(Material{OldTitle: "Mika", AgentName: "Mika", SuperAgent: true, History: h})
		if strings.Contains(got, "条事件批次已折叠") {
			t.Fatalf("%d batches must not fold:\n%s", n, got)
		}
		if got != buildCarryover(Material{OldTitle: "Mika", AgentName: "Mika", SuperAgent: true, History: h}, -1) {
			t.Fatalf("%d batches must render as before M-450", n)
		}
		for i := 1; i <= n; i++ {
			if !strings.Contains(got, fmt.Sprintf("batch-%02d", i)) {
				t.Fatalf("batch-%02d is missing:\n%s", i, got)
			}
		}
	}
}

// Beyond three, the older batches leave one count line; their replies, the
// owner's messages and the open items stay (M-450).
func TestBuildCarryoverFoldsOlderBatches(t *testing.T) {
	h := history(2, 100)
	h[0].Content = "owner-01 先看 M-20"
	for i := 1; i <= 5; i++ {
		h = batchTurn(h, i, fmt.Sprintf("handled-%02d", i))
	}
	m := Material{OldTitle: "Mika", OldChatID: "old-id", AgentName: "Mika", Trigger: TriggerThreshold,
		SuperAgent: true, Subscriptions: 1, History: h,
		OpenItems: []OpenItem{{Key: "M-20", Title: "Review", StatusName: "待你决定"}}}
	got := BuildCarryover(m)
	recent := got[strings.Index(got, "## 最近的对话"):]

	for _, gone := range []string{"batch-01", "batch-02"} {
		if strings.Contains(recent, gone) {
			t.Errorf("%s should be folded:\n%s", gone, recent)
		}
	}
	for _, kept := range []string{"owner-01 先看 M-20", "M-20 Review（待你决定）", "batch-03", "batch-04", "batch-05",
		"handled-01", "handled-02", "handled-03", "handled-04", "handled-05"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q should be kept:\n%s", kept, got)
		}
	}
	line := "（更早 2 条事件批次已折叠，只留最近 3 条的原文；对它们的回复仍在原位）"
	if strings.Count(recent, line) != 1 || strings.Index(recent, line) > strings.Index(recent, "owner-01") {
		t.Errorf("want one count line before the conversation:\n%s", recent)
	}
	if strings.Contains(recent, "（此处折叠") {
		t.Errorf("no batch was quiet:\n%s", recent)
	}
}

// With quiet folds, each batch is counted once: in a quiet fold, in the
// older count, or as kept text; quiet folds do not use up the three
// (M-450 on top of M-423).
func TestFoldOlderBatchesOnTopOfQuietFolds(t *testing.T) {
	h := quietFoldHistory() // batches 1-8; 03, 06 and 08 are not quiet
	h = append(h, HistoryMessage{Role: "assistant", Kind: "message", Content: "handled-08",
		CreatedAt: h[len(h)-1].CreatedAt.Add(time.Minute)})
	h = batchTurn(h, 9, "handled-09")
	h = batchTurn(h, 10, "[无需你处理]\nquiet-10")

	entries, older := foldOlderBatches(foldQuietBatches(h), maxCarriedBatches)
	text, quiet := countBatches(entries)
	if older != 1 || quiet != 6 || text != 3 {
		t.Fatalf("older %d, quiet %d, text %d; want 1, 6, 3", older, quiet, text)
	}
	if older+quiet+text != 10 {
		t.Fatalf("%d batches accounted for, want 10", older+quiet+text)
	}

	got := BuildCarryover(Material{OldTitle: "Mika", AgentName: "Mika", SuperAgent: true, History: h})
	recent := got[strings.Index(got, "## 最近的对话"):]
	for _, gone := range []string{"batch-03", "batch-01", "batch-10", "quiet-10"} {
		if strings.Contains(recent, gone) {
			t.Errorf("%s should be folded:\n%s", gone, recent)
		}
	}
	for _, kept := range []string{"M-20 验收通过，请批准合并。", "owner-01", "reply-to-owner-01", "batch-06",
		"（这一轮失败：agent_error.provider_server_error）", "batch-08", "handled-08", "batch-09", "handled-09"} {
		if !strings.Contains(recent, kept) {
			t.Errorf("%q should be kept:\n%s", kept, recent)
		}
	}
	order := []string{
		"（更早 1 条事件批次已折叠，只留最近 3 条的原文；对它们的回复仍在原位）",
		"（此处折叠 2 条无需处理的事件批次）", "M-20 验收通过", "owner-01", "reply-to-owner-01",
		"（此处折叠 2 条无需处理的事件批次）", "batch-06", "（此处折叠 1 条无需处理的事件批次）", "batch-08",
		"handled-08", "batch-09", "handled-09", "（此处折叠 1 条无需处理的事件批次）",
	}
	at := 0
	for _, want := range order {
		i := strings.Index(recent[at:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order after byte %d:\n%s", want, at, recent)
		}
		at += i + len(want)
	}
	if n := strings.Count(recent, "（此处折叠"); n != 4 {
		t.Errorf("%d quiet fold lines, want 4:\n%s", n, recent)
	}
}

// sizeSample is a Super Agent chat like the ones M-258 measured: seven
// batches, none quiet, each answered with a short reply.
func sizeSample() Material {
	h := []HistoryMessage{{Role: "user", Kind: "message", Content: "owner-01 今天先看 M-20 和 M-21",
		CreatedAt: time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)}}
	for i := 1; i <= 7; i++ {
		h = batchTurn(h, i, fmt.Sprintf("handled-%02d：已转给审查，继续跟进。\n\n## 需要你处理\n目前没有。", i))
	}
	return Material{OldTitle: "Mika", OldChatID: "old-id", AgentName: "Mika", Trigger: TriggerThreshold,
		EstimatedTokens: 320_000, Threshold: 300_000, SuperAgent: true, Subscriptions: 1, History: h,
		OpenItems: []OpenItem{{Key: "M-20", Title: "Review the carryover", StatusName: "待你决定"}}}
}

// The same sample before and after M-450, in characters and bytes. The PR
// quotes these numbers; the test pins them so CI proves them.
func TestCarryoverSizeBeforeAndAfterOlderBatchFold(t *testing.T) {
	before := buildCarryover(sizeSample(), -1)
	after := BuildCarryover(sizeSample())
	t.Logf("before: %d chars, %d bytes; after: %d chars, %d bytes",
		utf8.RuneCountInString(before), len(before), utf8.RuneCountInString(after), len(after))
	got := [4]int{utf8.RuneCountInString(before), len(before), utf8.RuneCountInString(after), len(after)}
	if got != wantCarryoverSizes {
		t.Fatalf("sizes (before chars, bytes, after chars, bytes) = %v, want %v", got, wantCarryoverSizes)
	}
}

// wantCarryoverSizes is (before chars, before bytes, after chars, after bytes)
// for sizeSample: four of the seven batches fold.
var wantCarryoverSizes = [4]int{11276, 12084, 5368, 6144}

func TestBuildAlertSaysWhereTheChatCameFromAndWhy(t *testing.T) {
	m := Material{OldTitle: "Mika（续 6）", Trigger: TriggerThreshold, EstimatedTokens: 312000, Threshold: 300000}
	got := BuildAlert(m)
	for _, want := range []string{"「Mika（续 6）」", "上下文约 312000 token，超过阈值 300000", "原对话已归档"} {
		if !strings.Contains(got, want) {
			t.Errorf("alert %q is missing %q", got, want)
		}
	}
	if strings.Contains(got, "轮已一起移过来") {
		t.Errorf("alert %q names moved turns, but none moved", got)
	}
	if strings.HasPrefix(got, CarryoverLabel) {
		t.Errorf("alert %q repeats the carryover's label, which is written for the agent", got)
	}

	m.Turns = 2
	if got := BuildAlert(m); !strings.Contains(got, "还没处理的 2 轮已一起移过来，会在这里回复") {
		t.Errorf("alert %q does not say the moved turns are answered here", got)
	}
}

// The web reads the new chat's id from the notice line (packages/core/chat-iterate,
// parseChatIterationNotice), so the line must stay as it is.
func TestBuildNoticeNamesTheNewChatOnItsOwnLine(t *testing.T) {
	const id = "11111111-2222-7333-8444-555555555555"
	notice := BuildNotice("Mika（续 7）", id, Material{Trigger: TriggerManual})
	if !strings.HasPrefix(notice, NoticeLabel+"\n") {
		t.Fatalf("notice %q does not open with its label", notice)
	}
	if !strings.Contains(notice, "\n"+NoticeNewChatLine+id+"\n") || NoticeNewChatLine != "- 新 chat：" {
		t.Fatalf("notice %q does not carry the new chat's id on a %q line", notice, NoticeNewChatLine)
	}
	if !strings.Contains(notice, "新 chat「Mika（续 7）」") {
		t.Fatalf("notice %q does not name the new chat's title", notice)
	}
}

// The web builds the owner's notice at the top of a new chat from the
// carryover's head (packages/core/chat-iterate, parseChatIterationCarryover;
// its test parses this same text), so these lines must stay as they are (M-492).
func TestBuildCarryoverHeadIsWhatTheWebReads(t *testing.T) {
	const oldID = "11111111-2222-7333-8444-000000000006"
	m := Material{
		OldTitle: "Mika（续 6）", OldChatID: oldID, AgentName: "Mika", SuperAgent: true, Subscriptions: 2,
		Trigger: TriggerThreshold, EstimatedTokens: 312000, Threshold: 300000, Turns: 2,
	}
	got := BuildCarryover(m)
	lines := strings.Split(got, "\n")
	if lines[0] != CarryoverLabel || CarryoverLabel != "[接续上下文 · 系统生成 · 非 Owner 发言]" {
		t.Fatalf("carryover does not open with its label: %q", lines[0])
	}
	if want := "从「Mika（续 6）」迭代而来（上下文约 312000 token，超过阈值 300000）。旧对话已归档为只读历史，这里是最近的对话和未结事项，接着做即可；不要重复已经完成的事。"; lines[1] != want {
		t.Fatalf("second line = %q, want %q", lines[1], want)
	}
	if want := "\n" + CarryoverSourceLine + "「Mika（续 6）」（" + oldID + "），已归档\n"; !strings.Contains(got, want) || CarryoverSourceLine != "- 原 chat：" {
		t.Fatalf("carryover %q has no source line %q", got, want)
	}
	if want := "\n" + CarryoverTurnsLine + " 2 轮已移到这里，它们的消息在这条之后\n"; !strings.Contains(got, want) || CarryoverTurnsLine != "- 原对话里还在排队的" {
		t.Fatalf("carryover %q has no moved-turns line %q", got, want)
	}

	m.Turns = 0
	if strings.Contains(BuildCarryover(m), CarryoverTurnsLine) {
		t.Fatal("carryover names moved turns, but none moved")
	}
	m.Trigger = TriggerManual
	if got := strings.Split(BuildCarryover(m), "\n")[1]; !strings.HasPrefix(got, "从「Mika（续 6）」迭代而来（手动迭代）。旧对话已归档") {
		t.Fatalf("second line of a manual iteration = %q", got)
	}
}

// The origin the web shows above a continued chat's composer is the
// carryover's head: where the chat came from, why, and what moved along,
// without the recent conversation (M-492).
func TestCarryoverHeadKeepsOnlyTheSource(t *testing.T) {
	const oldID = "11111111-2222-7333-8444-000000000006"
	full := BuildCarryover(Material{
		OldTitle: "Mika（续 6）", OldChatID: oldID, AgentName: "Mika", SuperAgent: true, Subscriptions: 1,
		Trigger: TriggerThreshold, EstimatedTokens: 312000, Threshold: 300000, Turns: 1,
		History: []HistoryMessage{{Role: "user", Content: strings.Repeat("long question ", 500), CreatedAt: time.Now()}},
	})
	head := carryoverHead(full)
	if !strings.HasPrefix(full, head) {
		t.Fatalf("head %q is not the start of the carryover", head)
	}
	for _, want := range []string{CarryoverLabel + "\n从「Mika（续 6）」迭代而来（", "\n" + CarryoverSourceLine + "「Mika（续 6）」（" + oldID + "），已归档\n", "\n" + CarryoverTurnsLine + " 1 轮"} {
		if !strings.Contains(head, want) {
			t.Errorf("head %q is missing %q", head, want)
		}
	}
	for _, unwanted := range []string{"## 未结事项", "## 最近的对话", "long question"} {
		if strings.Contains(head, unwanted) {
			t.Errorf("head %q carries %q", head, unwanted)
		}
	}
	if got := carryoverHead("no sections here"); got != "no sections here" {
		t.Errorf("head of a text without sections = %q", got)
	}
}
