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
}

/** Whether a message is the carryover that opens an iterated chat. */
export function isChatIterationCarryover(message: CarryoverLike): boolean {
  return (
    message.message_kind === CHAT_ITERATION_CARRYOVER_KIND ||
    // A carryover that just arrived over the realtime channel has no kind
    // until the message list is refetched; its label identifies it meanwhile.
    (message.content ?? "").startsWith(CHAT_ITERATION_CARRYOVER_LABEL)
  );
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
 * The old chat's title from a chat list preview of a carryover (the server's
 * one-line preview of the message: label, then the second line), or null when
 * the preview is not a carryover's. "" when the title did not fit the preview.
 */
export function chatIterationPreviewTitle(preview: string): string | null {
  if (!preview.startsWith(CHAT_ITERATION_CARRYOVER_LABEL)) return null;
  const rest = preview.slice(CHAT_ITERATION_CARRYOVER_LABEL.length).trimStart();
  const open = "从「";
  const end = rest.indexOf("」迭代而来（");
  return rest.startsWith(open) && end >= open.length ? rest.slice(open.length, end) : "";
}
