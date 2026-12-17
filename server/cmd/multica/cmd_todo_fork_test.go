// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), recording the owner's typed choices and approval cards (M-714). Naming to-dos by what they decide (M-746). Every step that is the owner's turn in the book (M-963).

package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func todoFlagsCmd(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "x"}
	cmd.Flags().StringArray("option", nil, "")
	cmd.Flags().StringArray("consequence", nil, "")
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// --option KEY=LABEL and --consequence KEY=TEXT pair up in the order the
// options were given; a label may contain "=".
func TestTodoOptionsPairsFlags(t *testing.T) {
	got, err := todoOptions(todoFlagsCmd(t,
		"--option", "A=Merge now", "--option", "B=Wait: x=y",
		"--consequence", "B=ships next week", "--consequence", "A=ships today"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["key"] != "A" || got[0]["consequence"] != "ships today" ||
		got[1]["label"] != "Wait: x=y" || got[1]["consequence"] != "ships next week" {
		t.Fatalf("options = %v", got)
	}
}

func TestTodoOptionsRejectsMalformedFlags(t *testing.T) {
	for name, args := range map[string][]string{
		"no label":          {"--option", "A="},
		"no key":            {"--option", "=Merge"},
		"duplicate key":     {"--option", "A=x", "--option", "A=y"},
		"unknown key":       {"--option", "A=x", "--consequence", "B=y"},
		"consequence alone": {"--consequence", "A=y"},
	} {
		if _, err := todoOptions(todoFlagsCmd(t, args...)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The guide carries the book section the turn note points at.
func TestRouterGuideExplainsTheOwnerTodoBook(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## Owner 待办账本")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the owner to-do section")
	}
	section := guide[start:]
	for _, want := range []string{"multica todo add", "multica todo update", "--revision", "multica todo list", "multica todo ack", "multica todo withdraw", "只有 Owner 能点选", "chat 迭代"} {
		if !strings.Contains(section, want) {
			t.Errorf("owner to-do section lacks %q", want)
		}
	}
}

// Every decision or approval stays a to-do whether or not an issue is
// behind it; on top of that every other step in the issues followed that is
// the owner's turn goes into the book, and a step only written in an issue
// comment does not count; steps still waiting on someone else get no to-do
// (M-963).
func TestRouterGuidePutsEveryOwnerTurnInTheBook(t *testing.T) {
	guide := runRouterGuide(t)
	intro := guide[strings.Index(guide, "## 有待办账本的 chat"):strings.Index(guide, "## Super Agent 的边界")]
	book := guide[strings.Index(guide, "## Owner 待办账本"):]
	if !strings.Contains(intro, "- 要 Owner 决定、批准或回答的事，一律写进账本") {
		t.Error("intro section no longer puts every decision in the book")
	}
	if !strings.Contains(book, "一是每一件要 Owner 决定、批准或回答的事，不管有没有关联 issue") {
		t.Error("book section no longer puts every decision in the book")
	}
	for name, section := range map[string]string{"intro": intro, "book": book} {
		for _, want := range []string{"跟进的 issue 里其他轮到 Owner 的事", "本人动手", "补信息", "确认能关闭", "不要只在回复或 issue 评论里写"} {
			if !strings.Contains(section, want) {
				t.Errorf("%s section lacks %q", name, want)
			}
		}
	}
	if !strings.Contains(book, "还没轮到 Owner 的步骤（在等别的智能体、别的 issue 或别人）不写待办") {
		t.Error("book section does not keep steps waiting on someone else out of the book")
	}
}

func todoRecordFlagsCmd(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "x"}
	cmd.Flags().String("option", "", "")
	cmd.Flags().Int("revision", 0, "")
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// `todo record` names the option and the revision the agent read; the
// server finds the owner's message itself. Without either it sends nothing.
func TestTodoRecordNeedsOptionAndRevision(t *testing.T) {
	body, err := todoRecordBody(todoRecordFlagsCmd(t, "--option", " B ", "--revision", "2"))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != 2 || body["option_key"] != "B" || body["revision"] != 2 {
		t.Fatalf("body = %v", body)
	}
	if todoRecordCmd.Flags().Lookup("owner-words") != nil {
		t.Error("todo record still takes the owner's words from the agent")
	}
	for name, args := range map[string][]string{
		"no option":   {"--revision", "2"},
		"no revision": {"--option", "B"},
	} {
		if _, err := todoRecordBody(todoRecordFlagsCmd(t, args...)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// NO is the number the server gives each card, as the owner's to-do bar
// shows it (an open card's place, M-746), whatever its place in the
// table; the table marks a choice the agent recorded.
func TestTodoRowsNumberCardsAndMarkRecordedChoices(t *testing.T) {
	rows := todoRows([]map[string]any{
		{"id": "a", "number": float64(4), "status": "open", "revision": 1, "kind": "merge", "head": "3f2a9c1"},
		{"id": "b", "number": float64(7), "status": "open", "revision": 2, "kind": "decision"},
		{"id": "c", "number": float64(2), "status": "decided", "revision": 1, "chosen_key": "B", "decided_via": "agent"},
		{"id": "d", "status": "decided", "revision": 1, "chosen_key": "A", "decided_via": "owner"},
	})
	col := func(name string) int {
		for i, h := range todoHeaders {
			if h == name {
				return i
			}
		}
		t.Fatalf("no %s column", name)
		return -1
	}
	no, chosen, head := col("NO"), col("CHOSEN"), col("HEAD")
	if rows[0][no] != "4" || rows[1][no] != "7" || rows[2][no] != "2" || rows[3][no] != "" {
		t.Errorf("numbers = %q %q %q %q", rows[0][no], rows[1][no], rows[2][no], rows[3][no])
	}
	if rows[2][chosen] != "B (recorded)" || rows[3][chosen] != "A" {
		t.Errorf("chosen = %q, %q", rows[2][chosen], rows[3][chosen])
	}
	if rows[0][head] != "3f2a9c1" {
		t.Errorf("head = %q", rows[0][head])
	}
}

// The guide says how to handle what the owner wrote with a choice (M-795):
// keep it word for word in the decision record, and ask before acting on an
// unclear answer of their own.
func TestRouterGuideExplainsTheOwnersWords(t *testing.T) {
	guide := runRouterGuide(t)
	book := guide[strings.Index(guide, "## Owner 待办账本"):]
	for _, want := range []string{"**Owner 写的话**", "`owner_note`", "补充说明", "其他，我自己写", "`_owner_own_answer`", "原样", "先在 chat 里问 Owner", `note "<原话>"`, `own answer "<原话>"`} {
		if !strings.Contains(book, want) {
			t.Errorf("owner to-do section lacks %q", want)
		}
	}
	intro := guide[strings.Index(guide, "## 有待办账本的 chat"):strings.Index(guide, "## Super Agent 的边界")]
	if !strings.Contains(intro, "owner_note") {
		t.Error("the section on chats with the book does not mention the owner's words")
	}
}

// The table shows what the owner wrote with a choice on the to-do bar
// (M-795): a note to the option, or their own answer, marked in CHOSEN.
func TestTodoRowsShowTheOwnersWords(t *testing.T) {
	rows := todoRows([]map[string]any{
		{"id": "a", "status": "decided", "revision": 1, "chosen_key": "A", "decided_via": "owner", "owner_note": "选 A，但周末再做"},
		{"id": "b", "status": "decided", "revision": 2, "chosen_key": "_owner_own_answer", "decided_via": "owner", "owner_note": "先只发 staging"},
		{"id": "c", "status": "decided", "revision": 1, "chosen_key": "B", "decided_via": "owner"},
	})
	chosen, note := -1, -1
	for i, h := range todoHeaders {
		switch h {
		case "CHOSEN":
			chosen = i
		case "OWNER NOTE":
			note = i
		}
	}
	if chosen < 0 || note < 0 {
		t.Fatalf("headers = %v", todoHeaders)
	}
	if rows[0][chosen] != "A" || rows[0][note] != "选 A，但周末再做" {
		t.Errorf("a note to the option: chosen %q, note %q", rows[0][chosen], rows[0][note])
	}
	if rows[1][chosen] != "other (own answer)" || rows[1][note] != "先只发 staging" {
		t.Errorf("the owner's own answer: chosen %q, note %q", rows[1][chosen], rows[1][note])
	}
	if rows[2][note] != "" {
		t.Errorf("no words: note %q", rows[2][note])
	}
	// A note over several lines stays on its row of the table.
	multi := todoRows([]map[string]any{
		{"id": "d", "status": "decided", "revision": 1, "chosen_key": "A", "decided_via": "owner", "owner_note": "选 A\r\n周末再做\n"},
	})
	if got := multi[0][note]; got != `选 A\r\n周末再做\n` || strings.ContainsAny(got, "\r\n") {
		t.Errorf("multi-line note: %q", got)
	}
}

// The guide's book section covers approvals and recording the owner's words,
// and its opening section says which rules a chat with the book drops.
func TestRouterGuideExplainsTheBookForEverySuperAgentChat(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 有待办账本的 chat")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the section on chats with the book")
	}
	intro := guide[start:]
	if end := strings.Index(intro[1:], "\n## "); end >= 0 {
		intro = intro[:end+1]
	}
	for _, want := range []string{"## Owner to-dos", "This chat has the owner's to-do book", "回复末尾**不写**「需要你处理」", "`multica todo record`", "`[无需你处理]`", "只适用于**没有**账本的 chat", "是试点 chat"} {
		if !strings.Contains(intro, want) {
			t.Errorf("the section on chats with the book lacks %q", want)
		}
	}
	book := guide[strings.Index(guide, "## Owner 待办账本"):]
	for _, want := range []string{
		"--kind merge --issue M-12 --head", "--kind deploy --issue M-12 --head",
		"multica todo record <id> --option B --revision",
		"「## 已定决定」", "代记", "先问", "只是选择、没有别的话", "以最后一条为准", "别执行 2A", "随消息一起记下", "**试点 chat**",
		// M-746: the number is a to-do's place among the open ones, read
		// against the bar the owner saw.
		"顺序号会变", "服务端按 Owner 当时看到的待办条核对", "排在同一个位置", "不按现在的顺序",
		"合并、部署审批待办同样代记", "不再弹确认框",
		"10 秒内 Owner 还能撤销", "**不要处理 `settling` 的待办**", "`multica todo ack` 这时会被拒绝", "代记的决定没有 10 秒撤销",
		// M-794: choices made together come in one message, acknowledged one by one.
		"N to-dos at once.", "每条各自 `multica todo ack <id>`",
	} {
		if !strings.Contains(book, want) {
			t.Errorf("owner to-do section lacks %q", want)
		}
	}
	if strings.Contains(book, "一直不变") || strings.Contains(book, "号也不让给别的待办") {
		t.Error("the book section still says a to-do's number never changes")
	}
	if strings.Contains(book, "试点期间「需要你处理」照旧写") || strings.Contains(book, "未结卡中的位置") || strings.Contains(book, "看过这张卡") ||
		strings.Contains(book, "审批卡不代记") || strings.Contains(book, "Owner 点「确认」才算定") {
		t.Error("the book section still carries the pilot-era rules for every chat")
	}
}

// The owner reads to-dos by what they decide: a reply calls them 「待办」, names
// one by its title or matter, never by its number on the bar, and says which
// issue's 「## 已定决定」 a decision went into, never which entry (M-746).
func TestRouterGuideNamesToDosByWhatTheyDecide(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 有待办账本的 chat")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the section on chats with the book")
	}
	intro := guide[start:]
	if end := strings.Index(intro[1:], "\n## "); end >= 0 {
		intro = intro[:end+1]
	}
	book := guide[strings.Index(guide, "## Owner 待办账本"):]
	for name, section := range map[string]string{"intro": intro, "book": book} {
		for _, want := range []string{"统一", "「待办」", "不用待办条", "不报第几条"} {
			if !strings.Contains(section, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
	for _, want := range []string{"**对 Owner 说「待办」，用事项指代**", "prod 换镜像这条待办", "**已定决定不报条目号**", "已写进 M-40 的已定决定", "反例（用编号指代待办）"} {
		if !strings.Contains(book, want) {
			t.Errorf("owner to-do section lacks %q", want)
		}
	}
	// Outside the counter-example, the book's examples never name a to-do
	// by its number or as a card.
	examples := book[strings.Index(book, "正例（批次里"):strings.Index(book, "反例（用编号指代待办）")]
	for _, banned := range []string{"第 3 张", "号卡", "第 3 条"} {
		if strings.Contains(examples, banned) {
			t.Errorf("the book's examples still say %q", banned)
		}
	}
}
