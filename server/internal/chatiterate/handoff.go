// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package chatiterate

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/agentrouter"
	"github.com/multica-ai/multica/server/pkg/dbid"
	"github.com/multica-ai/multica/server/pkg/protocol"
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
	fmt.Fprintf(&b, "4. 结尾单独一节「%s」，编号列出每一项现在要 Owner 处理或决定的事，每项自成一体："+
		"要决定或要做什么、为什么、各个选项和它们的后果（不要只写字母）、你的推荐（一句话）、批准不包括什么。"+
		"不要写「见上文」「同前」，也不要引用旧对话或已折叠的消息，Owner 只读这一条也能做决定。没有要 Owner 处理的事时写「目前没有」。\n", OwnerAsksHeading)
	b.WriteString("5. 下面的材料可能已经过时：写之前用 `multica issue get` 和 `multica issue comment list` 核对每个事项的当前状态和最新的决定卡，已经处理掉的不要再列。\n")
	b.WriteString("6. 这一轮的输入里如果还有 Owner 的消息或事件批次，一并处理，在同一条回复里回答。\n")

	b.WriteString("\n## 旧对话里最后一次的「" + OwnerAsksHeading + "」（原文）\n")
	if strings.TrimSpace(m.OwnerAsks) == "" {
		b.WriteString("（旧对话里没有找到）\n")
	} else {
		b.WriteString(m.OwnerAsks)
		b.WriteString("\n")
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
			return section, nil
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
		latest[id] = content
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
// still locked, so no claim can read their input before it is there: the turn
// being claimed, else one that already carries a handoff from an earlier
// iteration, else the one the claim order picks (priority, then age). Handoffs
// that moved along from an earlier iteration are brought up to date rather
// than repeated. It returns that turn's input owner, or an invalid id when no
// turn moved.
func attachHandoff(ctx context.Context, tx pgx.Tx, chatID, claiming pgtype.UUID, turns, owners []pgtype.UUID, content string) (pgtype.UUID, error) {
	if len(turns) == 0 {
		return pgtype.UUID{}, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE chat_message SET content = $3
		WHERE chat_session_id = $1 AND role = 'user' AND message_kind = $2 AND task_id = ANY($4::uuid[])`,
		chatID, KindHandoff, content, owners); err != nil {
		return pgtype.UUID{}, fmt.Errorf("update moved chat handoff: %w", err)
	}
	var owner pgtype.UUID
	var carries bool
	if err := tx.QueryRow(ctx, `
		SELECT o.owner, EXISTS (SELECT 1 FROM chat_message m WHERE m.task_id = o.owner AND m.role = 'user' AND m.message_kind = $3)
		FROM (
		    SELECT COALESCE(chat_input_task_id, id) AS owner, id, priority, created_at FROM agent_task_queue
		    WHERE id = ANY($1::uuid[])
		) o
		ORDER BY (o.id = $2) DESC NULLS LAST,
		         EXISTS (SELECT 1 FROM chat_message m WHERE m.task_id = o.owner AND m.role = 'user' AND m.message_kind = $3) DESC,
		         o.priority DESC, o.created_at, o.id
		LIMIT 1`, turns, claiming, KindHandoff).Scan(&owner, &carries); err != nil {
		return pgtype.UUID{}, fmt.Errorf("pick the first moved turn: %w", err)
	}
	if carries {
		return owner, nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO chat_message (id, chat_session_id, role, content, task_id, message_kind, created_at)
		VALUES ($1, $2, 'user', $3, $4, $5, clock_timestamp())`,
		dbid.NewV7(), chatID, content, owner, KindHandoff); err != nil {
		return pgtype.UUID{}, fmt.Errorf("write chat handoff: %w", err)
	}
	return owner, nil
}
