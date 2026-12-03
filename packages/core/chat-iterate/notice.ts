// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
//
// When a chat is iterated, the server archives it and leaves a notice as its
// last message (server/internal/chatiterate, BuildNotice). The notice names the
// new chat's id on a line of its own; that is the only link from the archived
// chat to its continuation, so the web reads it from there.

import { ApiError } from "../api";
import { isChatIterationRow } from "./carryover";

/** Message kind of the notice an iteration leaves in the archived chat. */
export const CHAT_ITERATION_NOTICE_KIND = "chat_iteration_notice";

/** First line of every notice (chatiterate.NoticeLabel). */
export const CHAT_ITERATION_NOTICE_LABEL = "[本对话已迭代到新 chat]";

// chatiterate.NoticeNewChatLine followed by the new chat's id.
const NEW_CHAT_LINE = /^- 新 chat：([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\s*$/im;
const NEW_CHAT_TITLE = /新 chat「(.*)」继续/;

export interface ChatIterationTarget {
  /** The chat the conversation continues in. */
  sessionId: string;
  /** Its title when the notice was written; empty when the notice has none. */
  title: string;
}

interface NoticeLike {
  content: string;
  message_kind?: string | null;
  role?: string;
  task_id?: string | null;
}

/** The chat a notice points to, or null when the text is not a notice. */
export function parseChatIterationNotice(message: NoticeLike): ChatIterationTarget | null {
  const content = message.content ?? "";
  // The kind decides; a row without one is recognised by its label only as
  // an assistant row with no task (isChatIterationRow), so a person quoting a
  // notice does not turn their message into one (M-492).
  if (!isChatIterationRow(message, CHAT_ITERATION_NOTICE_KIND, CHAT_ITERATION_NOTICE_LABEL)) {
    return null;
  }
  const id = NEW_CHAT_LINE.exec(content)?.[1];
  if (!id) return null;
  return { sessionId: id, title: NEW_CHAT_TITLE.exec(content)?.[1] ?? "" };
}

/** The chat an archived chat continues in, from its newest notice. */
export function findChatIterationTarget(messages: readonly NoticeLike[]): ChatIterationTarget | null {
  for (let i = messages.length - 1; i >= 0; i--) {
    const target = parseChatIterationNotice(messages[i]!);
    if (target) return target;
  }
  return null;
}

/**
 * Whether a send was refused because the chat is archived: it was archived,
 * or continued in a new chat, after this client last saw it. Nothing was
 * stored, so the text is still the composer's draft.
 */
export function isChatSessionArchivedError(err: unknown): boolean {
  return (
    err instanceof ApiError &&
    (err.status === 400 || err.status === 409) &&
    err.message === "chat session is archived"
  );
}

/** The reply alert the server raises for an iterated chat's continuation. */
export interface ChatIterationAlert {
  workspaceId: string;
  /** The new chat. */
  sessionId: string;
  /** The archived chat it continues. */
  fromSessionId: string;
  messageId: string;
  title: string;
  body: string;
}

/**
 * Reads a `chat:reply_notification` payload as an iteration alert. The server
 * adds `iterated_from_chat_session_id` to the alert it raises for a new chat
 * (handler.ChatIterationAlertPayload); any other reply alert returns null.
 */
export function parseChatIterationAlert(payload: unknown): ChatIterationAlert | null {
  if (!payload || typeof payload !== "object") return null;
  const p = payload as Record<string, unknown>;
  const str = (key: string) => (typeof p[key] === "string" ? (p[key] as string) : "");
  const fromSessionId = str("iterated_from_chat_session_id");
  const sessionId = str("chat_session_id");
  if (!fromSessionId || !sessionId) return null;
  return {
    workspaceId: str("workspace_id"),
    sessionId,
    fromSessionId,
    messageId: str("message_id"),
    title: str("title"),
    body: str("body"),
  };
}
