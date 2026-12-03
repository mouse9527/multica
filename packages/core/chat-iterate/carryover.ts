// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
//
// An iterated chat's continuation opens with the carryover
// (server/internal/chatiterate, BuildCarryover), a long message written for
// the agent. Its head names the old chat, why the conversation moved and how
// many waiting turns moved along; the web reads those lines to show the owner
// a short notice of their own above it. The wording of these lines is pinned
// on the server by TestBuildCarryoverHeadIsWhatTheWebReads.

/** Message kind of the carryover that opens an iterated chat's continuation. */
export const CHAT_ITERATION_CARRYOVER_KIND = "chat_iteration";

/** First line of every carryover (chatiterate.CarryoverLabel). */
export const CHAT_ITERATION_CARRYOVER_LABEL = "[接续上下文 · 系统生成 · 非 Owner 发言]";

// chatiterate.CarryoverSourceLine: "- 原 chat：「<title>」（<id>），已归档".
const SOURCE_LINE = /^- 原 chat：「(.*)」（([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})），已归档\s*$/m;
// chatiterate.CarryoverTurnsLine: "- 原对话里还在排队的 <n> 轮已移到这里，…".
const TURNS_LINE = /^- 原对话里还在排队的 (\d+) 轮已移到这里/m;
// The second line: "从「<title>」迭代而来（<why>）。旧对话已归档…".
const REASON_END = "）。旧对话已归档";

export interface ChatIterationOrigin {
  /** The archived chat this one continues. */
  fromSessionId: string;
  /** Its title when it was iterated. */
  fromTitle: string;
  /** Why the conversation moved, as the server wrote it; empty when unknown. */
  reason: string;
  /** How many waiting turns moved along and are answered here. */
  movedTurns: number;
}

interface CarryoverLike {
  content: string;
  message_kind?: string | null;
  role?: string;
  task_id?: string | null;
}

/**
 * Whether a message is a system row the server wrote with this kind and
 * label. A message's kind decides; only a row without one, which a client may
 * hold until its next refetch, is recognised by its label, and then only as
 * an assistant row with no task, which every iteration row is and nothing a
 * person or an agent's turn writes is.
 */
export function isChatIterationRow(message: CarryoverLike, kind: string, label: string): boolean {
  if (message.message_kind) return message.message_kind === kind;
  return message.role === "assistant" && !message.task_id && (message.content ?? "").startsWith(label);
}

/** Whether a message is the carryover that opens an iterated chat. */
export function isChatIterationCarryover(message: CarryoverLike): boolean {
  return isChatIterationRow(message, CHAT_ITERATION_CARRYOVER_KIND, CHAT_ITERATION_CARRYOVER_LABEL);
}

/** Where a new chat came from, read from its carryover, or null when the text is not one. */
export function parseChatIterationCarryover(message: CarryoverLike): ChatIterationOrigin | null {
  if (!isChatIterationCarryover(message)) return null;
  const content = message.content ?? "";
  const source = SOURCE_LINE.exec(content);
  if (!source) return null;
  const fromTitle = source[1] ?? "";
  const second = content.split("\n", 2)[1] ?? "";
  const head = `从「${fromTitle}」迭代而来（`;
  const end = second.lastIndexOf(REASON_END);
  const reason = second.startsWith(head) && end >= head.length ? second.slice(head.length, end) : "";
  return {
    fromSessionId: source[2]!,
    fromTitle,
    reason,
    movedTurns: Number(TURNS_LINE.exec(content)?.[1] ?? 0),
  };
}

/**
 * The old chat's title from a chat list entry's last message when that message
 * is a carryover (the server's one-line preview of it: label, then the second
 * line), or null when it is not one. "" when the title did not fit the
 * preview. The list's schema knows no fork kinds, so a carryover's kind reads
 * as absent there, while an ordinary reply's reads "message"; a carryover is
 * an assistant row.
 */
export function chatIterationPreviewTitle(last: { content: string; role?: string; message_kind?: string | null }): string | null {
  if (last.role !== "assistant" || last.message_kind) return null;
  const preview = last.content ?? "";
  if (!preview.startsWith(CHAT_ITERATION_CARRYOVER_LABEL)) return null;
  const rest = preview.slice(CHAT_ITERATION_CARRYOVER_LABEL.length).trimStart();
  const open = "从「";
  const end = rest.indexOf("」迭代而来（");
  return rest.startsWith(open) && end >= open.length ? rest.slice(open.length, end) : "";
}
