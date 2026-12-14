// Added by the mouse9527/multica fork: the Super Agent guide in the CLI (M-150), issues a Super Agent creates (M-175), quiet batch replies (M-210), the reply format (M-206), wakeups on issues in scope (M-208), 「需要你处理」 listing only what the owner can act on now (M-288), lettered options the owner can answer with 「1A」 (M-686), numbering 「需要你处理」 from 1 in every reply (M-696), and acting on an unambiguous setup request without asking again (M-866).

package main

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// M-148 replayed without any skill: an agent asked to "make this chat a Super
// Agent and subscribe X" must get from `multica --help` to the right command
// through the CLI alone — root help names router as the Super Agent command,
// `multica router --help` sends it to the guide, and the guide maps the
// request to `router subscribe ... --anchor-chat current`, done directly when
// the request is unambiguous (M-866).
func TestHelpLeadsToTheSuperAgentGuide(t *testing.T) {
	if root := renderRouterHelp(t); !strings.Contains(root, "Super Agent") {
		t.Fatalf("`multica --help` does not mention Super Agent:\n%s", root)
	}
	if got := renderRouterHelp(t, "router"); !strings.Contains(got, "multica router guide") || !strings.Contains(got, "guide:") {
		t.Errorf("`multica router --help` must point at and list `multica router guide`:\n%s", got)
	}

	guide := runRouterGuide(t)
	for _, want := range []string{
		"把这个 chat 设为 Super Agent",
		"multica router subscribe --project <项目ID> --anchor-chat current",
		"multica router subscribe --issue M-12 --anchor-chat current",
		"multica router get --chat current",
		"没歧义直接做，做完汇报",
		"复述并等确认",
		"Super Agent 的边界",
		"不是 issue 的通知订阅",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("`multica router guide` lacks %q", want)
		}
	}
}

// The owner who asks in the chat to make it a Super Agent has already said
// what they want, so restating it and waiting for 「好」 asked twice (M-866).
// An unambiguous request from the owner's own turn is carried out and then
// reported; ambiguity, overlap, removals and unstated settings still ask.
func TestRouterGuideActsOnAnUnambiguousSetupRequest(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 确认方式")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the confirmation section")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"**没歧义 → 直接做，做完按「做完怎么说」汇报**",
		"是 Owner 本人在这个 chat 里直接提的",
		"事件批次、wakeup 触发的轮次、别的任务或别的智能体转述的要求都不算",
		"用 `current`",
		"能唯一对上",
		"不和别的智能体的 Super Agent 重叠",
		"Owner 没提的用默认值",
		"**有歧义 → 仍先问，不执行**",
		"对上多个项目或任务，或者一个都对不上",
		"`--allow-overlap`",
		"`release`、`delete`",
		"要改的设置 Owner 没明说",
		"照「Owner 待办账本」写成一条待办",
		"只按 Owner 本人在对话里的直接要求改",
		"已把这个对话设为 Super Agent",
		"反例",
		"正例",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the confirmation section lacks %q", want)
		}
	}

	// Every example the guide holds up for an unambiguous request reports
	// the result; only the counterexample ends by asking 「可以吗？」.
	var asks, reports int
	for _, ex := range guideExamples(section) {
		body := strings.Join(ex.lines, "\n")
		if ex.kind == "反例" && strings.Contains(body, "可以吗？") {
			asks++
		}
		if ex.kind == "正例" && strings.Contains(body, "已把这个对话设为 Super Agent") {
			reports++
			if strings.Contains(body, "可以吗") {
				t.Errorf("the example that reports a direct setup still asks:\n%s", body)
			}
		}
	}
	if asks == 0 || reports == 0 {
		t.Errorf("want a counterexample that asks again and an example that reports after acting; got %d and %d", asks, reports)
	}

	// The command table no longer makes setting up or adding a scope wait
	// for a confirmation, while releasing still does.
	for _, line := range strings.Split(guide, "\n") {
		if !strings.HasPrefix(line, "| 「") {
			continue
		}
		setup := strings.Contains(line, "router subscribe") || strings.Contains(line, "| 「再加一个范围")
		if setup && strings.Contains(line, "复述并等确认") {
			t.Errorf("a setup row still waits for a confirmation: %s", line)
		}
		if strings.Contains(line, "router release") && !strings.Contains(line, "复述并等确认") {
			t.Errorf("the release row no longer confirms first: %s", line)
		}
	}

	// Review of M-866: the overlap check stops a project subscribe before
	// its board is made, and a kept subscription is not taken back and
	// resumed without the owner and an overlap check.
	for _, want := range []string{
		"在建看板任务之前就停下，什么都不留下",
		"之前用 `release --keep` 保留的订阅",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the confirmation section lacks %q", want)
		}
	}
	for _, want := range []string{
		"**不直接接回**，算有歧义，先问",
		"`multica router exclude list <订阅ID>`",
		"接回以后它仍是暂停的，先别恢复",
		"恢复时也不会再检查重叠",
		"`multica router covering <issue>`",
		"`multica router scope <订阅ID> --all`",
		"对列表里的**每一个** issue",
		"只查树根不够",
		"没有重叠，再 `multica router resume <订阅ID>`",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("the guide's kept-subscription failure lacks %q", want)
		}
	}
	if strings.Contains(guide, "任务树至少看树根") {
		t.Error("the guide still checks only a tree's root before resuming a kept subscription")
	}
	if strings.Contains(guide, "复述后用 `multica router update <订阅ID> --anchor-chat current` 接回、再 `multica router resume <订阅ID>`") {
		t.Error("the guide still takes a kept subscription back and resumes it right after restating")
	}

	// The created-issue section still asks before adding a scope the owner
	// did not request, and says why.
	if !strings.Contains(guide, "这是你提议的改范围，不是 Owner 直接提的，所以要先问") {
		t.Error("the created-issue section does not say why a scope the agent proposes still asks first")
	}
}

// The owner often reads only the "需要你处理" list at the end of a reply, so
// the guide makes every decision item stand on its own and shows a bare
// "A, B or C?" list as the wrong way (M-162).
func TestRouterGuideMakesOwnerDecisionsSelfContained(t *testing.T) {
	guide := runRouterGuide(t)
	for _, want := range []string{
		"## 请 Owner 决定的事：每一条单独看也能拍板",
		"为什么要 Owner 定",
		"每个选项的内容和后果",
		"推荐哪个",
		"批准范围不含什么",
		"**全部未结**的事项，不多也不少",
		"反例",
		"正例",
	} {
		if !strings.Contains(guide, want) {
			t.Errorf("`multica router guide` lacks %q", want)
		}
	}
}

// A Super Agent chat gets the upstream chat prompt too, which asks for a chat
// wakeup whenever work is handed off; the guide keeps issues in scope to the
// batch so one change does not wake the Super Agent twice (M-164).
func TestRouterGuideSplitsChatWakeupsFromBatches(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## chat wakeup 和事件批次的分工")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the chat wakeup and batch section")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"订阅范围内的 issue：不建 wakeup，只靠批次",
		"不用 `--every` 轮询范围内的东西",
		"这些仍然可以建 wakeup",
		"`--at` / `--after`",
		"`--until-pr",
		// M-208: a timed wakeup on an issue in scope looked like a duplicate.
		"在回复里说清是哪一类提醒",
		"不是 M-206 的事件重复",
		"wakeup 触发的那一轮，先读 issue 当前状态再汇报",
		"反例",
		"正例",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the chat wakeup and batch section lacks %q", want)
		}
	}
}

// A Super Agent that created an issue told the owner "I subscribed" while the
// issue was in no scope: it was only the issue's `creator` subscriber (M-175).
// The batch rule and the per-turn note send the agent to this section.
func TestRouterGuideSaysWhetherACreatedIssueIsInScope(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 自己新建的 issue 在不在范围里")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the section on issues a Super Agent creates")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"**「订阅」只指这个 Super Agent 的范围**",
		"原因 `creator`",
		"chat wakeup",
		"`--parent`",
		"`multica router scope <订阅ID>`",
		"照实说",
		"Owner 同意后再加",
		"multica router subscribe --issue M-30 --anchor-chat current",
		"反例",
		"正例",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the created-issue section lacks %q", want)
		}
	}
}

// The reporting format came from one workspace's notes and the agent's memory,
// so it was lost in another workspace; the guide now carries it for all
// (M-206), and the decision section no longer drops the list when it is empty.
func TestRouterGuideStatesTheReplyFormat(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 每次回复的格式")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the reply format section")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"末尾单独一节「需要你处理」",
		"目前没有",
		"事件批次里没有新东西要告诉 Owner",
		"不写回复（这一轮不输出文字）",
		"只为了把旧的未结事项再列一遍也不行",
		"包括 `[无需你处理]` 开头的静默回复",
		"跟 Owner 用的语言走",
		"Owner 所在时区",
		"`…Z` 时间是 UTC",
		"写明是哪个时区",
		"合并了不等于修好了",
		"已合并，未上线，线上仍会出现",
		"把「是否部署」列进「需要你处理」",
		"已合并，未确认是否已上线",
		"列出**全部**未结事项",
		"`multica notify owner`",
		"转述前先核对",
		// M-696: some agents kept counting across replies (11, 12, 13).
		"**每次回复都从 1 开始编号**",
		"不接着上一条回复往下编",
		"同样从 1 重新排",
		"反例（编号接着上一条回复往下排）",
		"正例（同样的事，从 1 开始）",
		"反例",
		"正例",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the reply format section lacks %q", want)
		}
	}
	if strings.Contains(guide, "没有未结事项时，不写这一段") {
		t.Error("the decision section still drops the list when nothing is open; it should say 目前没有")
	}
	// A quiet batch must not become a reason to leave open items off a reply
	// that is sent: the owner reads only the list at the end (M-162).
	for _, banned := range []string{"再发一遍", "等下次有话要说时一起列", "按未上线说", "默认不回复"} {
		if strings.Contains(section, banned) {
			t.Errorf("the reply format section still says %q", banned)
		}
	}
}

// 「需要你处理」 listed steps that were not the owner's turn yet ("approve the
// release once it is tagged, nothing to do now") and plain notices ("I will
// check again tomorrow"), so the owner could not tell what needed them now
// (M-288). The guide says to leave both out, shows them as the wrong way, and
// no example the guide holds up lists them.
func TestRouterGuideListsOnlyWhatTheOwnerCanDoNow(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 每次回复的格式")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the reply format section")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"只列 Owner 现在就能做、或现在就要决定的事",
		"还没轮到 Owner 的事不列",
		"到了那一步再列",
		"之后会请你做 X",
		"通知不列",
		"写在正文里，不进这一节",
		"就写「目前没有」",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the reply format section lacks %q", want)
		}
	}
	if !strings.Contains(guide, "还没轮到 Owner 的后续步骤、只是告诉 Owner 一声的通知，不算未结事项") {
		t.Error("the decision section does not keep later steps and notices out of the open items")
	}

	notNow := []string{"打完 tag 后请批 release（现在不用操作）", "我会在明天复查"}
	var wrong, held int
	for _, ex := range guideExamples(guide) {
		needsYou := needsYouList(ex.lines)
		if ex.kind == "反例" {
			if containsAll(needsYou, notNow) {
				wrong++
			}
			continue
		}
		held++
		for _, banned := range append(notNow, "现在不用操作", "现在还不用操作", "我会在") {
			if strings.Contains(needsYou, banned) {
				t.Errorf("an example the guide holds up lists %q under 需要你处理:\n%s", banned, needsYou)
			}
		}
	}
	if wrong == 0 {
		t.Errorf("no counterexample lists both %q under 需要你处理", notNow)
	}
	if held == 0 {
		t.Error("found no positive examples in the guide; guideExamples is not reading it")
	}
}

var (
	guideOptionLine    = regexp.MustCompile(`^>\s+- `)
	guideLetteredLine  = regexp.MustCompile(`^>\s+- [A-Z]：\S`)
	guideRecommendLine = regexp.MustCompile(`^>\s+- 推荐`)
	guideLetteredPick  = regexp.MustCompile(`^>\s+- 推荐 [A-Z]：\S`)
)

// The owner wants to answer a decision with just 「1A」 or 「1A 2B」, so every
// option in 「需要你处理」 starts with a letter and still carries what it does
// and what follows, the recommendation names a letter, and the guide says how
// to map such a reply back to an option, asking first when a renumbered list
// makes the same "1A" mean another item (M-686). A bare "A, B or C?" stays the
// wrong way.
func TestRouterGuideLettersEveryOption(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 请 Owner 决定的事")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the owner decision section")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"以「A：」「B：」「C：」开头",
		"写全「做什么 → 会怎样」",
		"只有两个选项时也标",
		"「A：关闭 → ……」「B：先不关 → ……」",
		"不能只写 A、B、C 而不写每个选项做什么",
		"推荐 A：理由",
		"### Owner 回「1A」时怎么对应",
		"「1A 2B」",
		"对不上就先问，不要猜",
		"选了就算确认",
		"按 1A（大仓库缓存怎么重建）：",
		"没回的照样列",
		// A batch can renumber the list while the owner reads an older one,
		// so "1A" may point at another item: ask, never act on the newest.
		// M-696: a "1A" is read against the latest reply's list first.
		"先按你最新一条回复的列表理解",
		"先找出 Owner 可能在回哪份列表",
		"每份都指同一个选项才照做",
		// The boundary is the owner message before this 1A, and a changed
		// approval scope counts as a different option.
		"分界是**这条「1A」之前的那一次 Owner 发言**，不是这条「1A」本身",
		"选项或批准范围变了",
		"什么都不执行",
		"反例（编号被新列表复用）",
		"「1A」在两份列表里指的不是同一件事，我先不动",
		// The counterexample of bare letters keeps its meaning.
		"> 1. M-12（仓库缓存）选哪个方案：A、B 还是 C？推荐 A。",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the owner decision section lacks %q", want)
		}
	}
	if !strings.Contains(guide, "Owner 可以只回「1A」") {
		t.Error("the reply format section does not say options are lettered")
	}

	var options, picks int
	for _, ex := range guideExamples(guide) {
		if ex.kind == "反例" {
			continue
		}
		for _, line := range strings.Split(needsYouList(ex.lines), "\n") {
			switch {
			case guideRecommendLine.MatchString(line):
				picks++
				if !guideLetteredPick.MatchString(line) {
					t.Errorf("a recommendation in an example the guide holds up does not name a letter: %q", line)
				}
			case guideOptionLine.MatchString(line) && strings.Contains(line, "→"):
				options++
				if !guideLetteredLine.MatchString(line) {
					t.Errorf("an option in an example the guide holds up is not lettered: %q", line)
				}
			}
		}
	}
	if options == 0 || picks == 0 {
		t.Errorf("found %d options and %d recommendations in the guide's examples; guideExamples is not reading it", options, picks)
	}
}

var guideNumberedItem = regexp.MustCompile(`^>\s*(\d+)\. `)

// Every 「需要你处理」 the guide holds up is numbered 1, 2, 3 in that reply,
// never carried on from an earlier list, and its counterexample of a list
// that does carry on stays (M-696).
func TestRouterGuideNumbersNeedsYouFromOne(t *testing.T) {
	guide := runRouterGuide(t)
	var lists, carriedOn int
	for _, ex := range guideExamples(guide) {
		var nums []string
		for _, line := range strings.Split(needsYouList(ex.lines), "\n") {
			if m := guideNumberedItem.FindStringSubmatch(line); m != nil {
				nums = append(nums, m[1])
			}
		}
		if len(nums) == 0 {
			continue
		}
		if ex.kind == "反例" {
			if nums[0] != "1" {
				carriedOn++
			}
			continue
		}
		lists++
		for i, n := range nums {
			if want := strconv.Itoa(i + 1); n != want {
				t.Errorf("an example the guide holds up numbers 需要你处理 %v; want 1, 2, 3 …", nums)
				break
			}
		}
	}
	if lists == 0 {
		t.Error("found no numbered 需要你处理 in the guide's examples; guideExamples is not reading it")
	}
	if carriedOn == 0 {
		t.Error("no counterexample numbers 需要你处理 on from an earlier list")
	}
}

type guideExample struct {
	kind  string // "正例", "反例", or "" for an unlabelled quoted example
	lines []string
}

// guideExamples returns the guide's quoted blocks, each labelled by the
// 正例 / 反例 line that introduces it.
func guideExamples(guide string) []guideExample {
	var out []guideExample
	var cur *guideExample
	lead := ""
	for _, line := range strings.Split(guide, "\n") {
		if strings.HasPrefix(line, ">") {
			if cur == nil {
				kind := ""
				for _, k := range []string{"正例", "反例"} {
					if strings.HasPrefix(lead, k) {
						kind = k
					}
				}
				out = append(out, guideExample{kind: kind})
				cur = &out[len(out)-1]
			}
			cur.lines = append(cur.lines, line)
			continue
		}
		cur = nil
		if strings.TrimSpace(line) != "" {
			lead = line
		}
	}
	return out
}

// needsYouList is the 需要你处理 part of a quoted reply, up to the "问题："
// line a counterexample ends with.
func needsYouList(lines []string) string {
	var b strings.Builder
	in := false
	for _, line := range lines {
		if strings.Contains(line, "**需要你处理") {
			in = true
		}
		if strings.HasPrefix(line, "> 问题：") {
			in = false
		}
		if in {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func containsAll(s string, subs []string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

// The guide prints the embedded file verbatim: editing it and releasing the
// CLI is the whole update, and there is no second copy to keep in step.
func TestRouterGuidePrintsTheEmbeddedFile(t *testing.T) {
	if strings.TrimSpace(routerGuide) == "" {
		t.Fatal("router_guide.md is not embedded")
	}
	if got := runRouterGuide(t); got != routerGuide {
		t.Error("`multica router guide` output differs from router_guide.md")
	}
	if strings.HasPrefix(routerGuide, "---") || strings.Contains(routerGuide, "<!--") {
		t.Error("router_guide.md is printed to agents as is; keep skill frontmatter and HTML comments out of it")
	}
}

func runRouterGuide(t *testing.T) string {
	t.Helper()
	var out bytes.Buffer
	routerGuideCmd.SetOut(&out)
	t.Cleanup(func() { routerGuideCmd.SetOut(nil) })
	if err := routerGuideCmd.RunE(routerGuideCmd, nil); err != nil {
		t.Fatalf("multica router guide: %v", err)
	}
	return out.String()
}

// Every text reply in a chat alerts the owner, and the runtime often makes a
// batch turn end with text, so the guide names the line that keeps a batch reply quiet,
// says when not to use it, and shows using it on a decision as the wrong way
// (M-210). The marker must match agentrouter.QuietReplyMarker.
func TestRouterGuideExplainsQuietBatchReplies(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 没事可报的批次")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the quiet batch section")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"`[无需你处理]`",
		"router_chat_quiet",
		"不要写这一行",
		"Owner 自己发起的轮次",
		"API Error:",
		"反例",
		"正例",
		// M-206: quiet skips the alert, never the open items.
		"末尾照样按「每次回复的格式」列出全部未结事项",
		"静默只表示不弹通知",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the quiet batch section lacks %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "也不用把未结的决定事项再列一遍") {
		t.Error("the quiet batch section still lets a quiet reply drop the open items")
	}
	// M-215: with the flag off the guide still says to write no reply, so the
	// section's premise must not say a batch turn can never end without text.
	if !strings.Contains(section, "没事可报就不写回复（这一轮不输出文字）") {
		t.Error("the quiet batch section lacks what to do with router_chat_quiet off")
	}
	if strings.Contains(section, "不能不写字就结束") {
		t.Error("the quiet batch section still says a batch turn cannot end without text")
	}
}
