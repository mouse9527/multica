// Added by the mouse9527/multica fork: the owner's to-do bar reported with each chat message (M-714, M-732, M-746).
//
// The agent records a choice the owner types in a Super Agent chat ("2B") on
// its card only against what the owner's to-do bar showed while they
// wrote it. A card's number on the bar is its place among the open cards,
// which moves as cards close or arrive (M-746), so the report carries the
// number the owner saw, and a card counts as unchanged only if it held the
// same place in every bar the owner could have seen while writing.
//
// The bar and the report number the cards from the cached book here
// (ownerTodoPlaces), not from the server's `number`: a choice or an undo
// replaces one cached card, so the server numbers of the others would be
// stale until the book is read again (duplicates, gaps). Only a server that
// says so (`place_numbers`) reads a report's numbers as places; with an
// earlier server, before the deploy or after a rollback, the bar and the
// report keep each card's stored number, the one that server reads reports
// against (ownerTodoNumbers). A report with place numbers goes to a route
// only such a server has (postOwnerTodoView): after a rollback the cache can
// still say place_numbers until the book is read again, and the earlier
// server would read the places as its stored numbers. It refuses the report
// instead, and the typed choice is not recorded.
//
// The chat input takes the bar when the owner begins a draft (their first
// insertion into the empty composer, bound to the text it produced) and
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
import { hashKey, type QueryClient, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";
import { useChatStore } from "../chat";
import { createSafeId } from "../utils";
import type { OwnerTodo, OwnerTodoBook } from "./owner-todo";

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

/**
 * What a send reports. byPlace: some bar the owner saw while writing was
 * numbered by place (place_numbers), so the numbers may be places; the report
 * then goes where only a server that reads places takes it (postOwnerTodoView).
 */
export type OwnerTodoReport = { cards: OwnerTodoReportCard[]; byPlace: boolean };

/** A message longer than this is never a plain choice: no report. */
export const OWNER_TODO_REPORT_MAX_CONTENT = 200;

/** How long a send waits for its report before going ahead without it. */
export const OWNER_TODO_REPORT_TIMEOUT_MS = 3000;

// When a card was written, to the microsecond the server keeps: the server
// orders by it, and trims trailing zeros of the fraction, so the strings
// themselves do not sort.
function writtenAt(todo: OwnerTodo): [number, number] {
  const ms = Date.parse(todo.created_at) || 0;
  const fraction = /\.(\d+)/.exec(todo.created_at)?.[1] ?? "";
  return [ms, Number(`${fraction}000000`.slice(3, 6))];
}

/** The order cards were written in, the server's order of the open cards' numbers. */
export function compareOwnerTodosByWriting(a: OwnerTodo, b: OwnerTodo): number {
  const [am, au] = writtenAt(a);
  const [bm, bu] = writtenAt(b);
  return am - bm || au - bu || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

/**
 * Each open card's number on the bar: its place among the book's open cards
 * in the order they were written, from 1 (M-746). The same rule as the
 * server's `number`, read from the cache as it is now.
 */
export function ownerTodoPlaces(todos: readonly OwnerTodo[]): Map<string, number> {
  const open = todos.filter((t) => t.status === "open").sort(compareOwnerTodosByWriting);
  return new Map(open.map((t, i) => [t.id, i + 1]));
}

/**
 * Each open card's number on the bar of this book: its place (ownerTodoPlaces)
 * when the server numbers cards by place, otherwise the card's stored number
 * as the server sent it (none when 0), which never changes and which an
 * earlier server reads a typed choice against.
 */
export function ownerTodoNumbers(book: Pick<OwnerTodoBook, "place_numbers" | "todos">): Map<string, number> {
  if (book.place_numbers === true) return ownerTodoPlaces(book.todos);
  return new Map(book.todos.filter((t) => t.status === "open" && t.number > 0).map((t) => [t.id, t.number]));
}

/**
 * The open cards a book shows on the bar, or null when the bar records no
 * typed choices: not loaded, not on the book's rules, or an archived chat.
 */
export function ownerTodoViewOf(book: OwnerTodoBook | undefined): OwnerTodoViewCard[] | null {
  if (!book?.enabled || !book.book_rules || !book.chat_active) return null;
  const places = ownerTodoNumbers(book);
  return book.todos
    .filter((t) => t.status === "open")
    .sort(compareOwnerTodosByWriting)
    .map((t) => ({ id: t.id, number: places.get(t.id) ?? 0, revision: t.revision, keys: t.options.map((o) => o.key) }));
}

function sameCard(a: OwnerTodoViewCard, b: OwnerTodoViewCard): boolean {
  return (
    a.number === b.number && a.revision === b.revision && a.keys.length === b.keys.length && a.keys.every((k, i) => k === b.keys[i])
  );
}

/**
 * What to report for a message: every card on the bar when the owner began
 * writing or at the send, confirmed only when it was there both times,
 * unchanged and at the same place, and not among the cards moved: those
 * that left the bar, changed or changed place at any moment in between,
 * even if they came back. A card that changed or moved keeps the revision
 * and number the owner began with.
 * Null when either bar is unknown: then nothing is reported and no typed
 * choice in the message is recorded.
 */
export function ownerTodoReportOf(
  atStart: OwnerTodoViewCard[] | null,
  atSend: OwnerTodoViewCard[] | null,
  moved: ReadonlySet<string> = new Set(),
): OwnerTodoReportCard[] | null {
  if (!atStart || !atSend) return null;
  const now = new Map(atSend.map((c) => [c.id, c]));
  const out: OwnerTodoReportCard[] = atStart.map((c) => {
    const n = now.get(c.id);
    return { ...c, confirmed: !!n && sameCard(c, n) && !moved.has(c.id) };
  });
  const started = new Set(atStart.map((c) => c.id));
  // A card that turned up while the owner wrote has no number they could
  // have meant, and may sit at a place another card held when they began.
  for (const c of atSend) {
    if (!started.has(c.id)) out.push({ ...c, number: 0, confirmed: false });
  }
  return out;
}

/** Adds to moved every card of from that is not on bar, unchanged and at the same place. */
function markMoved(from: OwnerTodoViewCard[], bar: OwnerTodoViewCard[] | null, moved: Set<string>): void {
  const now = new Map((bar ?? []).map((c) => [c.id, c]));
  for (const c of from) {
    const n = now.get(c.id);
    if (!n || !sameCard(c, n)) moved.add(c.id);
  }
}

// The composer's text and the stored draft (Markdown) lay out spaces and
// line breaks differently; a plain choice has no other markup.
function sameText(shown: string, draft: string): boolean {
  return shown.replace(/\s+/g, "") === draft.replace(/\s+/g, "");
}

/** Where a draft began: the bar then, the cards that moved since, and whether a bar since was numbered by place. */
type DraftStart = { atStart: OwnerTodoViewCard[] | null; moved: Set<string>; byPlace: boolean };

/** The start of a draft handed to a send, with the draft's text, until the send's outcome is known. */
export type OwnerTodoHeldDraft = DraftStart & { text: string; failed: boolean };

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
 *
 * The composer clears the draft right before it hands the message to the
 * send, in the same tick, so that the owner can go on writing. The start of
 * the draft just cleared is therefore kept until that tick ends: the send
 * reads it then, and nothing later does.
 *
 * A send that fails puts the text back without the owner typing it. The send
 * therefore holds the start it took (hold) until its outcome is known
 * (settle): the same text put back right after a failure goes on from that
 * start, with every bar since counted, the time the send was under way
 * included. A send that went through drops it, so the same text put back
 * later has no start, and a draft the owner began meanwhile keeps its own.
 *
 * Between the start and the send the bar can change and change back: a card
 * decided, then undone (M-746 review R2). Every bar the cache holds meanwhile
 * goes through onBar, and a card that was not on it unchanged and at its
 * place is moved for good: the owner may have read its number as another
 * card's, so the report does not confirm it.
 */
export class OwnerTodoDraftTracker {
  private started: boolean;
  // The start of a draft cleared in this tick, for the send that cleared it.
  private cleared: OwnerTodoHeldDraft | null = null;
  // The drafts of sends under way, oldest first: several can be queued.
  private held: OwnerTodoHeldDraft[] = [];
  // The draft as the store last had it, until it is cleared.
  private text: string;
  private atStart: OwnerTodoViewCard[] | null = null;
  // The cards of atStart that moved since: see onBar.
  private moved = new Set<string>();
  // A bar since the start was numbered by place.
  private byPlace = false;
  // The bar at the latest insertion into an empty composer, until a draft
  // takes it. undefined: no such insertion since; null: one, before the bar
  // loaded.
  private edited: OwnerTodoViewCard[] | null | undefined = undefined;
  // The cards of edited that moved since, handed to the draft that takes it.
  private editedMoved = new Set<string>();
  // A bar since that insertion was numbered by place, handed on likewise.
  private editedByPlace = false;
  // The composer's text after the owner's latest edit, until a draft takes it.
  private typed: string | undefined = undefined;

  constructor(
    readonly chatId: string,
    draft: string,
  ) {
    this.started = draft.trim() !== "";
    this.text = draft;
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
    this.editedMoved = new Set();
    this.editedByPlace = numberedByPlace(book);
  }

  /** Called with every state of the chat's book in the cache, as the bar shows it. */
  onBar(book: OwnerTodoBook | undefined): void {
    const bar = ownerTodoViewOf(book);
    if (this.atStart) {
      markMoved(this.atStart, bar, this.moved);
      this.byPlace = this.byPlace || numberedByPlace(book);
    }
    for (const h of this.held) {
      if (h.atStart) markMoved(h.atStart, bar, h.moved);
      h.byPlace = h.byPlace || numberedByPlace(book);
    }
    if (this.edited) {
      markMoved(this.edited, bar, this.editedMoved);
      this.editedByPlace = this.editedByPlace || numberedByPlace(book);
    }
  }

  /** Called with the composer's text after each edit the owner makes. */
  onTyped(text: string): void {
    this.typed = text;
  }

  /** Called with the chat's draft on every change. */
  onDraft(draft: string): void {
    if (draft.trim() === "") {
      if (this.started) {
        const cleared = { atStart: this.atStart, moved: this.moved, byPlace: this.byPlace, text: this.text, failed: false };
        this.cleared = cleared;
        queueMicrotask(() => {
          if (this.cleared === cleared) this.cleared = null;
        });
      }
      this.started = false;
      this.atStart = null;
      this.moved = new Set();
      this.byPlace = false;
      return;
    }
    this.text = draft;
    if (this.started) return;
    this.started = true;
    this.cleared = null;
    const typedHere = this.edited !== undefined && this.typed !== undefined && sameText(this.typed, draft);
    const back = typedHere ? undefined : this.held.find((h) => h.failed && sameText(h.text, draft));
    if (back) this.held = this.held.filter((h) => h !== back);
    this.atStart = typedHere ? (this.edited ?? null) : (back?.atStart ?? null);
    this.moved = typedHere ? this.editedMoved : (back?.moved ?? new Set());
    this.byPlace = typedHere ? this.editedByPlace : (back?.byPlace ?? false);
    this.edited = undefined;
    this.editedMoved = new Set();
    this.editedByPlace = false;
    this.typed = undefined;
  }

  /**
   * Called when a send begins: takes the start of the draft it just cleared,
   * to be settled with its outcome. Null when it cleared none.
   */
  hold(): OwnerTodoHeldDraft | null {
    const draft = this.cleared;
    if (draft && !this.held.includes(draft)) this.held.push(draft);
    return draft;
  }

  /**
   * Called with the outcome of the send that held draft, before the composer
   * hears of it. The composer puts a failed text back at once if at all, so
   * the start waits for that only until the current task ends.
   */
  settle(draft: OwnerTodoHeldDraft, sent: boolean): void {
    const drop = () => {
      this.held = this.held.filter((h) => h !== draft);
    };
    if (sent) return drop();
    draft.failed = true;
    setTimeout(drop, 0);
  }

  /** The draft being sent: the one in the composer, or the one the send just cleared. */
  private sending(): DraftStart | null {
    return this.started ? { atStart: this.atStart, moved: this.moved, byPlace: this.byPlace } : this.cleared;
  }

  /** The report for sending the draft now, given the bar now. */
  reportAtSend(book: OwnerTodoBook | undefined): OwnerTodoReportCard[] | null {
    const draft = this.sending();
    if (!draft) return null;
    const atSend = ownerTodoViewOf(book);
    if (draft.atStart) markMoved(draft.atStart, atSend, draft.moved);
    return ownerTodoReportOf(draft.atStart, atSend, draft.moved);
  }

  /**
   * Whether the report for a send now may carry place numbers: a bar from
   * the draft's start to the send, book included, was numbered by place.
   */
  byPlaceAtSend(book: OwnerTodoBook | undefined): boolean {
    return (this.sending()?.byPlace ?? false) || numberedByPlace(book);
  }
}

function numberedByPlace(book: OwnerTodoBook | undefined): boolean {
  return ownerTodoViewOf(book) !== null && book?.place_numbers === true;
}

/**
 * Tells the server what the bar showed while the owner wrote content. A
 * report by place goes to /todos/view/places, which a server from before
 * place numbers does not have: it fails there rather than being read against
 * that server's stored numbers.
 */
export async function postOwnerTodoView(
  wsId: string,
  chatId: string,
  submissionId: string,
  content: string,
  report: OwnerTodoReport,
): Promise<void> {
  const path = report.byPlace ? "todos/view/places" : "todos/view";
  await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/${path}`, {
    method: "POST",
    headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId },
    body: JSON.stringify({ submission_id: submissionId, content, cards: report.cards }),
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
  report: OwnerTodoReport | null,
): Promise<string | null> {
  if (!report || report.cards.length === 0 || content.length > OWNER_TODO_REPORT_MAX_CONTENT) return null;
  const submissionId = createSafeId();
  let timer: ReturnType<typeof setTimeout> | undefined;
  const reported = await Promise.race([
    postOwnerTodoView(wsId, chatId, submissionId, content, report).then(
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
  report: (chatId: string) => OwnerTodoReport | null;
  /** The owner is about to insert into an empty composer: the bar now is where their draft starts. */
  markEdit: () => void;
  /** The composer's text after an edit the owner made. */
  markTyped: (text: string) => void;
  /**
   * Wraps the chat's send, which resolves to whether the message went out, so
   * that a draft put back after a failure keeps the start it had.
   */
  follow: <A extends unknown[]>(send: (...args: A) => Promise<boolean>) => (...args: A) => Promise<boolean>;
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
    const unsubscribeDraft = useChatStore.subscribe((s) => t.onDraft(draftOf(s)));
    // Every state of the chat's book the cache takes (a read, a choice, an
    // undo) is a bar the owner may have seen while writing.
    const key = hashKey(ownerTodoKey(wsId, chatId));
    const unsubscribeBar = qc.getQueryCache().subscribe((event) => {
      if (event.query.queryHash === key) t.onBar(event.query.state.data as OwnerTodoBook | undefined);
    });
    return () => {
      unsubscribeDraft();
      unsubscribeBar();
    };
  }, [qc, wsId, chatId]);
  const report = useCallback(
    (sentChatId: string) => {
      const t = tracker.current;
      if (!t || t.chatId !== sentChatId) return null;
      const book = bookIn(qc, wsId, sentChatId);
      const cards = t.reportAtSend(book);
      return cards ? { cards, byPlace: t.byPlaceAtSend(book) } : null;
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
  const follow = useCallback(
    <A extends unknown[]>(send: (...args: A) => Promise<boolean>) =>
      async (...args: A): Promise<boolean> => {
        const t = tracker.current;
        const draft = t?.hold() ?? null;
        let sent = false;
        try {
          sent = await send(...args);
          return sent;
        } finally {
          if (t && draft) t.settle(draft, sent);
        }
      },
    [],
  );
  return { report, markEdit, markTyped, follow };
}
