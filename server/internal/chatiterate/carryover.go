// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353), with the owner's to-do book (M-714), and the events of the batches it keeps (M-1113).

package chatiterate

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/pkg/redact"
)

// Message kinds this package writes. Both are assistant-role rows with no
// task: the web renders them as a collapsed card whose first two lines are the
// label and the summary.
const (
	// KindCarryover opens the new chat: where it came from and the recent
	// conversation. The claim hands it to the agent at the start of every run
	// that does not resume a provider session (see CarryoverFor).
	KindCarryover = "chat_iteration"
	// KindNotice closes the old chat: where the conversation went.
	KindNotice = "chat_iteration_notice"
)

// Budgets for the carried-over material, in bytes of UTF-8.
const (
	RecentBudget    = 30 * 1024
	maxMessageBytes = 4000
	maxBatchBytes   = 1500
	// redactMargin is read past maxMessageBytes so that a credential the cut
	// falls into is still recognized and masked before the cut is made.
	redactMargin       = 4096
	maxReplyBytes      = 2000
	maxCarriedReplies  = 5
	maxCarriedBatches  = 3
	maxOpenItems       = 20
	maxTitleRunes      = 200
	carryoverTimestamp = "2006-01-02 15:04"
)

// CarryoverLabel opens every carryover message. Like the Router batch label,
// it says on its own that no person wrote the message, because the claim
// hands it to the agent without an author.
const CarryoverLabel = "[接续上下文 · 系统生成 · 非 Owner 发言]"

// Lines of the carryover's source section, pinned by TestBuildCarryoverHead.
const (
	// CarryoverSourceLine opens the line naming the old chat:
	// "- 原 chat：「<title>」（<id>），已归档".
	CarryoverSourceLine = "- 原 chat："
	// CarryoverTurnsLine opens the line counting the turns that moved along:
	// "- 原对话里还在排队的 <n> 轮已移到这里，…".
	CarryoverTurnsLine = "- 原对话里还在排队的"
)

// NoticeLabel opens the notice left in the old chat.
const NoticeLabel = "[本对话已迭代到新 chat]"

// HistoryMessage is one message of the old chat, newest last.
type HistoryMessage struct {
	Role          string
	Kind          string
	Content       string
	FailureReason string
	CreatedAt     time.Time
}

// OpenItem is an issue in a Super Agent's scope that waits on a person.
type OpenItem struct {
	IssueID    pgtype.UUID
	Key        string
	Title      string
	StatusName string
	// LatestComment is the issue's newest comment, usually the decision card
	// the owner is asked to answer; only the handoff reads it (M-498).
	LatestComment string
}

// Material is everything the carryover message is built from.
type Material struct {
	OldTitle        string
	OldChatID       string
	AgentName       string
	Trigger         string
	EstimatedTokens int64
	Threshold       int64
	SuperAgent      bool
	Subscriptions   int
	Wakeups         int
	// Turns is how many waiting turns moved to the new chat.
	Turns int
	// Fresh marks a carryover for a turn that stays in the chat but starts a
	// new session there because the chat could not be iterated (AtClaim).
	Fresh     bool
	History   []HistoryMessage
	OpenItems []OpenItem
	// OwnerAsks is the last "需要你处理" section the agent wrote in the old
	// chat, in full; only the handoff reads it (M-498).
	OwnerAsks string
	// OwnerTodoBook marks a new chat on the owner's to-do book's rules (M-714):
	// its open items are cards that moved along, so the handoff asks for no
	// 「需要你处理」 list.
	OwnerTodoBook bool
}

// BuildCarryover renders the first message of the new chat. It is built only
// from what the database holds, never from the old provider session, which is
// exactly what may be too large to read.
func BuildCarryover(m Material) string {
	return buildCarryover(m, maxCarriedBatches)
}

// buildCarryover renders the carryover keeping the text of at most
// keepBatches event batches in the recent conversation; a negative
// keepBatches keeps them all, as before M-450, so tests can compare.
func buildCarryover(m Material, keepBatches int) string {
	var b strings.Builder
	b.WriteString(CarryoverLabel)
	b.WriteString("\n")
	if m.Fresh {
		fmt.Fprintf(&b, "这个对话的上下文过大（%s），这一轮不再续接原会话，从这里的摘录接着做；不要重复已经完成的事。\n\n", triggerText(m))
	} else {
		fmt.Fprintf(&b, "从「%s」迭代而来（%s）。旧对话已归档为只读历史，这里是最近的对话和未结事项，接着做即可；不要重复已经完成的事。\n\n", displayTitle(m.OldTitle), triggerText(m))
	}

	b.WriteString("## 来源\n")
	if m.Fresh {
		fmt.Fprintf(&b, "- 对话：「%s」（%s）\n", displayTitle(m.OldTitle), m.OldChatID)
	} else {
		fmt.Fprintf(&b, "%s「%s」（%s），已归档\n", CarryoverSourceLine, displayTitle(m.OldTitle), m.OldChatID)
	}
	if m.SuperAgent || m.Subscriptions > 0 {
		where := "已迁到这里的"
		if m.Fresh {
			where = "绑定在这个对话的"
		}
		fmt.Fprintf(&b, "- %s Super Agent 订阅：%d 个（订阅的状态账本随订阅保留，用 `multica router state` 读取）\n", where, m.Subscriptions)
	}
	if m.Wakeups > 0 {
		fmt.Fprintf(&b, "- 已迁到这里的定时唤醒：%d 个\n", m.Wakeups)
	}
	if m.Turns > 0 {
		fmt.Fprintf(&b, "%s %d 轮已移到这里，它们的消息在这条之后\n", CarryoverTurnsLine, m.Turns)
	}

	recent, rest := splitRecent(m.History, RecentBudget)

	if m.SuperAgent {
		b.WriteString("\n## 未结事项（订阅范围内、当前状态没有自动处理人的 issue）\n")
		if len(m.OpenItems) == 0 {
			b.WriteString("- 无\n")
		}
		for i, it := range m.OpenItems {
			if i == maxOpenItems {
				fmt.Fprintf(&b, "- ……另有 %d 个未列出\n", len(m.OpenItems)-maxOpenItems)
				break
			}
			fmt.Fprintf(&b, "- %s %s（%s）\n", it.Key, oneLine(it.Title), it.StatusName)
		}
		replies := lastReplies(rest, maxCarriedReplies)
		if len(replies) > 0 {
			b.WriteString("\n## 更早的对 Owner 回复（不在下面的最近对话里）\n")
			for _, r := range replies {
				fmt.Fprintf(&b, "\n### %s\n%s\n", r.CreatedAt.UTC().Format(carryoverTimestamp)+" UTC", truncateBytes(r.Content, maxReplyBytes))
			}
		}
	}

	b.WriteString("\n## 最近的对话（旧 → 新）\n")
	if len(recent) == 0 {
		b.WriteString("（没有可带过来的消息）\n")
	}
	entries, older := foldOlderBatches(foldQuietBatches(recent), keepBatches)
	if older > 0 {
		fmt.Fprintf(&b, "\n（更早 %d 条事件批次已折叠，只留最近 %d 条的原文；对它们的回复仍在原位）\n", older, keepBatches)
	}
	for _, e := range entries {
		if e.folded > 0 {
			fmt.Fprintf(&b, "\n（此处折叠 %d 条无需处理的事件批次）\n", e.folded)
			continue
		}
		h := e.msg
		fmt.Fprintf(&b, "\n**%s** · %s\n%s\n", speaker(h, m.AgentName), h.CreatedAt.UTC().Format(carryoverTimestamp)+" UTC", renderBody(h))
	}
	return b.String()
}

// recentEntry is one item of the recent conversation: a message, or a count
// of folded batches standing where they were.
type recentEntry struct {
	msg    HistoryMessage
	folded int
}

// foldQuietBatches drops each Super Agent event batch whose turn ended with a
// quiet reply, together with that reply, and leaves a count where they stood
// (M-423). The quiet reply only says the owner had nothing to do about the
// batch's events, so the pair costs the new session context and tells it
// little the open items do not. The
// pair is one turn only when the reply follows the batch directly: a turn
// that ran several queued batches has them back to back before the reply,
// and any other message in between (an owner message, a failed reply) keeps
// the batches. Owner messages and replies that are not quiet are never
// folded; neighbouring folds merge into one count.
func foldQuietBatches(recent []HistoryMessage) []recentEntry {
	out := make([]recentEntry, 0, len(recent))
	folded := 0
	flush := func() {
		if folded > 0 {
			out = append(out, recentEntry{folded: folded})
			folded = 0
		}
	}
	for i := 0; i < len(recent); {
		if recent[i].Kind != "router_batch" {
			flush()
			out = append(out, recentEntry{msg: recent[i]})
			i++
			continue
		}
		j := i
		for j < len(recent) && recent[j].Kind == "router_batch" {
			j++
		}
		if j < len(recent) && quietBatchReply(recent[j]) {
			folded += j - i
			i = j + 1
			continue
		}
		flush()
		for ; i < j; i++ {
			out = append(out, recentEntry{msg: recent[i]})
		}
	}
	flush()
	return out
}

// foldOlderBatches keeps the text of the newest keep event batches that
// foldQuietBatches left and drops the older ones, returning how many it
// dropped (M-450). The reply that handled a batch, the open items and the
// owner's messages all stay, so only the newest batches' events are worth
// their size. Quiet
// folds are already counted by themselves and are neither counted again nor
// counted toward keep. A batch that foldQuietBatches kept is never followed
// directly by a fold (a run of batches before a quiet reply folds whole), so
// dropping one never puts two folds side by side. A negative keep drops
// nothing.
func foldOlderBatches(entries []recentEntry, keep int) ([]recentEntry, int) {
	if keep < 0 {
		return entries, 0
	}
	drop := make([]bool, len(entries))
	kept, dropped := 0, 0
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].folded > 0 || entries[i].msg.Kind != "router_batch" {
			continue
		}
		if kept < keep {
			kept++
			continue
		}
		drop[i] = true
		dropped++
	}
	if dropped == 0 {
		return entries, 0
	}
	out := make([]recentEntry, 0, len(entries)-dropped)
	for i, e := range entries {
		if !drop[i] {
			out = append(out, e)
		}
	}
	return out, dropped
}

// quietBatchReply reports whether h is an agent reply that opens with the
// Super Agent's quiet marker.
func quietBatchReply(h HistoryMessage) bool {
	return h.Role == "assistant" && h.FailureReason == "" && (h.Kind == "" || h.Kind == "message") &&
		agentrouter.OpensWithQuietMarker(h.Content)
}

// NoticeNewChatLine opens the notice's line that names the new chat's id. The
// web reads the id from it to link the archived chat to the new one
// (packages/core/chat-iterate), so its wording is part of that contract.
const NoticeNewChatLine = "- 新 chat："

// BuildNotice renders the message left in the old chat.
func BuildNotice(newTitle, newChatID string, m Material) string {
	notice := fmt.Sprintf("%s\n对话已移到新 chat「%s」继续（%s）。\n\n%s%s\n- Super Agent 订阅和定时唤醒已随之迁移；这里保留为只读历史。\n",
		NoticeLabel, newTitle, triggerText(m), NoticeNewChatLine, newChatID)
	if m.Turns > 0 {
		notice += fmt.Sprintf("- 还在排队的 %d 轮连同它们的消息已移到新 chat。\n", m.Turns)
	}
	return notice
}

func triggerText(m Material) string {
	switch m.Trigger {
	case TriggerThreshold:
		return fmt.Sprintf("上下文约 %d token，超过阈值 %d", m.EstimatedTokens, m.Threshold)
	case TriggerProviderError:
		return fmt.Sprintf("连续上游错误，且上下文约 %d token，超过阈值 %d", m.EstimatedTokens, m.Threshold)
	case TriggerLeftBehind:
		return "这个对话已迭代到新 chat，这一轮留在了原对话"
	default:
		return "手动迭代"
	}
}

// splitRecent returns the newest messages that fit budget, oldest first, and
// the older ones that did not fit, oldest first. The newest message is always
// kept, truncated if it alone is larger than the budget.
func splitRecent(history []HistoryMessage, budget int) (recent, rest []HistoryMessage) {
	used := 0
	cut := len(history)
	for i := len(history) - 1; i >= 0; i-- {
		size := len(renderBody(history[i])) + 64
		if used+size > budget && cut < len(history) {
			break
		}
		used += size
		cut = i
	}
	return history[cut:], history[:cut]
}

// lastReplies returns up to n of the newest ordinary assistant replies in
// history, oldest first.
func lastReplies(history []HistoryMessage, n int) []HistoryMessage {
	var out []HistoryMessage
	for i := len(history) - 1; i >= 0 && len(out) < n; i-- {
		h := history[i]
		if h.Role == "assistant" && h.FailureReason == "" && (h.Kind == "" || h.Kind == "message") && strings.TrimSpace(h.Content) != "" {
			out = append(out, h)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func speaker(h HistoryMessage, agentName string) string {
	switch {
	case h.Kind == "router_batch":
		return "Super Agent 事件批次"
	case h.Kind == "wakeup":
		return "定时唤醒"
	case h.Role == "user":
		return "用户"
	case agentName != "":
		return agentName
	default:
		return "Agent"
	}
}

func renderBody(h HistoryMessage) string {
	content, limit := strings.TrimSpace(h.Content), maxMessageBytes
	if h.Kind == "router_batch" {
		limit = maxBatchBytes
		// Its events, not the rules it opens with, which alone are longer
		// than the limit (M-1113).
		if excerpt, ok := agentrouter.ChatBatchExcerpt(content, limit); ok {
			content = excerpt
		}
	}
	body := truncateBytes(content, limit)
	if h.FailureReason != "" {
		if body != "" {
			body += "\n"
		}
		body += "（这一轮失败：" + h.FailureReason + "）"
	}
	return body
}

// truncateBytes cuts s to at most n bytes on a rune boundary and marks the cut.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…（已截断）"
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func displayTitle(title string) string {
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	return "未命名"
}

var continuationSuffix = regexp.MustCompile(`（续 (\d+)）$`)

// NextTitle names the new chat after the old one with a continuation number:
// "Mika" becomes "Mika（续 2）", and "Mika（续 2）" becomes "Mika（续 3）".
// An untitled chat is named after its agent. Credentials are masked before the
// cut, which could leave a part of one that is no longer recognized.
func NextTitle(oldTitle, agentName string) string {
	base := strings.TrimSpace(redact.Comment(oldTitle))
	n := 2
	if m := continuationSuffix.FindStringSubmatchIndex(base); m != nil {
		if k, err := strconv.Atoi(base[m[2]:m[3]]); err == nil {
			n = k + 1
		}
		base = strings.TrimSpace(base[:m[0]])
	}
	if base == "" {
		base = strings.TrimSpace(redact.Comment(agentName))
	}
	if base == "" {
		base = "Chat"
	}
	suffix := fmt.Sprintf("（续 %d）", n)
	runes := []rune(base)
	if limit := maxTitleRunes - utf8.RuneCountInString(suffix); len(runes) > limit {
		base = string(runes[:limit])
	}
	return base + suffix
}
