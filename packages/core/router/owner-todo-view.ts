// Added by the mouse9527/multica fork: the owner's to-do bar reported with each chat message (M-714, M-732).
//
// The agent records a choice the owner types in a Super Agent chat ("3B") on
// its card only against what the owner's to-do bar showed while they
// wrote it. The chat input takes the bar when the owner begins a draft and
// again right before the send: a card is confirmed only when it was on the
// bar, unchanged, the whole time. The client reports this, with the text and a
// fresh submission id, before the send, then sends under that id: the server
// finds the report through the send's receipt, so it belongs to that one
// message and is in place before its turn can start.
//
// Every card takes a typed plain choice this way, merge and deploy approvals
// included, at its current version (M-732): nothing asks the owner to confirm
// it again, and a card that changed while they wrote is refused by the
// server. Kept apart from owner-todo.ts so the chat input imports it without
// the bar's hooks (`@multica/core/router/owner-todo-view`).

import { useCallback, useEffect, useRef } from "react";
import { type QueryClient, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";
import { useChatStore } from "../chat";
import { createSafeId } from "../utils";
import type { OwnerTodoBook } from "./owner-todo";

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
  /** What to report when sending to chatId: null for any other chat or an unknown start. */
  report: (chatId: string) => OwnerTodoReportCard[] | null;
};

/** Follows the draft of the chat the composer is on, for the report a send makes. */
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
  const report = useCallback(
    (sentChatId: string) => {
      const t = tracker.current;
      if (!t || t.chatId !== sentChatId) return null;
      return t.reportAtSend(bookIn(qc, wsId, sentChatId));
    },
    [qc, wsId],
  );
  return { report };
}
