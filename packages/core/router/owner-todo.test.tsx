/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards and recorded choices (M-714).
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
  ownerTodoKey,
  splitOwnerTodos,
  useDecideOwnerTodo,
  useOwnerTodoBook,
  type OwnerTodo,
  type OwnerTodoBook,
} from "./owner-todo";
import { captureOwnerTodoView, ownerTodoViewOf } from "./owner-todo-view";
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
    acked_at: null,
    withdrawn_reason: null,
    created_at: "",
    updated_at: "",
    ...over,
  };
}

let calls: { method: string; url: string; body?: string }[] = [];
let answer: (method: string) => { status?: number; body: unknown } = () => ({ body: { enabled: true, todos: [todo()] } });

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
      const { status = 200, body } = answer(method);
      return Response.json(body, { status });
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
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
    expect(got.book_rules).toBe(false);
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

describe("owner to-do view", () => {
  const book = (over: Partial<OwnerTodoBook> = {}): OwnerTodoBook => ({
    enabled: true,
    book_rules: true,
    chat_active: true,
    todos: [todo({ revision: 2 }), todo({ id: "t2", status: "decided", chosen_key: "A" })],
    ...over,
  });

  it("keys the book like the rest of the Router caches", () => {
    expect(ownerTodoKey("ws", "chat-1")).toEqual([...routerKeys.all("ws"), "owner-todos", "chat-1"]);
  });

  it("reads the open cards the bar shows, and nothing off the book's rules", () => {
    expect(ownerTodoViewOf(book())).toEqual([{ id: "t1", revision: 2, keys: ["A", "B"] }]);
    expect(ownerTodoViewOf(book({ book_rules: false }))).toBeNull();
    expect(ownerTodoViewOf(book({ chat_active: false }))).toBeNull();
    expect(ownerTodoViewOf(book({ enabled: false }))).toBeNull();
    expect(ownerTodoViewOf(undefined)).toBeNull();
  });

  it("reports the bar as it was when the send started, with the sent message's id", async () => {
    const { qc } = setup();
    qc.setQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"), book());
    const report = captureOwnerTodoView(qc, "ws", "chat-1");
    qc.setQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"), book({ todos: [todo({ revision: 3 })] }));
    report("m-1");
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(1));
    const post = calls.find((c) => c.method === "POST")!;
    expect(post.url).toBe("https://api.example.test/api/router/chats/chat-1/todos/view");
    expect(JSON.parse(post.body!)).toEqual({ message_id: "m-1", cards: [{ id: "t1", revision: 2, keys: ["A", "B"] }] });
  });

  it("reports nothing before the bar loaded, and a failed report fails nothing", async () => {
    const { qc } = setup();
    captureOwnerTodoView(qc, "ws", "chat-1")("m-1");
    qc.setQueryData<OwnerTodoBook>(ownerTodoKey("ws", "chat-1"), book());
    answer = () => ({ status: 500, body: { error: "boom" } });
    expect(() => captureOwnerTodoView(qc, "ws", "chat-1")("m-2")).not.toThrow();
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(1));
    expect(JSON.parse(calls.find((c) => c.method === "POST")!.body!).message_id).toBe("m-2");
  });
});
