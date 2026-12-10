// Added by the mouse9527/multica fork: the owner's to-do bar reported with each chat message (M-714, M-732, M-746).
//
// The agent records a choice the owner types in a Super Agent chat ("2B") on
// its card only against what the owner's to-do bar showed while they
// wrote it. A card's number on the bar is its place among the open cards,
// which moves as cards close or arrive (M-746), so the report carries the
// number the owner saw, and a card counts as unchanged only at the same place. The chat input takes the bar when the owner begins a draft (their
// first insertion into the empty composer, bound to the text it produced) and
// again right before the send: a card
// is confirmed only when it was on the bar, unchanged, the whole time. The
// client reports this, with the text and a fresh submission id, before the
// send, then sends under that id: the server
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

/** An open card as the owner's to-do bar shows it: its number there (its place), revision and option keys. */
export type OwnerTodoViewCard = { id: string; number: number; revision: number; keys: string[] };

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
    .map((t) => ({ id: t.id, number: t.number, revision: t.revision, keys: t.options.map((o) => o.key) }));
}

function sameCard(a: OwnerTodoViewCard, b: OwnerTodoViewCard): boolean {
  return (
    a.number === b.number && a.revision === b.revision && a.keys.length === b.keys.length && a.keys.every((k, i) => k === b.keys[i])
  );
}

/**
 * What to report for a message: every card on the bar when the owner began
 * writing or at the send, confirmed only when it was there both times,
 * unchanged and at the same place. A card that changed or moved keeps the
 * revision and number the owner began with.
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
  // A card that turned up while the owner wrote has no number they could
  // have meant, and may sit at a place another card held when they began.
  for (const c of atSend) {
    if (!started.has(c.id)) out.push({ ...c, number: 0, confirmed: false });
  }
  return out;
}

// The composer's text and the stored draft (Markdown) lay out spaces and
// line breaks differently; a plain choice has no other markup.
function sameText(shown: string, draft: string): boolean {
  return shown.replace(/\s+/g, "") === draft.replace(/\s+/g, "");
}

/**
 * Follows one chat's draft: the bar when the owner began writing it. The
 * start is the owner's first insertion into an empty composer (onEdit, from
 * the composer's own input events), not the draft reaching the chat store:
 * the composer writes the store only after a debounce that each keystroke
 * restarts, so a card changed between the first keystroke and that write
 * would otherwise count as seen before the owner wrote (M-732 review R1).
 *
 * The draft going from empty to text takes the bar of the latest such
 * insertion only when the draft is the text the owner's editing left in the
 * composer (onTyped, read after each edit). The chat store also takes drafts
 * nobody typed there: a queued message put back for editing, voice, an
 * inserted prompt. Those reach the store with other text than the composer
 * last showed after an edit, so they never take the bar of an unrelated
 * keystroke (M-732 review R2). A draft without such a start, or that already
 * had text when the tracker started (restored after a reload, or left from
 * another session), reports nothing, and a typed choice in it is not
 * recorded.
 */
export class OwnerTodoDraftTracker {
  private started: boolean;
  private atStart: OwnerTodoViewCard[] | null = null;
  // The bar at the latest insertion into an empty composer, until a draft
  // takes it. undefined: no such insertion since; null: one, before the bar
  // loaded.
  private edited: OwnerTodoViewCard[] | null | undefined = undefined;
  // The composer's text after the owner's latest edit, until a draft takes it.
  private typed: string | undefined = undefined;

  constructor(
    readonly chatId: string,
    draft: string,
  ) {
    this.started = draft.trim() !== "";
  }

  /**
   * Called when the owner inserts into an empty composer (typed text, the
   * start of a composition, a paste or a drop), before the insertion lands;
   * book reads the bar now. A later one replaces it: an empty composer means
   * a new start. Kept across the store catching up with an emptied draft, so
   * a draft begun again right after it is emptied keeps its own start.
   */
  onEdit(book: OwnerTodoBook | undefined): void {
    this.edited = ownerTodoViewOf(book);
  }

  /** Called with the composer's text after each edit the owner makes. */
  onTyped(text: string): void {
    this.typed = text;
  }

  /** Called with the chat's draft on every change. */
  onDraft(draft: string): void {
    if (draft.trim() === "") {
      this.started = false;
      this.atStart = null;
      return;
    }
    if (this.started) return;
    this.started = true;
    const typedHere = this.edited !== undefined && this.typed !== undefined && sameText(this.typed, draft);
    this.atStart = typedHere ? (this.edited ?? null) : null;
    this.edited = undefined;
    this.typed = undefined;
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
  /** The owner is about to insert into an empty composer: the bar now is where their draft starts. */
  markEdit: () => void;
  /** The composer's text after an edit the owner made. */
  markTyped: (text: string) => void;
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
    return useChatStore.subscribe((s) => t.onDraft(draftOf(s)));
  }, [qc, wsId, chatId]);
  const report = useCallback(
    (sentChatId: string) => {
      const t = tracker.current;
      if (!t || t.chatId !== sentChatId) return null;
      return t.reportAtSend(bookIn(qc, wsId, sentChatId));
    },
    [qc, wsId],
  );
  const markEdit = useCallback(() => {
    const t = tracker.current;
    if (t) t.onEdit(bookIn(qc, wsId, t.chatId));
  }, [qc, wsId]);
  const markTyped = useCallback((text: string) => {
    tracker.current?.onTyped(text);
  }, []);
  return { report, markEdit, markTyped };
}
