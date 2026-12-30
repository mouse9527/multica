/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards and recorded choices (M-714); typed choices on every card, approvals included, with no second confirmation (M-732); undoing a choice (M-741); open cards numbered by their place, read against every bar seen while writing (M-746); the owner's own words with a choice (M-795).
import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import {
  decideOwnerTodo,
  getOwnerTodoBook,
  isChatStatusChangeFor,
  isOwnerTodoFor,
  OWNER_TODO_OTHER_KEY,
  ownerTodoKey,
  ownerTodoUndoDeadline,
  recommendedOptionKey,
  splitOwnerTodos,
  stampOwnerTodoUndo,
  undoOwnerTodo,
  useDecideOwnerTodo,
  useOwnerTodoBook,
  useUndoOwnerTodo,
  type OwnerTodo,
  type OwnerTodoBook,
} from "./owner-todo";
import {
  OwnerTodoDraftTracker,
  ownerTodoNumbers,
  ownerTodoPlaces,
  ownerTodoReportOf,
  ownerTodoViewOf,
  reportOwnerTodoView,
  useOwnerTodoSend,
  OWNER_TODO_REPORT_MAX_CONTENT,
} from "./owner-todo-view";
import { createChatStore, registerChatStore, useChatStore } from "../chat";
import { defaultStorage } from "../platform/storage";
import { routerKeys } from "./queries";

const ws = vi.hoisted(() => {
  const handlers = new Map<string, Set<(payload: unknown) => void>>();
  const reconnects = new Set<() => void>();
  return {
    handlers,
    reconnects,
    value: {
      subscribe: (event: string, handler: (payload: unknown) => void) => {
        const set = handlers.get(event) ?? new Set();
        set.add(handler);
        handlers.set(event, set);
        return () => {
          set.delete(handler);
        };
      },
      onReconnect: (cb: () => void) => {
        reconnects.add(cb);
        return () => {
          reconnects.delete(cb);
        };
      },
    },
  };
});

vi.mock("../realtime/provider", () => ({
  useWS: () => ws.value,
}));

function emit(event: string, payload: unknown) {
  act(() => {
    ws.handlers.get(event)?.forEach((h) => h(payload));
  });
}

function todo(over: Partial<OwnerTodo> = {}): OwnerTodo {
  return {
    id: "t1",
    chat_session_id: "chat-1",
    title: "Merge?",
    why: "",
    options: [
      { key: "A", label: "Yes", consequence: "" },
      { key: "B", label: "No", consequence: "" },
    ],
    recommendation: "",
    not_covered: "",
    scope: "",
    issue_id: null,
    issue_identifier: null,
    number: 1,
    kind: "decision",
    head: null,
    revision: 1,
    status: "open",
    chosen_key: null,
    decided_at: null,
    decided_via: null,
    owner_words: null,
    owner_note: null,
    acked_at: null,
    withdrawn_reason: null,
    created_at: "",
    updated_at: "",
    undo_left_ms: 0,
    undo_until: 0,
    ...over,
  };
}

let calls: { method: string; url: string; body?: string }[] = [];
let answer: (method: string, url: string) => { status?: number; body: unknown } = () => ({ body: { enabled: true, todos: [todo()] } });

beforeEach(() => {
  setApiInstance(new ApiClient("https://api.example.test"));
  calls = [];
  answer = () => ({ body: { enabled: true, todos: [todo()] } });
  ws.handlers.clear();
  ws.reconnects.clear();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      calls.push({ method, url, body: typeof init.body === "string" ? init.body : undefined });
      const { status = 200, body } = answer(method, url);
      return Response.json(body, { status });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("owner to-do reads", () => {
  it("reads the chat's book with defaults for missing fields", async () => {
    answer = () => ({ body: { enabled: true, todos: [{ id: "t1", status: "open", options: [{ key: "A" }] }] } });
    const got = await getOwnerTodoBook("ws", "chat-1");
    expect(calls).toEqual([{ method: "GET", url: "https://api.example.test/api/router/chats/chat-1/todos?all=true" }]);
    expect(got.enabled).toBe(true);
    expect(got.chat_active).toBe(true);
    expect(got.todos[0]).toMatchObject({ id: "t1", title: "", revision: 1, issue_id: null, chosen_key: null });
    expect(got.todos[0]!.options).toEqual([{ key: "A", label: "", consequence: "" }]);
    // A server from before approval cards sends none of their fields.
    expect(got.todos[0]).toMatchObject({ kind: "decision", head: null, decided_via: null, owner_words: null, number: 0 });
    // Nor does one from before undo.
    expect(got.todos[0]!.undo_left_ms).toBe(0);
    expect(got.book_rules).toBe(false);
    // Nor does one from before ordinal numbers (M-746).
    expect(got.place_numbers).toBeUndefined();
  });

  it("reads whether the server numbers open cards by their place, anything but true as no", async () => {
    answer = () => ({ body: { enabled: true, book_rules: true, place_numbers: true, todos: [] } });
    expect((await getOwnerTodoBook("ws", "chat-1")).place_numbers).toBe(true);
    answer = () => ({ body: { enabled: true, book_rules: true, place_numbers: "yes", todos: [] } });
    const got = await getOwnerTodoBook("ws", "chat-1");
    expect(got.enabled).toBe(true);
    expect(got.place_numbers).toBeUndefined();
  });

  it("reads the card numbers and whether the chat runs on the book's rules", async () => {
    answer = () => ({
      body: {
        enabled: true,
        book_rules: true,
        todos: [
          { id: "t1", status: "open", number: 3 },
          { id: "t2", status: "open", number: "x" },
        ],
      },
    });
    const got = await getOwnerTodoBook("ws", "chat-1");
    expect(got.book_rules).toBe(true);
    expect(got.todos.map((t) => t.number)).toEqual([3, 0]);
  });

  it("reads an approval card and a choice the agent recorded", async () => {
    answer = () => ({
      body: {
        enabled: true,
        todos: [
          { id: "t1", status: "open", kind: "merge", head: "0123abcd" },
          { id: "t2", status: "decided", chosen_key: "B", decided_via: "agent", owner_words: "选 B" },
        ],
      },
    });
    const got = await getOwnerTodoBook("ws", "chat-1");
    expect(got.todos[0]).toMatchObject({ kind: "merge", head: "0123abcd" });
    expect(got.todos[1]).toMatchObject({ kind: "decision", decided_via: "agent", owner_words: "选 B" });
  });

  it("reads an unknown kind as a plain decision and an unknown source as none", async () => {
    answer = () => ({ body: { enabled: true, todos: [{ id: "t1", status: "decided", kind: "release", decided_via: "robot" }] } });
    const got = await getOwnerTodoBook("ws", "chat-1");
    expect(got.todos[0]).toMatchObject({ kind: "decision", decided_via: null });
  });

  it("reads a malformed answer as an empty, disabled book", async () => {
    answer = () => ({ body: { enabled: "yes", todos: "nope" } });
    expect(await getOwnerTodoBook("ws", "chat-1")).toEqual({ enabled: false, book_rules: false, chat_active: true, todos: [] });
  });

  it("reads whether the chat still takes choices", async () => {
    answer = () => ({ body: { enabled: true, chat_active: false, todos: [todo()] } });
    expect((await getOwnerTodoBook("ws", "chat-1")).chat_active).toBe(false);
  });

  it("reads an unknown status as closed, so it is never offered for a choice", async () => {
    answer = () => ({ body: { enabled: true, todos: [{ id: "t1", status: "archived_later" }] } });
    const got = await getOwnerTodoBook("ws", "chat-1");
    expect(got.todos[0]!.status).toBe("withdrawn");
    expect(splitOwnerTodos(got.todos).open).toEqual([]);
  });

  it("posts the choice with the revision seen, and fails on a malformed answer", async () => {
    answer = () => ({ body: { todo: todo({ status: "decided", chosen_key: "B" }), wake: "sent" } });
    const res = await decideOwnerTodo("ws", "chat-1", { todoId: "t1", optionKey: "B", revision: 3 });
    expect(res.wake).toBe("sent");
    expect(calls.at(-1)).toEqual({
      method: "POST",
      url: "https://api.example.test/api/router/chats/chat-1/todos/t1/decide",
      body: JSON.stringify({ option_key: "B", revision: 3 }),
    });
    answer = () => ({ body: { todo: "nope" } });
    await expect(decideOwnerTodo("ws", "chat-1", { todoId: "t1", optionKey: "B", revision: 3 })).rejects.toThrow(
      /unexpected response/,
    );
  });

  // M-795: what the owner wrote goes with the choice as written, spaces and
  // line breaks included; "other" is a choice like any, its words the
  // answer. The card reads them back.
  it("posts what the owner wrote with the choice, as written, and reads it back on the card", async () => {
    const words = "    replicas: 2\n";
    answer = () => ({ body: { todo: todo({ status: "decided", chosen_key: OWNER_TODO_OTHER_KEY, owner_note: words }), wake: "scheduled" } });
    const res = await decideOwnerTodo("ws", "chat-1", { todoId: "t1", optionKey: OWNER_TODO_OTHER_KEY, revision: 3, note: words });
    expect(calls.at(-1)?.body).toBe(JSON.stringify({ option_key: OWNER_TODO_OTHER_KEY, revision: 3, note: words }));
    expect(res.todo).toMatchObject({ chosen_key: OWNER_TODO_OTHER_KEY, owner_note: words });
    await decideOwnerTodo("ws", "chat-1", { todoId: "t1", optionKey: "A", revision: 3, note: "   " });
    expect(calls.at(-1)?.body).toBe(JSON.stringify({ option_key: "A", revision: 3 }));
    // A server without notes sends none: the card reads null.
    answer = () => ({ body: { enabled: true, todos: [{ id: "t1", status: "decided", chosen_key: "A" }] } });
    expect((await getOwnerTodoBook("ws", "chat-1")).todos[0]!.owner_note).toBeNull();
  });

  it("reads how long a choice can still be undone and dates it on arrival; an unreadable value as none", async () => {
    vi.spyOn(Date, "now").mockReturnValue(50_000);
    answer = () => ({
      body: {
        todo: { ...todo({ status: "decided", chosen_key: "B", decided_via: "owner" }), undo_left_ms: 9400, undo_until: 1 },
        wake: "scheduled",
      },
    });
    const res = await decideOwnerTodo("ws", "chat-1", { todoId: "t1", optionKey: "B", revision: 1 });
    expect(res).toMatchObject({ wake: "scheduled", todo: { undo_left_ms: 9400, undo_until: 59_400 } });
    answer = () => ({
      body: {
        enabled: true,
        todos: [
          { id: "t1", status: "decided", undo_left_ms: "soon" },
          { id: "t2", status: "decided", undo_left_ms: 3000 },
        ],
      },
    });
    const book = await getOwnerTodoBook("ws", "chat-1");
    expect(book.todos.map((t) => [t.undo_left_ms, t.undo_until])).toEqual([
      [0, 0],
      [3000, 53_000],
    ]);
  });

  it("posts an undo naming the choice and reads the card back, failing on a malformed answer", async () => {
    answer = () => ({ body: { todo: todo() } });
    const got = await undoOwnerTodo("ws", "chat-1", { todoId: "t1", decidedAt: "2026-12-10T06:50:43.123456Z" });
    expect(got.status).toBe("open");
    expect(calls.at(-1)).toEqual({
      method: "POST",
      url: "https://api.example.test/api/router/chats/chat-1/todos/t1/undo",
      body: JSON.stringify({ decided_at: "2026-12-10T06:50:43.123456Z" }),
    });
    answer = () => ({ body: { nope: true } });
    await expect(undoOwnerTodo("ws", "chat-1", { todoId: "t1", decidedAt: "x" })).rejects.toThrow(/unexpected response/);
  });
});

describe("helpers", () => {
  it("matches announcements to their chat only", () => {
    expect(isOwnerTodoFor({ chat_session_id: "chat-1" }, "chat-1")).toBe(true);
    expect(isOwnerTodoFor({ chat_session_id: "chat-2" }, "chat-1")).toBe(false);
    expect(isOwnerTodoFor(null, "chat-1")).toBe(false);
  });

  it("matches archive and restore of the chat, not renames or other chats", () => {
    expect(isChatStatusChangeFor({ chat_session_id: "chat-1", status: "archived" }, "chat-1")).toBe(true);
    expect(isChatStatusChangeFor({ chat_session_id: "chat-1", status: "active" }, "chat-1")).toBe(true);
    expect(isChatStatusChangeFor({ chat_session_id: "chat-1", title: "Renamed" }, "chat-1")).toBe(false);
    expect(isChatStatusChangeFor({ chat_session_id: "chat-2", status: "archived" }, "chat-1")).toBe(false);
  });

  it("splits the book into open, decided and closed items", () => {
    const parts = splitOwnerTodos([
      todo({ id: "o" }),
      todo({ id: "d", status: "decided" }),
      todo({ id: "a", status: "acked" }),
      todo({ id: "w", status: "withdrawn" }),
    ]);
    expect(parts.open.map((t) => t.id)).toEqual(["o"]);
    expect(parts.decided.map((t) => t.id)).toEqual(["d"]);
    expect(parts.closed.map((t) => t.id)).toEqual(["a", "w"]);
  });

  it("counts the undo window from when the card arrived, only for a choice made on the card", () => {
    const decided = stampOwnerTodoUndo(
      todo({ status: "decided", chosen_key: "A", decided_via: "owner", decided_at: "2026-12-10T06:50:43Z", undo_left_ms: 8000 }),
      1_000,
    );
    expect(decided.undo_until).toBe(9_000);
    expect(ownerTodoUndoDeadline(decided)).toBe(9_000);
    expect(stampOwnerTodoUndo({ ...decided, undo_left_ms: 0 }, 1_000).undo_until).toBe(0);
    expect(ownerTodoUndoDeadline({ ...decided, undo_left_ms: 0 })).toBe(0);
    expect(ownerTodoUndoDeadline({ ...decided, decided_via: "agent" })).toBe(0);
    expect(ownerTodoUndoDeadline({ ...decided, decided_at: null })).toBe(0);
    expect(ownerTodoUndoDeadline({ ...decided, status: "acked" })).toBe(0);
    expect(ownerTodoUndoDeadline(stampOwnerTodoUndo(todo({ undo_left_ms: 8000 }), 1_000))).toBe(0);
  });

  it("finds the option a recommendation opens with", () => {
    const options = [
      { key: "A", label: "Merge", consequence: "" },
      { key: "B", label: "Wait", consequence: "" },
      { key: "B2", label: "Wait a week", consequence: "" },
    ];
    const rec = (recommendation: string) => recommendedOptionKey({ recommendation, options });
    expect(rec("A: the checks are green")).toBe("A");
    expect(rec("推荐 B：先等复审")).toBe("B");
    expect(rec("推荐选 A")).toBe("A");
    expect(rec("我们建议 B2，因为…")).toBe("B2");
    expect(rec("Recommend B, the release can wait")).toBe("B");
    expect(rec("A（推荐）")).toBe("A");
    // Not an option key on its own, or no option at all.
    expect(rec("Approve it")).toBeNull();
    expect(rec("a reason to wait")).toBeNull();
    expect(rec("Merge after the review")).toBeNull();
    expect(rec("")).toBeNull();
  });
});

function setup() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  return { qc, wrapper };
}

const reads = () => calls.filter((c) => c.method === "GET").length;

describe("useOwnerTodoBook", () => {
  it("reads again on its chat's announcement and on reconnect, not on another chat's", async () => {
    const { wrapper } = setup();
    const { result } = renderHook(() => useOwnerTodoBook("ws", "chat-1", { enabled: true }), { wrapper });
    await waitFor(() => expect(result.current.data?.todos).toHaveLength(1));
    expect(reads()).toBe(1);

    emit("chat:owner_todo", { chat_session_id: "chat-2", todo_id: "x", action: "added" });
    emit("chat:owner_todo", { chat_session_id: "chat-1", todo_id: "t2", action: "added" });
    await waitFor(() => expect(reads()).toBe(2));

    act(() => ws.reconnects.forEach((cb) => cb()));
    await waitFor(() => expect(reads()).toBe(3));
  });

  it("reads again when the chat is archived elsewhere, so the cards stop offering choices", async () => {
    const { wrapper } = setup();
    const { result } = renderHook(() => useOwnerTodoBook("ws", "chat-1", { enabled: true }), { wrapper });
    await waitFor(() => expect(result.current.data?.chat_active).toBe(true));
    answer = () => ({ body: { enabled: true, chat_active: false, todos: [todo()] } });

    emit("chat:session_updated", { chat_session_id: "chat-1", title: "Renamed" });
    emit("chat:session_updated", { chat_session_id: "chat-2", status: "archived" });
    await Promise.resolve();
    expect(reads()).toBe(1);

    emit("chat:session_updated", { chat_session_id: "chat-1", status: "archived" });
    await waitFor(() => expect(result.current.data?.chat_active).toBe(false));
    expect(reads()).toBe(2);
  });

  it("reads nothing while off", async () => {
    const { wrapper } = setup();
    renderHook(() => useOwnerTodoBook("ws", "chat-1", { enabled: false }), { wrapper });
    emit("chat:owner_todo", { chat_session_id: "chat-1" });
    await Promise.resolve();
    expect(reads()).toBe(0);
  });
});

describe("useDecideOwnerTodo", () => {
  it("puts the decided item into the cached book and reads the book again", async () => {
    const { qc, wrapper } = setup();
    qc.setQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"), {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [todo()],
    });
    answer = (method) =>
      method === "POST"
        ? { body: { todo: todo({ status: "decided", chosen_key: "A" }), wake: "sent" } }
        : { body: { enabled: true, todos: [todo({ status: "decided", chosen_key: "A" })] } };
    const { result } = renderHook(() => useDecideOwnerTodo("ws", "chat-1"), { wrapper });
    await act(() => result.current.mutateAsync({ todoId: "t1", optionKey: "A", revision: 1 }));
    expect(qc.getQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"))?.todos[0]?.status).toBe("decided");
  });

  it("rejects a refused choice so the caller can say the card changed", async () => {
    const { wrapper } = setup();
    answer = (method) =>
      method === "POST"
        ? { status: 409, body: { error: "the to-do changed since you read it; read it again" } }
        : { body: { enabled: true, todos: [todo({ revision: 2 })] } };
    const { result } = renderHook(() => useDecideOwnerTodo("ws", "chat-1"), { wrapper });
    await expect(
      act(() => result.current.mutateAsync({ todoId: "t1", optionKey: "A", revision: 1 })),
    ).rejects.toMatchObject({ status: 409 });
  });
});

describe("useUndoOwnerTodo", () => {
  it("puts the card, open again, into the cached book", async () => {
    const { qc, wrapper } = setup();
    qc.setQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"), {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [todo({ status: "decided", chosen_key: "A", decided_via: "owner", undo_left_ms: 5000 })],
    });
    answer = (method) => (method === "POST" ? { body: { todo: todo() } } : { body: { enabled: true, todos: [todo()] } });
    const { result } = renderHook(() => useUndoOwnerTodo("ws", "chat-1"), { wrapper });
    await act(() => result.current.mutateAsync({ todoId: "t1", decidedAt: "2026-12-10T06:50:43Z" }));
    expect(qc.getQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"))?.todos[0]?.status).toBe("open");
  });

  it("keeps every other card's undo deadline when it patches one, even if the book cannot be read again", async () => {
    const { qc, wrapper } = setup();
    const choice = (id: string, until: number) =>
      todo({ id, status: "decided", chosen_key: "A", decided_via: "owner", decided_at: "2026-12-10T06:50:43Z", undo_left_ms: 9000, undo_until: until });
    qc.setQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"), {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [choice("a", 11_000), choice("b", 15_000)],
    });
    vi.spyOn(Date, "now").mockReturnValue(16_000);
    answer = (method) => (method === "POST" ? { body: { todo: todo({ id: "b" }) } } : { status: 500, body: { error: "down" } });
    const { result } = renderHook(() => useUndoOwnerTodo("ws", "chat-1"), { wrapper });
    await act(() => result.current.mutateAsync({ todoId: "b", decidedAt: "2026-12-10T06:50:43Z" }));
    const todos = qc.getQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"))!.todos;
    expect(todos.map((t) => [t.id, t.status, ownerTodoUndoDeadline(t)])).toEqual([
      ["a", "decided", 11_000],
      ["b", "open", 0],
    ]);
  });

  it("rejects an undo that came too late", async () => {
    const { wrapper } = setup();
    answer = (method) =>
      method === "POST"
        ? { status: 409, body: { error: "the choice can no longer be undone: it was already handed to the agent" } }
        : { body: { enabled: true, todos: [todo({ status: "decided", chosen_key: "A" })] } };
    const { result } = renderHook(() => useUndoOwnerTodo("ws", "chat-1"), { wrapper });
    await expect(act(() => result.current.mutateAsync({ todoId: "t1", decidedAt: "2026-12-10T06:50:43Z" }))).rejects.toMatchObject({
      status: 409,
    });
  });
});

describe("owner to-do view", () => {
  const book = (over: Partial<OwnerTodoBook> = {}): OwnerTodoBook => ({
    enabled: true,
    book_rules: true,
    place_numbers: true,
    chat_active: true,
    todos: [todo({ revision: 2 }), todo({ id: "t2", status: "decided", chosen_key: "A" })],
    ...over,
  });

  it("keys the book like the rest of the Router caches", () => {
    expect(ownerTodoKey("ws", "chat-1")).toEqual([...routerKeys.all("ws"), "owner-todos", "chat-1"]);
  });

  it("reads the open cards the bar shows, and nothing off the book's rules", () => {
    expect(ownerTodoViewOf(book())).toEqual([{ id: "t1", number: 1, revision: 2, keys: ["A", "B"] }]);
    expect(ownerTodoViewOf(book({ book_rules: false }))).toBeNull();
    expect(ownerTodoViewOf(book({ chat_active: false }))).toBeNull();
    expect(ownerTodoViewOf(book({ enabled: false }))).toBeNull();
    expect(ownerTodoViewOf(undefined)).toBeNull();
  });

  // M-746 review R2: the bar and the report number the open cards from the
  // cache as it is, never from the server's numbers, which a choice or an
  // undo leaves stale on the other cached cards until the book is read again.
  it("numbers open cards by the order they were written, to the microsecond, ignoring the server's numbers", () => {
    const todos = [
      todo({ id: "late", number: 1, created_at: "2026-12-10T08:00:02.12305Z" }),
      todo({ id: "early", number: 1, created_at: "2026-12-10T08:00:02.123Z" }),
      todo({ id: "first", number: 7, created_at: "2026-12-10T08:00:01.9Z" }),
      todo({ id: "done", status: "decided", chosen_key: "A", number: 0, created_at: "2026-12-10T08:00:00Z" }),
    ];
    expect([...ownerTodoPlaces(todos)]).toEqual([
      ["first", 1],
      ["early", 2],
      ["late", 3],
    ]);
    // A decided card the cache patched in, its server number stale on the
    // others: still one number each, no gap.
    expect(ownerTodoViewOf(book({ todos }))).toEqual([
      { id: "first", number: 1, revision: 1, keys: ["A", "B"] },
      { id: "early", number: 2, revision: 1, keys: ["A", "B"] },
      { id: "late", number: 3, revision: 1, keys: ["A", "B"] },
    ]);
  });

  // M-746 review R3: a server from before ordinal numbers (not deployed yet,
  // or rolled back) does not say place_numbers and reads "2B" against each
  // card's stored number, so the bar shows and reports those numbers.
  it("keeps each open card's stored number when the server does not number cards by place", () => {
    const todos = [
      todo({ id: "gone", status: "acked", chosen_key: "A", number: 1, created_at: "2026-12-10T08:00:01Z" }),
      todo({ id: "b", number: 2, created_at: "2026-12-10T08:00:02Z" }),
      todo({ id: "c", number: 3, created_at: "2026-12-10T08:00:03Z" }),
      todo({ id: "unnumbered", number: 0, created_at: "2026-12-10T08:00:04Z" }),
    ];
    const old = book({ place_numbers: undefined, todos });
    expect([...ownerTodoNumbers(old)]).toEqual([
      ["b", 2],
      ["c", 3],
    ]);
    expect(ownerTodoViewOf(old)?.map((c) => [c.id, c.number])).toEqual([
      ["b", 2],
      ["c", 3],
      ["unnumbered", 0],
    ]);
    // The same book from a server that says it numbers by place.
    expect(ownerTodoViewOf(book({ todos }))?.map((c) => [c.id, c.number])).toEqual([
      ["b", 1],
      ["c", 2],
      ["unnumbered", 3],
    ]);
  });

  const card = (id: string, revision: number, keys = ["A", "B"], number = 1) => ({ id, number, revision, keys });

  it("confirms only cards on the bar, unchanged and at the same place, from the draft's start to the send", () => {
    const report = ownerTodoReportOf(
      [card("same", 1), card("moved", 1), card("gone", 1), card("rekeyed", 1), card("shifted", 1, ["A", "B"], 3)],
      [card("same", 1), card("moved", 2), card("rekeyed", 1, ["A", "C"]), card("shifted", 1, ["A", "B"], 2), card("new", 1, ["A", "B"], 3)],
    );
    expect(report).toEqual([
      { ...card("same", 1), confirmed: true },
      // The revision the owner began writing against, not the cache's new one.
      { ...card("moved", 1), confirmed: false },
      { ...card("gone", 1), confirmed: false },
      { ...card("rekeyed", 1), confirmed: false },
      // M-746: a card that moved up on the bar while the owner wrote (one
      // before it closed) keeps the number they began with, unconfirmed.
      { ...card("shifted", 1, ["A", "B"], 3), confirmed: false },
      // A card that turned up while the owner wrote carries no number.
      { ...card("new", 1, ["A", "B"], 0), confirmed: false },
    ]);
    expect(ownerTodoReportOf(null, [card("same", 1)])).toBeNull();
    expect(ownerTodoReportOf([card("same", 1)], null)).toBeNull();
  });

  describe("the draft tracker", () => {
    // The owner inserts text into the empty composer (onEdit, before it lands)
    // and the composer then shows it (onTyped).
    const type = (tracker: OwnerTodoDraftTracker, bar: OwnerTodoBook | undefined, text: string) => {
      tracker.onEdit(bar);
      tracker.onTyped(text);
    };

    it("confirms a card on the bar, unchanged, since the owner began writing", () => {
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      expect(tracker.reportAtSend(book())).toBeNull();
      type(tracker, book(), "1");
      tracker.onDraft("1");
      tracker.onTyped("1A");
      tracker.onDraft("1A");
      expect(tracker.reportAtSend(book())).toEqual([{ id: "t1", number: 1, revision: 2, keys: ["A", "B"], confirmed: true }]);
    });

    it("does not confirm a card that changed while the owner wrote", () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, current, "1");
      tracker.onDraft("1");
      current = book({ todos: [todo({ revision: 3 })] });
      tracker.onDraft("1A");
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", number: 1, revision: 2, keys: ["A", "B"], confirmed: false }]);
      // A new draft begun on the new revision.
      tracker.onDraft("");
      type(tracker, current, "1A");
      tracker.onDraft("1A");
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", number: 1, revision: 3, keys: ["A", "B"], confirmed: true }]);
    });

    // Review R1: the composer writes the store only after a debounce that each
    // keystroke restarts. A card that changes after the first keystroke but
    // before the draft reaches the store was not on the bar when the owner
    // began: the start is the first edit, not the store write.
    it("starts at the owner's first edit, not when the debounced draft reaches the store", () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, current, "3");
      current = book({ todos: [todo({ revision: 3 })] });
      tracker.onTyped("3A");
      tracker.onDraft("3A");
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", number: 1, revision: 2, keys: ["A", "B"], confirmed: false }]);
    });

    // M-746 review R2: A, B and C are 1, 2, 3 when the owner begins; A is
    // chosen, C shows as 2 and the owner types "2B" for C; A is undone and B
    // is 2 again by the send. B looks unchanged at both ends, but the owner's
    // "2" may have meant C: no card that moved in between is confirmed.
    it("does not confirm a card that changed place while the owner wrote, even if it moved back", () => {
      const abc = (decided = false) =>
        book({
          todos: [
            todo({ id: "a", status: decided ? "decided" : "open", created_at: "2026-12-10T08:00:01Z" }),
            todo({ id: "b", created_at: "2026-12-10T08:00:02Z" }),
            todo({ id: "c", created_at: "2026-12-10T08:00:03Z" }),
          ],
        });
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, abc(), "2");
      tracker.onDraft("2");
      tracker.onBar(abc(true));
      tracker.onTyped("2B");
      tracker.onDraft("2B");
      tracker.onBar(abc());
      expect(tracker.reportAtSend(abc())).toEqual([
        { id: "a", number: 1, revision: 1, keys: ["A", "B"], confirmed: false },
        { id: "b", number: 2, revision: 1, keys: ["A", "B"], confirmed: false },
        { id: "c", number: 3, revision: 1, keys: ["A", "B"], confirmed: false },
      ]);
      // The same change between the first keystroke and the draft reaching
      // the store counts too; a new draft begun afterwards starts clean.
      tracker.onDraft("");
      type(tracker, abc(), "2");
      tracker.onBar(abc(true));
      tracker.onBar(abc());
      tracker.onDraft("2");
      expect(tracker.reportAtSend(abc())?.every((c) => !c.confirmed)).toBe(true);
      tracker.onDraft("");
      type(tracker, abc(), "2B");
      tracker.onDraft("2B");
      expect(tracker.reportAtSend(abc())?.every((c) => c.confirmed)).toBe(true);
    });

    // M-746 review R4: a report whose numbers may be places goes where only a
    // server that reads places takes it. Any bar numbered by place from the
    // owner's first insertion to the send counts, the one at the send too.
    it("says the report is by place when any bar since the draft's start was numbered by place", () => {
      const old = book({ place_numbers: undefined });
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, old, "1A");
      tracker.onDraft("1A");
      expect(tracker.byPlaceAtSend(old)).toBe(false);
      expect(tracker.byPlaceAtSend(book())).toBe(true);
      tracker.onBar(book());
      tracker.onBar(old);
      expect(tracker.byPlaceAtSend(old)).toBe(true);
      // A new draft starts over; a place bar between the insertion and the
      // draft reaching the store counts for it.
      tracker.onDraft("");
      type(tracker, old, "1A");
      tracker.onBar(book());
      tracker.onBar(old);
      tracker.onDraft("1A");
      expect(tracker.byPlaceAtSend(old)).toBe(true);
      tracker.onDraft("");
      type(tracker, old, "1A");
      tracker.onDraft("1A");
      expect(tracker.byPlaceAtSend(old)).toBe(false);
    });

    it("keeps a new start made while the store still holds the emptied draft", () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, current, "2B");
      tracker.onDraft("2B");
      current = book({ todos: [todo({ revision: 3 })] });
      // The owner clears the composer and types again before the store
      // catches up with the empty draft.
      type(tracker, current, "1A");
      tracker.onDraft("");
      tracker.onDraft("1A");
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", number: 1, revision: 3, keys: ["A", "B"], confirmed: true }]);
    });

    // Review R2: the start belongs to the text the owner's edit produced. A
    // draft that reaches the store with other text (a queued message put back
    // for editing, voice, an inserted prompt) did not begin at that edit.
    it("reports nothing for a draft that is not the text the owner's edit produced", () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      // A focus key or a click in the empty composer is no edit; then a
      // queued "3A" written under the old card is put back and sent as is.
      current = book({ todos: [todo({ revision: 3 })] });
      tracker.onTyped("");
      tracker.onDraft("3A");
      expect(tracker.reportAtSend(current)).toBeNull();

      // An insertion that left other text in the composer than the draft.
      tracker.onDraft("");
      type(tracker, current, "x");
      tracker.onTyped("");
      tracker.onDraft("3A");
      expect(tracker.reportAtSend(current)).toBeNull();

      // Whitespace and line breaks the composer and the stored draft write
      // differently still match.
      tracker.onDraft("");
      type(tracker, current, "1A 2B");
      tracker.onDraft("1A\n\n2B ");
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", number: 1, revision: 3, keys: ["A", "B"], confirmed: true }]);
    });

    it("reports nothing for a draft begun without an edit, before it was followed, or before the bar loaded", () => {
      const inserted = new OwnerTodoDraftTracker("chat-1", "");
      inserted.onTyped("1A");
      inserted.onDraft("1A");
      expect(inserted.reportAtSend(book())).toBeNull();
      const restored = new OwnerTodoDraftTracker("chat-1", "1A");
      type(restored, book(), "1A ");
      restored.onDraft("1A ");
      expect(restored.reportAtSend(book())).toBeNull();
      const early = new OwnerTodoDraftTracker("chat-1", "");
      type(early, undefined, "1");
      early.onDraft("1");
      expect(early.reportAtSend(book())).toBeNull();
    });

    // The composer clears the draft before it hands the message over, in the
    // same tick; only the send in that tick reads the start it had.
    it("reports the draft the send just cleared, until the end of the tick", async () => {
      const old = book({ place_numbers: undefined });
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, book(), "1A");
      tracker.onDraft("1A");
      tracker.onDraft("");
      expect(tracker.reportAtSend(old)).toEqual([{ id: "t1", number: 1, revision: 2, keys: ["A", "B"], confirmed: true }]);
      expect(tracker.byPlaceAtSend(old)).toBe(true);
      await Promise.resolve();
      expect(tracker.reportAtSend(old)).toBeNull();
      expect(tracker.byPlaceAtSend(old)).toBe(false);

      // A card that changed meanwhile is not confirmed, and text put back in
      // the same tick, with no failed send behind it, has no start.
      type(tracker, book(), "1A");
      tracker.onDraft("1A");
      tracker.onDraft("");
      expect(tracker.reportAtSend(book({ todos: [todo({ revision: 3 })] }))?.[0]?.confirmed).toBe(false);
      tracker.onDraft("1A");
      expect(tracker.reportAtSend(book())).toBeNull();
    });

    // Upstream v0.17.2 clears the composer before the send's outcome is known
    // and puts the text back when it fails, with no edit by the owner.
    describe("a draft cleared for a send under way", () => {
      const sendOff = (tracker: OwnerTodoDraftTracker, bar: OwnerTodoBook, text = "1A") => {
        type(tracker, bar, text);
        tracker.onDraft(text);
        tracker.onDraft("");
        const held = tracker.hold();
        if (!held) throw new Error("no draft held");
        return held;
      };
      const confirmed = (tracker: OwnerTodoDraftTracker, bar: OwnerTodoBook) =>
        tracker.reportAtSend(bar)?.map((c) => c.confirmed) ?? null;

      it("keeps its start when the send fails and the same text is put back", async () => {
        const tracker = new OwnerTodoDraftTracker("chat-1", "");
        const first = sendOff(tracker, book());
        await Promise.resolve();
        tracker.settle(first, false);
        tracker.onDraft("1A");
        expect(confirmed(tracker, book())).toEqual([true]);
        // And again when the retry fails too.
        tracker.onDraft("");
        const second = tracker.hold();
        await Promise.resolve();
        tracker.settle(second!, false);
        tracker.onDraft("1A");
        expect(confirmed(tracker, book())).toEqual([true]);
      });

      it("does not confirm a card that changed during or after the failed send, even if it changed back", async () => {
        const changed = book({ todos: [todo({ revision: 3 })] });
        const during = new OwnerTodoDraftTracker("chat-1", "");
        const held = sendOff(during, book());
        await Promise.resolve();
        during.onBar(changed);
        during.onBar(book());
        during.settle(held, false);
        during.onDraft("1A");
        expect(confirmed(during, book())).toEqual([false]);

        const after = new OwnerTodoDraftTracker("chat-1", "");
        after.settle(sendOff(after, book()), false);
        after.onDraft("1A");
        after.onBar(changed);
        after.onBar(book());
        expect(confirmed(after, book())).toEqual([false]);
      });

      it("counts a bar numbered by place while the send was under way", () => {
        const old = book({ place_numbers: undefined });
        const tracker = new OwnerTodoDraftTracker("chat-1", "");
        const held = sendOff(tracker, old);
        tracker.onBar(book());
        tracker.onBar(old);
        tracker.settle(held, false);
        tracker.onDraft("1A");
        expect(tracker.byPlaceAtSend(old)).toBe(true);
      });

      it("drops its start once the send went through, for other text, or when nothing was put back", async () => {
        const sent = new OwnerTodoDraftTracker("chat-1", "");
        sent.settle(sendOff(sent, book()), true);
        sent.onDraft("1A");
        expect(sent.reportAtSend(book())).toBeNull();

        const other = new OwnerTodoDraftTracker("chat-1", "");
        other.settle(sendOff(other, book()), false);
        other.onDraft("1B");
        expect(other.reportAtSend(book())).toBeNull();

        const late = new OwnerTodoDraftTracker("chat-1", "");
        late.settle(sendOff(late, book()), false);
        await new Promise((resolve) => setTimeout(resolve, 5));
        late.onDraft("1A");
        expect(late.reportAtSend(book())).toBeNull();
      });

      it("leaves a draft the owner began meanwhile with its own start", () => {
        const now = book({ todos: [todo({ revision: 3 })] });
        const tracker = new OwnerTodoDraftTracker("chat-1", "");
        const held = sendOff(tracker, book());
        tracker.onBar(now);
        type(tracker, now, "1A");
        tracker.settle(held, false);
        tracker.onDraft("1A");
        expect(tracker.reportAtSend(now)).toEqual([{ id: "t1", number: 1, revision: 3, keys: ["A", "B"], confirmed: true }]);
      });

      it("keeps the starts of several sends under way apart", () => {
        const now = book({ todos: [todo({ revision: 3 })] });
        const tracker = new OwnerTodoDraftTracker("chat-1", "");
        const first = sendOff(tracker, book());
        tracker.onBar(now);
        const second = sendOff(tracker, now, "1B");
        tracker.settle(first, true);
        tracker.settle(second, false);
        tracker.onDraft("1B");
        expect(tracker.reportAtSend(now)).toEqual([{ id: "t1", number: 1, revision: 3, keys: ["A", "B"], confirmed: true }]);
      });
    });

    it("keeps the draft's start across a failed send, and starts over after a sent one", async () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      type(tracker, current, "1A");
      tracker.onDraft("1A");
      // The send fails: the draft stays, and the card changes before the retry.
      current = book({ todos: [todo({ revision: 3 })] });
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", number: 1, revision: 2, keys: ["A", "B"], confirmed: false }]);
      // The draft clears once a send goes through; the same text put back
      // later has no start of its own.
      tracker.onDraft("");
      await Promise.resolve();
      expect(tracker.reportAtSend(current)).toBeNull();
      tracker.onDraft("1A");
      expect(tracker.reportAtSend(current)).toBeNull();
    });
  });

  // M-732: a typed choice on an approval or on a card changed since it was
  // written is sent and reported like any other; nothing holds it back.
  it("reports every open card on the bar with the send, approvals and changed cards included", async () => {
    registerChatStore(createChatStore({ storage: defaultStorage }));
    const { qc, wrapper } = setup();
    qc.setQueryData(
      ownerTodoKey("ws", "chat-1"),
      book({ todos: [todo({ id: "m", kind: "merge", head: "abc1234", revision: 2 }), todo({ id: "p", number: 3 })] }),
    );
    const { result } = renderHook(() => useOwnerTodoSend("ws", "chat-1"), { wrapper });
    act(() => {
      result.current.markEdit();
      result.current.markTyped("1A");
    });
    act(() => useChatStore.getState().setInputDraft("chat-1", "1A"));
    expect(result.current.report("chat-1")).toEqual({
      cards: [
        { id: "m", number: 1, revision: 2, keys: ["A", "B"], confirmed: true },
        { id: "p", number: 2, revision: 1, keys: ["A", "B"], confirmed: true },
      ],
      byPlace: true,
    });
    expect(result.current.report("chat-2")).toBeNull();
    act(() => useChatStore.getState().clearInputDraft("chat-1"));
    // The send that cleared the draft still reports it; a later one does not.
    expect(result.current.report("chat-1")?.cards.map((c) => c.confirmed)).toEqual([true, true]);
    await Promise.resolve();
    expect(result.current.report("chat-1")).toBeNull();
  });

  // M-746 review R2, through the cache the bar reads: a choice and its undo
  // patch the cached book while the owner writes, and the send's report
  // confirms none of the cards that moved meanwhile.
  it("follows every state of the cached book while the owner writes", () => {
    registerChatStore(createChatStore({ storage: defaultStorage }));
    const { qc, wrapper } = setup();
    const abc = (decided = false) =>
      book({
        todos: [
          todo({ id: "a", status: decided ? "decided" : "open", created_at: "2026-12-10T08:00:01Z" }),
          todo({ id: "b", created_at: "2026-12-10T08:00:02Z" }),
          todo({ id: "c", created_at: "2026-12-10T08:00:03Z" }),
        ],
      });
    qc.setQueryData(ownerTodoKey("ws", "chat-1"), abc());
    const { result } = renderHook(() => useOwnerTodoSend("ws", "chat-1"), { wrapper });
    act(() => {
      result.current.markEdit();
      result.current.markTyped("2B");
    });
    act(() => useChatStore.getState().setInputDraft("chat-1", "2B"));
    act(() => {
      qc.setQueryData(ownerTodoKey("ws", "chat-1"), abc(true));
      qc.setQueryData(ownerTodoKey("ws", "chat-1"), abc());
    });
    expect(result.current.report("chat-1")?.cards.map((c) => [c.id, c.number, c.confirmed])).toEqual([
      ["a", 1, false],
      ["b", 2, false],
      ["c", 3, false],
    ]);
    // Another chat's book changing does not touch this draft.
    act(() => useChatStore.getState().clearInputDraft("chat-1"));
    act(() => {
      result.current.markEdit();
      result.current.markTyped("2B");
    });
    act(() => useChatStore.getState().setInputDraft("chat-1", "2B"));
    act(() => {
      qc.setQueryData(ownerTodoKey("ws", "chat-2"), abc(true));
    });
    expect(result.current.report("chat-1")?.cards.every((c) => c.confirmed)).toBe(true);
    act(() => useChatStore.getState().clearInputDraft("chat-1"));
  });

  // M-746 review R3: the server is rolled back (or deployed) while the owner
  // writes. The reconnect reads the book again under the other numbering, so
  // the numbers the owner was reading may no longer be the ones the server
  // reads "2B" against: the send confirms none of the renumbered cards.
  it("confirms no card renumbered by a server rollback while the owner writes", () => {
    registerChatStore(createChatStore({ storage: defaultStorage }));
    const { qc, wrapper } = setup();
    const todos = [
      todo({ id: "gone", status: "acked", chosen_key: "A", number: 1, created_at: "2026-12-10T08:00:01Z" }),
      todo({ id: "b", number: 2, created_at: "2026-12-10T08:00:02Z" }),
      todo({ id: "c", number: 3, created_at: "2026-12-10T08:00:03Z" }),
    ];
    qc.setQueryData(ownerTodoKey("ws", "chat-1"), book({ todos }));
    const { result } = renderHook(() => useOwnerTodoSend("ws", "chat-1"), { wrapper });
    act(() => {
      result.current.markEdit();
      result.current.markTyped("2B");
    });
    act(() => useChatStore.getState().setInputDraft("chat-1", "2B"));
    act(() => {
      qc.setQueryData(ownerTodoKey("ws", "chat-1"), book({ place_numbers: undefined, todos }));
    });
    expect(result.current.report("chat-1")?.cards.map((c) => [c.id, c.number, c.confirmed])).toEqual([
      ["b", 1, false],
      ["c", 2, false],
    ]);
    // Its numbers were places: only a server that reads places takes it.
    expect(result.current.report("chat-1")?.byPlace).toBe(true);
    // A draft begun on the rolled-back server is read with its numbers.
    act(() => useChatStore.getState().clearInputDraft("chat-1"));
    act(() => {
      result.current.markEdit();
      result.current.markTyped("2B");
    });
    act(() => useChatStore.getState().setInputDraft("chat-1", "2B"));
    expect(result.current.report("chat-1")?.cards.map((c) => [c.id, c.number, c.confirmed])).toEqual([
      ["b", 2, true],
      ["c", 3, true],
    ]);
    expect(result.current.report("chat-1")?.byPlace).toBe(false);
    act(() => useChatStore.getState().clearInputDraft("chat-1"));
  });

  it("reports before the send under a fresh submission id, and never fails it", async () => {
    const cards = [{ ...card("t1", 2), confirmed: true }];
    const report = { cards, byPlace: false };
    const first = await reportOwnerTodoView("ws", "chat-1", "1A", report);
    const second = await reportOwnerTodoView("ws", "chat-1", "1A", report);
    expect(first).toMatch(/^[0-9a-f-]{36}$/);
    expect(second).not.toBe(first);
    const posts = calls.filter((c) => c.method === "POST");
    expect(posts[0]!.url).toBe("https://api.example.test/api/router/chats/chat-1/todos/view");
    expect(JSON.parse(posts[0]!.body!)).toEqual({ submission_id: first, content: "1A", cards });

    expect(await reportOwnerTodoView("ws", "chat-1", "1A", null)).toBeNull();
    expect(await reportOwnerTodoView("ws", "chat-1", "1A", { cards: [], byPlace: false })).toBeNull();
    expect(await reportOwnerTodoView("ws", "chat-1", "x".repeat(OWNER_TODO_REPORT_MAX_CONTENT + 1), report)).toBeNull();
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(2);

    // A failed report: the message goes without a submission id.
    answer = () => ({ status: 500, body: { error: "boom" } });
    expect(await reportOwnerTodoView("ws", "chat-1", "1B", report)).toBeNull();
  });

  // M-746 review R4: the server was rolled back, but the cache still says
  // place_numbers when the owner sends. The places report goes to a route the
  // earlier server does not have; it refuses it, so no report reaches it to
  // be read against its stored numbers, and the message goes without one.
  it("posts a report by place where only a server that reads places takes it", async () => {
    const cards = [{ ...card("b", 1), confirmed: true }];
    const sub = await reportOwnerTodoView("ws", "chat-1", "1B", { cards, byPlace: true });
    expect(sub).toMatch(/^[0-9a-f-]{36}$/);
    const posts = calls.filter((c) => c.method === "POST");
    expect(posts[0]!.url).toBe("https://api.example.test/api/router/chats/chat-1/todos/view/places");
    expect(JSON.parse(posts[0]!.body!)).toEqual({ submission_id: sub, content: "1B", cards });

    // The rolled-back server has no such route.
    answer = (_method, url) => (url.endsWith("/places") ? { status: 404, body: { error: "not found" } } : { body: {} });
    expect(await reportOwnerTodoView("ws", "chat-1", "1B", { cards, byPlace: true })).toBeNull();
    expect(calls.filter((c) => c.method === "POST").map((c) => c.url.replace("https://api.example.test", ""))).toEqual([
      "/api/router/chats/chat-1/todos/view/places",
      "/api/router/chats/chat-1/todos/view/places",
    ]);
  });

  it("sends a chat message under the submission id", async () => {
    answer = () => ({ body: { message_id: "m-1", task_id: "t-1", created_at: "2026-12-10T00:00:00Z" } });
    await new ApiClient("https://api.example.test").sendChatMessage("chat-1", "1A", undefined, { submissionId: "sub-1" });
    const post = calls.find((c) => c.method === "POST")!;
    expect(JSON.parse(post.body!)).toEqual({ content: "1A", steer: true, submission_id: "sub-1" });
  });
});
