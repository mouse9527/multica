// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498), in a chat with the owner's to-do book (M-714).

package chatiterate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
	"github.com/multica-ai/multica/server/pkg/protocol"
	"github.com/multica-ai/multica/server/pkg/redact"
)

// The owner learns that a chat moved from the agent itself: the first turn of
// the new chat ends with a reply written for the owner, which raises the
// chat's ordinary reply alert. That turn is a turn that moved along with the
// iteration when there is one; otherwise the iteration queues one in its own
// transaction (Result.HandoffTask), so a committed iteration always has the
// turn that answers the owner. Either way the turn's input carries the
// handoff, a hidden user-role row of kind KindHandoff. Because a turn whose input holds
// anything besides a Router batch is not a batch turn, the Super Agent's quiet
// rule (agentrouter.ChatReplyAlert) never silences this reply, even if it
// opens with the quiet marker.

// KindHandoff is the hidden input asking for the first reply of a continued
// chat.
const KindHandoff = protocol.ChatMessageKindChatIterationHandoff

// HandoffLabel opens the handoff. Like the carryover's label, it says on its
// own that no person wrote it.
const HandoffLabel = "[结转后的第一轮 · 系统生成 · 非 Owner 发言]"

// OwnerAsksHeading is the title of the section every Super Agent reply ends
// with (agentrouter's reply format): what the owner can do or decide now.
const OwnerAsksHeading = "需要你处理"

// Budgets for the handoff, in bytes of UTF-8. The old chat's last
// "需要你处理" section is carried whole: an item only that section names (an
// approval asked for in the chat, with no issue behind it) cannot be read back
// from anywhere else. A decision card is carried whole up to maxCardBytes; the
// agent is told to read a longer one, or one beyond maxOpenItemCards, from the
// issue.
const (
	maxCardBytes     = 4000
	maxOpenItemCards = 10
	ownerAsksScan    = 5
)

// BuildHandoff renders the handoff for a continued chat from the material the
// carryover was built from. It tells the agent to write the owner a reply that
// stands on its own: where the chat came from, what is being followed, and
// every open item for the owner written out in full, since the owner can no
// longer see the old chat's messages without going back to it. It carries the
// material for those items: the old chat's last "需要你处理" section, in full,
// and the issues waiting on a person with their latest comment, which is
// usually the decision card.
func BuildHandoff(m Material) string {
	var b strings.Builder
	b.WriteString(HandoffLabel)
	b.WriteString("\n")
	fmt.Fprintf(&b, "这个对话刚从「%s」接到这里（%s）。旧对话已归档，Owner 在这里看不到它的消息，也看不到之前的决定卡。"+
		"这一轮请主动给 Owner 写一条回复，这条回复就是 Owner 收到的提醒：\n", displayTitle(m.OldTitle), triggerText(m))
	fmt.Fprintf(&b, "1. 第一行不要写 `%s`，这一轮一定要让 Owner 知道。\n", agentrouter.QuietReplyMarker)
	fmt.Fprintf(&b, "2. 一两句话说明：对话已从「%s」接到这里，为什么接过来。\n", displayTitle(m.OldTitle))
	b.WriteString("3. 目前在跟进的事项：每项一句话，写清楚现在到哪一步、在等谁。\n")
	if m.OwnerTodoBook {
		fmt.Fprintf(&b, "4. 结尾不写「%s」，也不编号列出要 Owner 处理的事：这个对话有待办账本，旧对话账本里未结的卡和已决定还没确认的决定都已搬到这里，"+
			"Owner 在待办条里能看到。先用 `multica todo list` 核对；下面材料里要 Owner 决定、却还没有卡的事，用 `multica todo add` 补成卡"+
			"（每张卡自成一体，写法见 `multica router guide` 的「Owner 待办账本」），在回复里用一句话说补了哪几张。\n", OwnerAsksHeading)
	} else {
		fmt.Fprintf(&b, "4. 结尾单独一节「%s」，编号列出每一项现在要 Owner 处理或决定的事，每项自成一体："+
			"要决定或要做什么、为什么、各个选项和它们的后果（不要只写字母）、你的推荐（一句话）、批准不包括什么。"+
			"不要写「见上文」「同前」，也不要引用旧对话或已折叠的消息，Owner 只读这一条也能做决定。没有要 Owner 处理的事时写「目前没有」。\n", OwnerAsksHeading)
	}
	b.WriteString("5. 下面的材料可能已经过时：写之前用 `multica issue get` 和 `multica issue comment list` 核对每个事项的当前状态和最新的决定卡，已经处理掉的不要再列。\n")
	b.WriteString("6. 这一轮的输入里如果还有 Owner 的消息或事件批次，一并处理，在同一条回复里回答。\n")

	b.WriteString("\n## 旧对话里最后一次的「" + OwnerAsksHeading + "」（原文）\n")
	if strings.TrimSpace(m.OwnerAsks) == "" {
		b.WriteString("（旧对话里没有找到）\n")
	} else {
		b.WriteString(ownerAsksBegin + "\n")
		b.WriteString(m.OwnerAsks)
		b.WriteString("\n" + ownerAsksEnd + "\n")
	}

	if m.SuperAgent {
		b.WriteString("\n## 等人处理的 issue 和它们最新的一条评论（通常是决定卡）\n")
		if len(m.OpenItems) == 0 {
			b.WriteString("- 无\n")
		}
		for i, it := range m.OpenItems {
			if i == maxOpenItems {
				fmt.Fprintf(&b, "\n……另有 %d 个未列出，用 `multica issue list` 查看\n", len(m.OpenItems)-maxOpenItems)
				break
			}
			fmt.Fprintf(&b, "\n### %s %s（%s）\n", it.Key, oneLine(it.Title), it.StatusName)
			switch {
			case i >= maxOpenItemCards:
				fmt.Fprintf(&b, "（评论没有带上，用 `multica issue comment list %s` 读最新的决定卡）\n", it.Key)
			case strings.TrimSpace(it.LatestComment) == "":
				b.WriteString("（还没有评论）\n")
			default:
				b.WriteString(truncateCard(it.LatestComment, it.Key))
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}

// truncateCard keeps a decision card whole up to maxCardBytes and otherwise
// tells the agent where to read the rest.
func truncateCard(content, key string) string {
	content = strings.TrimSpace(content)
	if len(content) <= maxCardBytes {
		return content
	}
	return truncateBytes(content, maxCardBytes) + fmt.Sprintf("\n（完整内容用 `multica issue comment list %s` 读取）", key)
}

// The old chat's open items sit between these lines in a handoff, so a later
// iteration can carry them on while the handoff is still waiting to be
// answered (handoffOwnerAsks).
const (
	ownerAsksBegin = "<<<原文开始>>>"
	ownerAsksEnd   = "<<<原文结束>>>"
)

// handoffOwnerAsks returns the open items a handoff carried, or "" when it
// carried none.
func handoffOwnerAsks(handoff string) string {
	begin := strings.Index(handoff, ownerAsksBegin+"\n")
	if begin < 0 {
		return ""
	}
	rest := handoff[begin+len(ownerAsksBegin)+1:]
	end := strings.Index(rest, "\n"+ownerAsksEnd+"\n")
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// pendingOwnerAsks returns the open items of a handoff that moved along unanswered
// with the turns owned by owners: the chat it came from has no reply of the
// agent yet that could restate them, so they would otherwise be lost.
func pendingOwnerAsks(ctx context.Context, q Querier, owners []pgtype.UUID) (string, error) {
	if len(owners) == 0 {
		return "", nil
	}
	var content string
	err := q.QueryRow(ctx, `
		SELECT content FROM chat_message
		WHERE role = 'user' AND message_kind = $1 AND task_id = ANY($2::uuid[])
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, KindHandoff, owners).Scan(&content)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load waiting chat handoff: %w", err)
	}
	return handoffOwnerAsks(content), nil
}

// OwnerAsksSection returns the last "需要你处理" section of a reply, from its
// heading to the end of the reply, or "" when the reply has none. The heading
// is a short line naming the section, with or without Markdown heading or
// emphasis marks; the quiet marker ("[无需你处理]") is not one.
func OwnerAsksSection(reply string) string {
	lines := strings.Split(reply, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if isOwnerAsksHeading(lines[i]) {
			return strings.TrimSpace(strings.Join(lines[i:], "\n"))
		}
	}
	return ""
}

func isOwnerAsksHeading(line string) bool {
	text := strings.Trim(line, " \t\r#*_>`")
	text = strings.TrimSpace(strings.TrimRight(text, "：:"))
	text = strings.Trim(text, "「」【】[]")
	if !strings.Contains(text, OwnerAsksHeading) {
		return false
	}
	// A heading, not a sentence that mentions the section.
	return utf8.RuneCountInString(text) <= utf8.RuneCountInString(OwnerAsksHeading)+12
}

// loadOwnerAsks returns the last "需要你处理" section the agent wrote in a
// chat, read from the full reply: the carryover's history cuts long replies,
// and the section is at their end.
func loadOwnerAsks(ctx context.Context, q Querier, chatID pgtype.UUID) (string, error) {
	rows, err := q.Query(ctx, `
		SELECT content FROM chat_message
		WHERE chat_session_id = $1 AND role = 'assistant' AND message_kind = 'message'
		  AND COALESCE(failure_reason, '') = '' AND strpos(content, $2) > 0
		ORDER BY created_at DESC, id DESC
		LIMIT $3`, chatID, OwnerAsksHeading, ownerAsksScan)
	if err != nil {
		return "", fmt.Errorf("load owner asks: %w", err)
	}
	replies, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", fmt.Errorf("load owner asks: %w", err)
	}
	for _, reply := range replies {
		if section := OwnerAsksSection(reply); section != "" {
			return redact.Comment(section), nil
		}
	}
	return "", nil
}

// loadOpenItemCards fills in the latest comment of the first open items.
func loadOpenItemCards(ctx context.Context, q Querier, items []OpenItem) error {
	n := min(len(items), maxOpenItemCards)
	ids := make([]pgtype.UUID, 0, n)
	for _, it := range items[:n] {
		ids = append(ids, it.IssueID)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (issue_id) issue_id, content FROM comment
		WHERE issue_id = ANY($1::uuid[]) AND type = 'comment' AND deleted_at IS NULL
		ORDER BY issue_id, created_at DESC, id DESC`, ids)
	if err != nil {
		return fmt.Errorf("load decision cards: %w", err)
	}
	defer rows.Close()
	latest := map[pgtype.UUID]string{}
	for rows.Next() {
		var id pgtype.UUID
		var content string
		if err := rows.Scan(&id, &content); err != nil {
			return fmt.Errorf("load decision cards: %w", err)
		}
		latest[id] = redact.Comment(content)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("load decision cards: %w", err)
	}
	for i := range items[:n] {
		items[i].LatestComment = latest[items[i].IssueID]
	}
	return nil
}

// attachHandoff writes the handoff into the input of the moved turn that
// answers first, in the iteration's transaction, while the moved turns are
// still locked, so no claim can read their input before it is there. That is
// the turn being claimed, else the queued turn the claim picks first
// (ClaimAgentTask: queued only, priority, then age). A deferred turn (a retry
// not due yet) is not claimable, so it never takes the handoff: when only
// deferred turns moved, attachHandoff attaches nothing and the caller queues a
// turn for the handoff. A handoff another moved turn carries from an earlier
// iteration leaves it: the row is dropped, and a turn whose only input was
// that handoff is cancelled, as another turn now asks for the same reply; so
// exactly one turn asks for the owner's reply. It returns whether it attached
// the handoff, and the turns it cancelled, for the caller to announce after
// the commit.
func attachHandoff(ctx context.Context, tx pgx.Tx, chatID, claiming pgtype.UUID, turns []pgtype.UUID, content string) (bool, []db.AgentTaskQueue, error) {
	if len(turns) == 0 {
		return false, nil, nil
	}
	var first pgtype.UUID
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(chat_input_task_id, id) FROM agent_task_queue
		WHERE id = ANY($1::uuid[]) AND (id = $2 OR status = 'queued')
		ORDER BY (id = $2) DESC NULLS LAST, priority DESC, created_at, id
		LIMIT 1`, turns, claiming).Scan(&first)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, nil, fmt.Errorf("pick the first moved turn: %w", err)
	}
	// The other moved turns that carry a handoff, and whether it is all they
	// carry.
	rows, err := tx.Query(ctx, `
		SELECT t.id, COALESCE(t.chat_input_task_id, t.id),
		       NOT EXISTS (
		           SELECT 1 FROM chat_message o
		           WHERE o.task_id = COALESCE(t.chat_input_task_id, t.id) AND o.role = 'user' AND o.message_kind <> $2)
		FROM agent_task_queue t
		WHERE t.id = ANY($1::uuid[]) AND COALESCE(t.chat_input_task_id, t.id) IS DISTINCT FROM $3::uuid
		  AND EXISTS (
		      SELECT 1 FROM chat_message m
		      WHERE m.task_id = COALESCE(t.chat_input_task_id, t.id) AND m.role = 'user' AND m.message_kind = $2)`,
		turns, KindHandoff, first)
	if err != nil {
		return false, nil, fmt.Errorf("find moved chat handoffs: %w", err)
	}
	type carrier struct {
		id, owner pgtype.UUID
		only      bool
	}
	carriers, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (carrier, error) {
		var c carrier
		err := r.Scan(&c.id, &c.owner, &c.only)
		return c, err
	})
	if err != nil {
		return false, nil, fmt.Errorf("find moved chat handoffs: %w", err)
	}
	q := db.New(tx)
	var cancelled []db.AgentTaskQueue
	for _, c := range carriers {
		if c.only {
			task, err := q.CancelAgentTask(ctx, c.id)
			if err != nil {
				return false, nil, fmt.Errorf("cancel superseded handoff turn: %w", err)
			}
			cancelled = append(cancelled, task)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM chat_message WHERE task_id = $1 AND role = 'user' AND message_kind = $2`, c.owner, KindHandoff); err != nil {
			return false, nil, fmt.Errorf("drop superseded chat handoff: %w", err)
		}
	}
	if !first.Valid {
		return false, cancelled, nil
	}
	tag, err := tx.Exec(ctx, `
		UPDATE chat_message SET content = $3
		WHERE chat_session_id = $1 AND task_id = $2 AND role = 'user' AND message_kind = $4`,
		chatID, first, content, KindHandoff)
	if err != nil {
		return false, nil, fmt.Errorf("update chat handoff: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO chat_message (id, chat_session_id, role, content, task_id, message_kind, created_at)
			VALUES ($1, $2, 'user', $3, $4, $5, clock_timestamp())`,
			dbid.NewV7(), chatID, content, first, KindHandoff); err != nil {
			return false, nil, fmt.Errorf("write chat handoff: %w", err)
		}
	}
	return true, cancelled, nil
}
