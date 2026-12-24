// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards and choices the agent records for the owner (M-714), open cards on the chat's badge (M-733), undoing a choice before it reaches the agent (M-741), the owner's own words with a choice (M-795), what every book holds at one moment (M-1094).
//
// The decisions the chat's agent asks of the owner. The book is read once and
// then follows the WebSocket: the server announces chat:owner_todo to the
// chat's creator whenever the agent writes the book or the owner decides,
// archiving or restoring the chat (chat:session_updated with a status) and a
// reconnect read it again. It never polls.

import { useCallback, useEffect } from "react";
import { type QueryClient, queryOptions, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { z } from "zod";
import { api, parseWithFallback } from "../api";
import { useWS } from "../realtime/provider";
import { ownerTodoKey } from "./owner-todo-view";
import { routerChatsOptions } from "./queries";
import { chatKeys } from "../chat/queries";

/** Frontend flag: the owner's to-do bar; on only while router_chat is. */
export const OWNER_TODO_FLAG = "owner_todo_v1";

/**
 * The choice "other, I write it myself" (M-795): the owner's own answer
 * instead of one of the card's options, in owner_note. Longer than any option
 * key can be, so no card has an option with it (agentrouter.OwnerTodoOtherKey).
 */
export const OWNER_TODO_OTHER_KEY = "_owner_own_answer";

/** The most characters the owner can write with a choice (agentrouter.MaxOwnerTodoNoteLen). */
export const OWNER_TODO_NOTE_MAX = 2000;

const nullableString = z.string().nullable().optional().transform((v) => v ?? null);

const OwnerTodoOptionSchema = z.object({
  key: z.string(),
  label: z.string().default(""),
  consequence: z.string().default(""),
});

export const OwnerTodoStatusSchema = z
  .enum(["open", "decided", "acked", "withdrawn"])
  .catch("withdrawn");

/** An approval card (merge, deploy) or an ordinary decision. */
export const OwnerTodoKindSchema = z
  .enum(["decision", "merge", "deploy"])
  .nullable()
  .optional()
  .catch("decision")
  .transform((v) => v ?? "decision");

/** Who made the decision: the owner on the card, or the agent from their words. */
export const OwnerTodoDecidedViaSchema = z
  .enum(["owner", "agent"])
  .nullable()
  .optional()
  .catch(null)
  .transform((v) => v ?? null);

export const OwnerTodoSchema = z.object({
  id: z.string(),
  chat_session_id: z.string().default(""),
  title: z.string().default(""),
  why: z.string().default(""),
  options: z
    .array(OwnerTodoOptionSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
  recommendation: z.string().default(""),
  not_covered: z.string().default(""),
  scope: z.string().default(""),
  issue_id: nullableString,
  issue_identifier: nullableString,
  /**
   * From a server with place_numbers, an open card's place among the chat's
   * open cards, oldest first, from 1 (M-746), and 0 for a card that is not
   * open; from an earlier server, the card's stored number, which never
   * changes. The bar numbers cards through ownerTodoNumbers, not this field
   * directly. 0 from a server that sends none.
   */
  number: z.number().int().nonnegative().catch(0).default(0),
  kind: OwnerTodoKindSchema,
  /** The commit an approval card is for. */
  head: nullableString,
  revision: z.number().int().default(1),
  status: OwnerTodoStatusSchema,
  chosen_key: nullableString,
  decided_at: nullableString,
  decided_via: OwnerTodoDecidedViaSchema,
  /** The owner's words the agent recorded the choice from. */
  owner_words: nullableString,
  /**
   * What the owner wrote on the to-do bar with their choice (M-795): a note
   * to the option, or, when chosen_key is OWNER_TODO_OTHER_KEY, their own
   * answer. null when they wrote nothing, and from a server without notes.
   */
  owner_note: nullableString,
  acked_at: nullableString,
  withdrawn_reason: nullableString,
  created_at: z.string().default(""),
  updated_at: z.string().default(""),
  /**
   * Milliseconds left, when the server answered, for the owner to undo the
   * choice they made on the card; 0 once it reached the agent, and for a
   * choice the agent recorded from the owner's words. 0 from a server
   * without undo.
   */
  undo_left_ms: z.number().nonnegative().catch(0).default(0),
  /**
   * Not from the server: when, in this client's clock, the owner can no
   * longer undo the choice. Set from undo_left_ms as each answer carrying the
   * card arrives (stampOwnerTodoUndo), so every card keeps its own deadline
   * however the cached book is patched afterwards.
   */
  undo_until: z.number().catch(0).default(0),
});

export const OwnerTodoBookSchema = z.object({
  enabled: z.boolean().default(false),
  /**
   * The chat runs on the book's rules (owner_todo_all): the bar shows even
   * while empty and numbers the cards. False for a pilot chat with it off,
   * whose bar is as in the pilot.
   */
  book_rules: z.boolean().catch(false).default(false),
  /** False once the chat is archived: the server refuses choices on it. */
  chat_active: z.boolean().default(true),
  /**
   * True from a server that numbers open cards by their place and reads a
   * typed choice against the numbers the owner's bar reported (M-746). From
   * an earlier server it is missing: the bar then keeps each card's stored
   * number, the one that server reads reports against (ownerTodoNumbers).
   */
  place_numbers: z.boolean().optional().catch(undefined),
  todos: z
    .array(OwnerTodoSchema)
    .nullable()
    .optional()
    .transform((v) => v ?? []),
});

const OwnerTodoDecisionSchema = z.object({
  todo: OwnerTodoSchema,
  /**
   * scheduled: the choice reaches the agent once the owner can no longer
   * undo it; skipped / failed: no turn will come by itself to read it; sent:
   * a server without undo sent it at once.
   */
  wake: z.string().default(""),
});

const OwnerTodoUndoSchema = z.object({ todo: OwnerTodoSchema });

export type OwnerTodoOption = z.infer<typeof OwnerTodoOptionSchema>;
export type OwnerTodo = z.infer<typeof OwnerTodoSchema>;
export type OwnerTodoBook = z.infer<typeof OwnerTodoBookSchema>;
export type OwnerTodoDecision = z.infer<typeof OwnerTodoDecisionSchema>;

/** What the bar shows when the book cannot be read: nothing. */
export const EMPTY_OWNER_TODO_BOOK: OwnerTodoBook = { enabled: false, book_rules: false, chat_active: true, todos: [] };

function scoped(wsId: string, init: RequestInit = {}): RequestInit {
  return { ...init, headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId } };
}

/**
 * The card as it arrived at receivedAt, with the deadline of its undo in this
 * client's clock: undo_left_ms counted from its arrival. Not counting from the
 * server's own clock keeps a skewed client clock out of it.
 */
export function stampOwnerTodoUndo(todo: OwnerTodo, receivedAt: number): OwnerTodo {
  return { ...todo, undo_until: todo.undo_left_ms > 0 ? receivedAt + todo.undo_left_ms : 0 };
}

/** The chat's book, with the latest acknowledged and withdrawn items. */
export async function getOwnerTodoBook(wsId: string, chatId: string): Promise<OwnerTodoBook> {
  const raw = await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/todos?all=true`, scoped(wsId));
  const receivedAt = Date.now();
  const book = parseWithFallback(raw, OwnerTodoBookSchema, EMPTY_OWNER_TODO_BOOK, {
    endpoint: "GET /api/router/chats/:id/todos",
  });
  return { ...book, todos: book.todos.map((todo) => stampOwnerTodoUndo(todo, receivedAt)) };
}

/** What the owner decides on a card: the option, the revision they saw, and what they wrote with it. */
export type OwnerTodoDecideInput = { todoId: string; optionKey: string; revision: number; note?: string };

/**
 * The owner's choice on the revision of the card they saw, with what they
 * wrote along with it (M-795): a note to the option, or, with
 * OWNER_TODO_OTHER_KEY, their own answer. The words go as written, spaces and
 * line breaks included; blank words are not sent.
 */
export async function decideOwnerTodo(wsId: string, chatId: string, input: OwnerTodoDecideInput): Promise<OwnerTodoDecision> {
  const note = input.note?.trim() ? input.note : "";
  const raw = await api.request(
    `/api/router/chats/${encodeURIComponent(chatId)}/todos/${encodeURIComponent(input.todoId)}/decide`,
    scoped(wsId, {
      method: "POST",
      body: JSON.stringify(
        note
          ? { option_key: input.optionKey, revision: input.revision, note }
          : { option_key: input.optionKey, revision: input.revision },
      ),
    }),
  );
  const receivedAt = Date.now();
  const parsed = OwnerTodoDecisionSchema.safeParse(raw);
  if (!parsed.success) throw new Error("POST /api/router/chats/:id/todos/:id/decide: unexpected response");
  return { ...parsed.data, todo: stampOwnerTodoUndo(parsed.data.todo, receivedAt) };
}

/**
 * Takes back the owner's choice on the card while it can still be undone.
 * decidedAt names the choice (the card's decided_at as shown): the server
 * refuses the undo when the card holds another one by now.
 */
export async function undoOwnerTodo(
  wsId: string,
  chatId: string,
  input: { todoId: string; decidedAt: string },
): Promise<OwnerTodo> {
  const raw = await api.request(
    `/api/router/chats/${encodeURIComponent(chatId)}/todos/${encodeURIComponent(input.todoId)}/undo`,
    scoped(wsId, { method: "POST", body: JSON.stringify({ decided_at: input.decidedAt }) }),
  );
  const receivedAt = Date.now();
  const parsed = OwnerTodoUndoSchema.safeParse(raw);
  if (!parsed.success) throw new Error("POST /api/router/chats/:id/todos/:id/undo: unexpected response");
  return stampOwnerTodoUndo(parsed.data.todo, receivedAt);
}

export { ownerTodoKey };

export function ownerTodoBookOptions(wsId: string, chatId: string) {
  return queryOptions({
    queryKey: ownerTodoKey(wsId, chatId),
    queryFn: () => getOwnerTodoBook(wsId, chatId),
    staleTime: Infinity,
    refetchOnMount: "always",
    enabled: Boolean(chatId),
  });
}

/** Whether a chat:owner_todo payload concerns chatId. */
export function isOwnerTodoFor(payload: unknown, chatId: string): boolean {
  return (
    typeof payload === "object" &&
    payload !== null &&
    (payload as { chat_session_id?: unknown }).chat_session_id === chatId
  );
}

/** Whether a chat:session_updated payload archives or restores chatId. */
export function isChatStatusChangeFor(payload: unknown, chatId: string): boolean {
  return isOwnerTodoFor(payload, chatId) && typeof (payload as { status?: unknown }).status === "string";
}

/** The open items, then the decisions the agent has not acknowledged. */
export function splitOwnerTodos(todos: OwnerTodo[]): { open: OwnerTodo[]; decided: OwnerTodo[]; closed: OwnerTodo[] } {
  return {
    open: todos.filter((t) => t.status === "open"),
    decided: todos.filter((t) => t.status === "decided"),
    closed: todos.filter((t) => t.status === "acked" || t.status === "withdrawn"),
  };
}

/**
 * When the owner can no longer undo the choice on a decided card, in this
 * client's clock (undo_until, stamped when the card arrived). 0 when the card
 * cannot be undone.
 */
export function ownerTodoUndoDeadline(todo: OwnerTodo): number {
  if (todo.status !== "decided" || todo.decided_via === "agent" || !todo.decided_at || todo.undo_left_ms <= 0) return 0;
  return todo.undo_until;
}

/** Words that may open a recommendation before the option it names ("推荐 A：…", "Recommend B"). */
const RECOMMENDATION_LEAD = /^(?:我们|我)?(?:推荐|建议|recommended|recommend|suggested|suggest)?\s*(?:选择|选|option)?\s*[:：]?\s*/i;

/**
 * The option a card's recommendation names, when it opens with one ("A: the
 * checks are green", "推荐 B：先等复审"): the longest option key the text
 * starts with, case as written, followed by anything but a letter or digit.
 * null when it names none, so no option is marked.
 */
export function recommendedOptionKey(todo: Pick<OwnerTodo, "recommendation" | "options">): string | null {
  const text = todo.recommendation.trim().replace(RECOMMENDATION_LEAD, "");
  let best: string | null = null;
  for (const { key } of todo.options) {
    if (!key || !text.startsWith(key)) continue;
    const next = text.slice(key.length, key.length + 1);
    if (next && /[\p{L}\p{N}]/u.test(next)) continue;
    if (!best || key.length > best.length) best = key;
  }
  return best;
}

/**
 * Reads the book again. A first read still in flight may have started before
 * the change: cancel it first, so the read afterwards has the change.
 */
export async function refreshOwnerTodoBook(qc: QueryClient, wsId: string, chatId: string) {
  const queryKey = ownerTodoKey(wsId, chatId);
  await qc.cancelQueries({ queryKey }, { revert: false, silent: true });
  await qc.invalidateQueries({ queryKey });
}

export function useOwnerTodoBook(wsId: string, chatId: string, { enabled }: { enabled: boolean }) {
  const qc = useQueryClient();
  const { subscribe, onReconnect } = useWS();
  const on = enabled && Boolean(chatId);
  const query = useQuery({ ...ownerTodoBookOptions(wsId, chatId), enabled: on });

  useEffect(() => {
    if (!on) return;
    const unsubs = [
      subscribe("chat:owner_todo", (payload) => {
        if (isOwnerTodoFor(payload, chatId)) void refreshOwnerTodoBook(qc, wsId, chatId);
      }),
      subscribe("chat:session_updated", (payload) => {
        if (isChatStatusChangeFor(payload, chatId)) void refreshOwnerTodoBook(qc, wsId, chatId);
      }),
      onReconnect(() => {
        void refreshOwnerTodoBook(qc, wsId, chatId);
      }),
    ];
    return () => unsubs.forEach((unsub) => unsub());
  }, [on, wsId, chatId, qc, subscribe, onReconnect]);

  return query;
}

/**
 * Reads what the to-do books hold now, for the chat and every other Super
 * Agent chat of the member's in the workspace. onRead gets the to-dos of each
 * book: a cached one at once, then the server's as it arrives. The chat's own
 * cached book is live and not read again. A book that cannot be read is left
 * out.
 */
export function useReadOwnerTodoBooks(wsId: string) {
  const qc = useQueryClient();
  return useCallback(
    (chatId: string, onRead: (todos: OwnerTodo[]) => void) => {
      const chats = qc.getQueryData(routerChatsOptions(wsId).queryKey) ?? [];
      for (const id of new Set([chatId, ...chats.map((c) => c.chat_session_id)])) {
        const options = ownerTodoBookOptions(wsId, id);
        const cached = qc.getQueryData(options.queryKey);
        if (cached) onRead(cached.todos);
        if (cached && id === chatId) continue;
        void qc.fetchQuery({ ...options, staleTime: 0 }).then(
          (book) => onRead(book.todos),
          () => {},
        );
      }
    },
    [qc, wsId],
  );
}

/**
 * Records the owner's choice. The decided item replaces the cached one; the
 * book is read again either way, so a refused choice (the card changed, or
 * was decided meanwhile) shows the current card. Callers attach their
 * feedback to the returned promise.
 */
export function useDecideOwnerTodo(wsId: string, chatId: string) {
  const qc = useQueryClient();
  return useMutation<OwnerTodoDecision, Error, OwnerTodoDecideInput>({
    mutationFn: (input) => decideOwnerTodo(wsId, chatId, input),
    onSuccess: (res) => {
      qc.setQueryData<OwnerTodoBook>(ownerTodoKey(wsId, chatId), (book) =>
        book ? { ...book, todos: book.todos.map((t) => (t.id === res.todo.id ? res.todo : t)) } : book,
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ownerTodoKey(wsId, chatId) });
      // The chat's badge counts its open cards (M-733); chat:owner_todo
      // refreshes it too, this covers a socket that is down.
      void qc.invalidateQueries({ queryKey: chatKeys.sessions(wsId) });
    },
  });
}

/**
 * Takes back the owner's choice. The card, open again, replaces the cached
 * one; the book is read again either way, so a refused undo (the choice
 * already reached the agent) shows where the card stands. Callers attach
 * their feedback to the returned promise.
 */
export function useUndoOwnerTodo(wsId: string, chatId: string) {
  const qc = useQueryClient();
  return useMutation<OwnerTodo, Error, { todoId: string; decidedAt: string }>({
    mutationFn: (input) => undoOwnerTodo(wsId, chatId, input),
    onSuccess: (todo) => {
      qc.setQueryData<OwnerTodoBook>(ownerTodoKey(wsId, chatId), (book) =>
        book ? { ...book, todos: book.todos.map((t) => (t.id === todo.id ? todo : t)) } : book,
      );
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: ownerTodoKey(wsId, chatId) });
      void qc.invalidateQueries({ queryKey: chatKeys.sessions(wsId) });
    },
  });
}
