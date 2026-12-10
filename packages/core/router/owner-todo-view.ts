// Added by the mouse9527/multica fork: the owner's to-do bar reported with each chat message, and typed choices the owner confirms (M-714).
//
// The agent records a choice the owner types in a Super Agent chat ("3B") on
// an ordinary card only against what the owner's to-do bar showed while they
// wrote it. The chat input takes the bar when the owner begins a draft and
// again right before the send: a card is confirmed only when it was on the
// bar, unchanged, the whole time. The client reports this, with the text and a
// fresh submission id, before the send, then sends under that id: the server
// finds the report through the send's receipt, so it belongs to that one
// message and is in place before its turn can start.
//
// A merge or deploy approval is never recorded from typed words, nor a card
// the agent changed after writing it (revision above 1), which the owner may
// have read at an older version, with the bar folded while it changed. When
// the draft is a plain choice that names one, the bar shows that card's
// version, HEAD and chosen option above the input, and the owner's
// confirmation decides it on the card at the version shown
// (ownerTodoTypedConfirms); the draft is not sent as a message. Kept apart from owner-todo.ts so the chat
// input imports it without the bar's hooks
// (`@multica/core/router/owner-todo-view`).

import { useCallback, useEffect, useRef } from "react";
import { type QueryClient, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";
import { useChatStore } from "../chat";
import { createSafeId } from "../utils";
import type { OwnerTodo, OwnerTodoBook } from "./owner-todo";

/** The cache key of a chat's to-do book: routerKeys.all(wsId) + "owner-todos". */
export const ownerTodoKey = (wsId: string, chatId: string) => ["router", wsId, "owner-todos", chatId] as const;

/** An open card as the owner's to-do bar shows it. */
export type OwnerTodoViewCard = { id: string; revision: number; keys: string[] };

/**
 * A card in a report: confirmed when it was on the bar, unchanged, from when
 * the owner began writing until the send. Only a confirmed ordinary card
 * takes a typed choice.
 */
export type OwnerTodoReportCard = OwnerTodoViewCard & { confirmed: boolean };

/** A message longer than this is never a plain choice: no report. */
export const OWNER_TODO_REPORT_MAX_CONTENT = 200;

/** How long a send waits for its report before going ahead without it. */
export const OWNER_TODO_REPORT_TIMEOUT_MS = 3000;

/**
 * The open cards a book shows on the bar, or null when the bar records no
 * typed choices: not loaded, not on the book's rules, or an archived chat.
 */
export function ownerTodoViewOf(book: OwnerTodoBook | undefined): OwnerTodoViewCard[] | null {
  if (!book?.enabled || !book.book_rules || !book.chat_active) return null;
  return book.todos
    .filter((t) => t.status === "open")
    .map((t) => ({ id: t.id, revision: t.revision, keys: t.options.map((o) => o.key) }));
}

function sameCard(a: OwnerTodoViewCard, b: OwnerTodoViewCard): boolean {
  return a.revision === b.revision && a.keys.length === b.keys.length && a.keys.every((k, i) => k === b.keys[i]);
}

/**
 * What to report for a message: every card on the bar when the owner began
 * writing or at the send, confirmed only when it was there both times,
 * unchanged. A card that changed keeps the revision the owner began with.
 * Null when either bar is unknown: then nothing is reported and no typed
 * choice in the message is recorded.
 */
export function ownerTodoReportOf(
  atStart: OwnerTodoViewCard[] | null,
  atSend: OwnerTodoViewCard[] | null,
): OwnerTodoReportCard[] | null {
  if (!atStart || !atSend) return null;
  const now = new Map(atSend.map((c) => [c.id, c]));
  const out: OwnerTodoReportCard[] = atStart.map((c) => {
    const n = now.get(c.id);
    return { ...c, confirmed: !!n && sameCard(c, n) };
  });
  const started = new Set(atStart.map((c) => c.id));
  for (const c of atSend) {
    if (!started.has(c.id)) out.push({ ...c, confirmed: false });
  }
  return out;
}

/**
 * Follows one chat's draft: the bar when the owner began writing it (the
 * draft went from empty to text). A draft that already had text when the
 * tracker started (restored after a reload, or left from another session)
 * has no known start, so its message reports nothing.
 */
export class OwnerTodoDraftTracker {
  private started: boolean;
  private atStart: OwnerTodoViewCard[] | null = null;

  constructor(
    readonly chatId: string,
    draft: string,
  ) {
    this.started = draft.trim() !== "";
  }

  /** Called with the chat's draft on every change; book reads the bar now. */
  onDraft(draft: string, book: () => OwnerTodoBook | undefined): void {
    if (draft.trim() === "") {
      this.started = false;
      this.atStart = null;
      return;
    }
    if (this.started) return;
    this.started = true;
    this.atStart = ownerTodoViewOf(book());
  }

  /** The report for sending the draft now, given the bar now. */
  reportAtSend(book: OwnerTodoBook | undefined): OwnerTodoReportCard[] | null {
    if (!this.started) return null;
    return ownerTodoReportOf(this.atStart, ownerTodoViewOf(book));
  }
}

/** A card as a typed choice can name it: its number on the bar and its keys. */
export type OwnerChoiceCard = { id: string; number: number; keys: string[] };

const CHOICE_PREFIXES = ["好的", "那就", "确认", "好", "就", "行", "ok"];
const CHOICE_SEP = /^[\s,，;；、]/u;
const CHOICE_SEPS = /^[\s,，;；、]+/u;
const CHOICE_TAIL = /[\s。.!！~～]+$/u;

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/**
 * Reads a message that is a plain choice and nothing else, as the server does
 * (agentrouter.parseOwnerChoices): one or more of "3B", "#3 B", "3. B",
 * "3：B", "3 选 B" (a card's number, then one of its option keys, case
 * aside), separated by spaces or commas, or "B" / "选 B" when the bar shows
 * exactly one open card; optionally opened by 好的 / 那就 / 确认 / ok and
 * closed by 吧 and punctuation. Returns the chosen key per card id, or null
 * when it is not a plain choice.
 */
export function parseOwnerChoices(content: string, cards: OwnerChoiceCard[]): Map<string, string> | null {
  let s = content.trim();
  for (const p of CHOICE_PREFIXES) {
    if (s.slice(0, p.length).toLowerCase() === p) {
      s = s.slice(p.length);
      break;
    }
  }
  s = s.replace(CHOICE_TAIL, "");
  if (s.endsWith("吧")) s = s.slice(0, -1).replace(CHOICE_TAIL, "");
  const tokens: { re: RegExp; id: string; key: string }[] = [];
  for (const c of cards) {
    for (const k of c.keys) {
      if (c.number > 0) {
        tokens.push({
          re: new RegExp(`^#?${c.number}\\s*[.:：、)）-]?\\s*(?:选择|选)?\\s*${escapeRegExp(k)}`, "iu"),
          id: c.id,
          key: k,
        });
      }
      if (cards.length === 1) {
        tokens.push({ re: new RegExp(`^(?:选择|选)?\\s*${escapeRegExp(k)}`, "iu"), id: c.id, key: k });
      }
    }
  }
  const out = new Map<string, string>();
  for (;;) {
    s = s.replace(CHOICE_SEPS, "");
    if (s === "") break;
    let hits = 0;
    let hit: { id: string; key: string; end: number } | null = null;
    for (const tok of tokens) {
      const m = tok.re.exec(s);
      if (!m) continue;
      const end = m[0].length;
      if (end < s.length && !CHOICE_SEP.test(s.slice(end))) continue;
      hits++;
      hit = { id: tok.id, key: tok.key, end };
    }
    if (hits !== 1 || !hit) return null;
    const prev = out.get(hit.id);
    if (prev !== undefined && prev !== hit.key) return null;
    out.set(hit.id, hit.key);
    s = s.slice(hit.end);
  }
  return out.size > 0 ? out : null;
}

/** A card the owner's draft chooses that they confirm themselves. */
export type OwnerTodoTypedConfirm = { todo: OwnerTodo; key: string };

/** True for the cards the owner decides only on the card: merge and deploy approvals. */
export function isOwnerTodoApproval(todo: Pick<OwnerTodo, "kind">): boolean {
  return todo.kind === "merge" || todo.kind === "deploy";
}

/**
 * True for the cards whose typed choice the owner confirms on the card: an
 * approval, or a card changed after it was written, whose version the owner
 * may not have read. The server records neither from typed words.
 */
export function ownerTodoNeedsConfirm(todo: Pick<OwnerTodo, "kind" | "revision">): boolean {
  return isOwnerTodoApproval(todo) || todo.revision > 1;
}

/**
 * The cards a draft chooses that the owner confirms themselves
 * (ownerTodoNeedsConfirm) when it is a plain choice against the bar's open
 * cards, in the bar's order; others tells whether it also chooses on open
 * cards the agent records. A draft that also names cards decided
 * meanwhile ("1A 2B" once card 1 is confirmed) still shows its open ones.
 * Empty when the book takes no typed choices.
 */
export function ownerTodoTypedConfirms(
  book: OwnerTodoBook | undefined,
  draft: string,
): { confirms: OwnerTodoTypedConfirm[]; others: boolean } {
  if (!book?.enabled || !book.book_rules || !book.chat_active || draft.length > OWNER_TODO_REPORT_MAX_CONTENT) {
    return { confirms: [], others: false };
  }
  const open = book.todos.filter((t) => t.status === "open");
  const asCard = (t: OwnerTodo) => ({ id: t.id, number: t.number, keys: t.options.map((o) => o.key) });
  const closed = book.todos.filter((t) => t.status !== "open" && t.number > 0);
  const choices =
    parseOwnerChoices(draft, open.map(asCard)) ??
    (closed.length > 0 ? parseOwnerChoices(draft, [...open, ...closed].map(asCard)) : null);
  const confirms: OwnerTodoTypedConfirm[] = [];
  let others = false;
  if (!choices) return { confirms, others };
  for (const t of open) {
    const key = choices.get(t.id);
    if (key === undefined) continue;
    if (ownerTodoNeedsConfirm(t)) confirms.push({ todo: t, key });
    else others = true;
  }
  return { confirms, others };
}

/** Tells the server what the bar showed while the owner wrote content. */
export async function postOwnerTodoView(
  wsId: string,
  chatId: string,
  submissionId: string,
  content: string,
  cards: OwnerTodoReportCard[],
): Promise<void> {
  await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/todos/view`, {
    method: "POST",
    headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId },
    body: JSON.stringify({ submission_id: submissionId, content, cards }),
  });
}

/**
 * Reports the bar before a send under a fresh submission id. It resolves to
 * the id once the server has the report, so the message is sent under it and
 * the report belongs to that one send; or to null on a failure or after
 * OWNER_TODO_REPORT_TIMEOUT_MS, and the message is sent as usual. It never
 * fails the send: without a report the typed choice is not recorded, and the
 * owner chooses on the card.
 */
export async function reportOwnerTodoView(
  wsId: string,
  chatId: string,
  content: string,
  cards: OwnerTodoReportCard[] | null,
): Promise<string | null> {
  if (!cards || cards.length === 0 || content.length > OWNER_TODO_REPORT_MAX_CONTENT) return null;
  const submissionId = createSafeId();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const reported = await Promise.race([
    postOwnerTodoView(wsId, chatId, submissionId, content, cards).then(
      () => true,
      () => false,
    ),
    new Promise<boolean>((resolve) => {
      timer = setTimeout(() => resolve(false), OWNER_TODO_REPORT_TIMEOUT_MS);
    }),
  ]);
  clearTimeout(timer);
  return reported ? submissionId : null;
}

function bookIn(qc: QueryClient, wsId: string, chatId: string): OwnerTodoBook | undefined {
  return qc.getQueryData<OwnerTodoBook>(ownerTodoKey(wsId, chatId));
}

/** What the chat input does with the owner's to-do bar around a send. */
export type OwnerTodoSend = {
  /** True when the content chooses on a card the owner confirms themselves: not sent; they confirm above the input. */
  holdsConfirm: (chatId: string, content: string) => boolean;
  /** What to report when sending to chatId: null for any other chat or an unknown start. */
  report: (chatId: string) => OwnerTodoReportCard[] | null;
};

/**
 * Follows the draft of the chat the composer is on, for the report a send
 * makes, and tells apart a draft that chooses on a card the owner confirms.
 */
export function useOwnerTodoSend(wsId: string, chatId: string | null): OwnerTodoSend {
  const qc = useQueryClient();
  const tracker = useRef<OwnerTodoDraftTracker | null>(null);
  useEffect(() => {
    tracker.current = null;
    // A stand-in chat store without subscribe (tests) follows no draft.
    if (!chatId || typeof useChatStore.subscribe !== "function") return;
    const draftOf = (s: { inputDrafts?: Record<string, string> } | undefined) => s?.inputDrafts?.[chatId] ?? "";
    const t = new OwnerTodoDraftTracker(chatId, draftOf(useChatStore.getState()));
    tracker.current = t;
    return useChatStore.subscribe((s) => t.onDraft(draftOf(s), () => bookIn(qc, wsId, chatId)));
  }, [qc, wsId, chatId]);
  const holdsConfirm = useCallback(
    (sentChatId: string, content: string) =>
      ownerTodoTypedConfirms(bookIn(qc, wsId, sentChatId), content).confirms.length > 0,
    [qc, wsId],
  );
  const report = useCallback(
    (sentChatId: string) => {
      const t = tracker.current;
      if (!t || t.chatId !== sentChatId) return null;
      return t.reportAtSend(bookIn(qc, wsId, sentChatId));
    },
    [qc, wsId],
  );
  return { holdsConfirm, report };
}
