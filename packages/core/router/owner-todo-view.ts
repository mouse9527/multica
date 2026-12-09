// Added by the mouse9527/multica fork: the owner's to-do bar reported with each chat message (M-714).
//
// The agent records a choice the owner types in a Super Agent chat ("3B") only
// on a card the owner actually looked at. The bar notes which revision of
// each card the owner has had on screen (open bar, visible page) for at least
// OWNER_TODO_SEEN_MIN_MS. The chat input takes the bar when the owner begins a
// draft and again right before the send: a card is confirmed only when the
// owner had looked at its revision before they began writing and it did not
// change until the send. A card that changed while the bar was folded is not.
// The client reports this, with the text and a fresh submission id, before
// the send, then sends under that id: the server finds the report through the
// send's receipt, so it belongs to that one message and is in place before
// its turn can start. Kept apart from owner-todo.ts so the chat input imports
// it without the bar's hooks (`@multica/core/router/owner-todo-view`).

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
 * A card in a report: confirmed when the owner had looked at this revision on
 * the bar before they began writing, and it did not change until the send.
 * Only a confirmed card takes a typed choice.
 */
export type OwnerTodoReportCard = OwnerTodoViewCard & { confirmed: boolean };

/** A card as the bar showed it when the owner began writing. */
export type OwnerTodoStartCard = OwnerTodoViewCard & { seen: boolean };

/** How long a revision of a card must stay on screen to count as looked at. */
export const OWNER_TODO_SEEN_MIN_MS = 2000;

/** The key of one card of one chat in the sightings. */
export const ownerTodoSightingKey = (wsId: string, chatId: string, cardId: string) => `${wsId}\n${chatId}\n${cardId}`;

/**
 * Which revision of each card the owner has looked at in this window. The bar
 * calls show() while a card is on screen (the bar open, the card in view, the
 * page visible) and hide() when it leaves; a revision on screen for at least
 * OWNER_TODO_SEEN_MIN_MS counts as looked at. A newer revision that has not
 * been on screen that long does not replace the one looked at before.
 */
export class OwnerTodoSightings {
  private shown = new Map<string, { revision: number; since: number }>();
  private seen = new Map<string, number>();

  show(key: string, revision: number, now: number): void {
    const on = this.shown.get(key);
    if (on?.revision === revision) return;
    if (on) this.settle(key, on, now);
    this.shown.set(key, { revision, since: now });
  }

  hide(key: string, now: number): void {
    const on = this.shown.get(key);
    if (!on) return;
    this.settle(key, on, now);
    this.shown.delete(key);
  }

  /** The revision of the card the owner has looked at, if any. */
  seenRevision(key: string, now: number): number | null {
    const on = this.shown.get(key);
    if (on && now - on.since >= OWNER_TODO_SEEN_MIN_MS) return on.revision;
    return this.seen.get(key) ?? null;
  }

  private settle(key: string, on: { revision: number; since: number }, now: number): void {
    if (now - on.since >= OWNER_TODO_SEEN_MIN_MS) this.seen.set(key, on.revision);
  }
}

/** The sightings of this window, written by the bar and read by the chat input. */
export const ownerTodoSightings = new OwnerTodoSightings();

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
 * writing or at the send, confirmed only when the owner had looked at it
 * before they began and it was there at the send, unchanged. A card that
 * changed keeps the revision the owner began with. Null when either bar is
 * unknown: then nothing is reported and no typed choice in the message is
 * recorded.
 */
export function ownerTodoReportOf(
  atStart: OwnerTodoStartCard[] | null,
  atSend: OwnerTodoViewCard[] | null,
): OwnerTodoReportCard[] | null {
  if (!atStart || !atSend) return null;
  const now = new Map(atSend.map((c) => [c.id, c]));
  const out: OwnerTodoReportCard[] = atStart.map(({ seen, ...c }) => {
    const n = now.get(c.id);
    return { ...c, confirmed: seen && !!n && sameCard(c, n) };
  });
  const started = new Set(atStart.map((c) => c.id));
  for (const c of atSend) {
    if (!started.has(c.id)) out.push({ ...c, confirmed: false });
  }
  return out;
}

/**
 * Follows one chat's draft: the bar when the owner began writing it (the
 * draft went from empty to text), with whether the owner had looked at each
 * card's revision by then. A draft that already had text when the tracker
 * started (restored after a reload, or left from another session) has no
 * known start, so its message reports nothing.
 */
export class OwnerTodoDraftTracker {
  private started: boolean;
  private atStart: OwnerTodoStartCard[] | null = null;

  constructor(
    readonly chatId: string,
    draft: string,
  ) {
    this.started = draft.trim() !== "";
  }

  /**
   * Called with the chat's draft on every change; book reads the bar now, and
   * seen says whether the owner has looked at a card's revision.
   */
  onDraft(draft: string, book: () => OwnerTodoBook | undefined, seen: (id: string, revision: number) => boolean): void {
    if (draft.trim() === "") {
      this.started = false;
      this.atStart = null;
      return;
    }
    if (this.started) return;
    this.started = true;
    this.atStart = ownerTodoViewOf(book())?.map((c) => ({ ...c, seen: seen(c.id, c.revision) })) ?? null;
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

/**
 * Follows the draft of the chat the composer is on, and returns what to
 * report when it sends to chatId: null for any other chat or an unknown
 * start.
 */
export function useOwnerTodoDraftReport(
  wsId: string,
  chatId: string | null,
): (sentChatId: string) => OwnerTodoReportCard[] | null {
  const qc = useQueryClient();
  const tracker = useRef<OwnerTodoDraftTracker | null>(null);
  useEffect(() => {
    tracker.current = null;
    // A stand-in chat store without subscribe (tests) follows no draft.
    if (!chatId || typeof useChatStore.subscribe !== "function") return;
    const draftOf = (s: { inputDrafts?: Record<string, string> } | undefined) => s?.inputDrafts?.[chatId] ?? "";
    const t = new OwnerTodoDraftTracker(chatId, draftOf(useChatStore.getState()));
    tracker.current = t;
    const seen = (id: string, revision: number) =>
      ownerTodoSightings.seenRevision(ownerTodoSightingKey(wsId, chatId, id), Date.now()) === revision;
    return useChatStore.subscribe((s) => t.onDraft(draftOf(s), () => bookIn(qc, wsId, chatId), seen));
  }, [qc, wsId, chatId]);
  return useCallback(
    (sentChatId: string) => {
      const t = tracker.current;
      if (!t || t.chatId !== sentChatId) return null;
      return t.reportAtSend(bookIn(qc, wsId, sentChatId));
    },
    [qc, wsId],
  );
}
