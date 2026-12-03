// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package chatiterate

import (
	"fmt"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/agentrouter"
)

func TestOwnerAsksSectionFindsTheLastHeading(t *testing.T) {
	for _, tc := range []struct{ name, reply, want string }{
		{"markdown heading", "正文\n\n## 需要你处理\n1. 批准 M-20 合并", "## 需要你处理\n1. 批准 M-20 合并"},
		{"bold with colon", "正文\n**需要你处理：**\n目前没有。", "**需要你处理：**\n目前没有。"},
		{"brackets", "正文\n【需要你处理】\n1. 选 A 或 B", "【需要你处理】\n1. 选 A 或 B"},
		{"numbered title", "正文\n### 需要你处理（2 项）\n1. x\n2. y", "### 需要你处理（2 项）\n1. x\n2. y"},
		{"the last one wins", "## 需要你处理\n1. old\n\n后来又写了\n## 需要你处理\n1. new", "## 需要你处理\n1. new"},
		{"a sentence that mentions it", "上一条的需要你处理一节里已经写过这个决定，这里不再重复。", ""},
		{"the quiet marker is not a heading", agentrouter.QuietReplyMarker + "\n批次已处理。", ""},
		{"no section", "只是一条普通回复", ""},
	} {
		if got := OwnerAsksSection(tc.reply); got != tc.want {
			t.Errorf("%s: OwnerAsksSection = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestBuildHandoffAsksForAReplyThatStandsOnItsOwn(t *testing.T) {
	card := "决定卡：M-20 是否合并。\n选项 A：现在合并，今晚可部署。\n选项 B：等复审，推迟一天。\n推荐 A。批准不包括部署。"
	asks := "## 需要你处理\n1. M-20 是否合并：A 现在合并（今晚可部署）；B 等复审（推迟一天）。推荐 A。批准不包括部署。"
	got := BuildHandoff(Material{
		OldTitle: "Mika（续 6）", Trigger: TriggerThreshold, EstimatedTokens: 312_000, Threshold: 300_000,
		SuperAgent: true, OwnerAsks: asks,
		OpenItems: []OpenItem{
			{Key: "M-20", Title: "Merge the carryover", StatusName: "待你决定", LatestComment: card},
			{Key: "M-21", Title: "No comment yet", StatusName: "待你决定"},
		},
	})
	if !strings.HasPrefix(got, HandoffLabel+"\n") {
		t.Fatalf("handoff must open with its label: %q", got[:80])
	}
	for _, want := range []string{
		"「Mika（续 6）」", "上下文约 312000 token，超过阈值 300000",
		"第一行不要写 `" + agentrouter.QuietReplyMarker + "`",
		"「需要你处理」", "各个选项和它们的后果", "你的推荐", "批准不包括什么", "不要写「见上文」", "写「目前没有」",
		asks, "### M-20 Merge the carryover（待你决定）\n" + card, "### M-21 No comment yet（待你决定）\n（还没有评论）",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("handoff is missing %q:\n%s", want, got)
		}
	}
}

func TestBuildHandoffWithNothingOpen(t *testing.T) {
	got := BuildHandoff(Material{OldTitle: "Mika", Trigger: TriggerManual, SuperAgent: true})
	for _, want := range []string{"手动迭代", "没有要 Owner 处理的事时写「目前没有」", "（旧对话里没有找到）", "\n- 无\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("handoff is missing %q:\n%s", want, got)
		}
	}
	// A chat without a Super Agent has no issues to list.
	plain := BuildHandoff(Material{OldTitle: "Notes", Trigger: TriggerManual})
	if strings.Contains(plain, "等人处理的 issue") {
		t.Errorf("a plain chat's handoff lists issues:\n%s", plain)
	}
}

func TestBuildHandoffKeepsLongCardsFindable(t *testing.T) {
	var items []OpenItem
	for i := 0; i < maxOpenItemCards+2; i++ {
		items = append(items, OpenItem{Key: fmt.Sprintf("M-%d", i), Title: "item", StatusName: "待你决定", LatestComment: fmt.Sprintf("card-%d", i)})
	}
	items[0].LatestComment = "long card " + strings.Repeat("长", maxCardBytes)
	got := BuildHandoff(Material{SuperAgent: true, OpenItems: items})
	if !strings.Contains(got, "（完整内容用 `multica issue comment list M-0` 读取）") {
		t.Error("a truncated card must say where to read it whole")
	}
	if strings.Count(got, "长") > maxCardBytes/3 {
		t.Error("a long card must be truncated")
	}
	last := fmt.Sprintf("M-%d", maxOpenItemCards)
	if strings.Contains(got, "card-"+last[2:]) || !strings.Contains(got, "`multica issue comment list "+last+"`") {
		t.Errorf("items past the first %d must point to the issue instead of carrying a card", maxOpenItemCards)
	}
}

// A later iteration reads the open items back from a handoff still waiting to
// be answered, headings and all (M-498).
func TestHandoffOwnerAsksRoundTrip(t *testing.T) {
	asks := "## 需要你处理\n1. 是否批准清理：A 现在；B 下周。推荐 A。批准不包括删除备份。\n### 背景\n<<<不是结束标记>>>"
	got := handoffOwnerAsks(BuildHandoff(Material{OldTitle: "Mika", Trigger: TriggerManual, SuperAgent: true, OwnerAsks: asks}))
	if got != asks {
		t.Fatalf("handoffOwnerAsks = %q, want %q", got, asks)
	}
	if got := handoffOwnerAsks(BuildHandoff(Material{OldTitle: "Mika", Trigger: TriggerManual})); got != "" {
		t.Fatalf("a handoff without open items read back %q", got)
	}
}
