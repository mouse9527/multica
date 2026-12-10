/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, recorded choices and typed approvals the owner confirms (M-714).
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
import {
  OwnerTodoDraftTracker,
  isOwnerTodoApproval,
  ownerTodoReportOf,
  ownerTodoNeedsConfirm,
  ownerTodoTypedConfirms,
  ownerTodoViewOf,
  parseOwnerChoices,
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

  const card = (id: string, revision: number, keys = ["A", "B"]) => ({ id, revision, keys });

  it("confirms only cards on the bar, unchanged, from the draft's start to the send", () => {
    const report = ownerTodoReportOf(
      [card("same", 1), card("moved", 1), card("gone", 1), card("rekeyed", 1)],
      [card("same", 1), card("moved", 2), card("rekeyed", 1, ["A", "C"]), card("new", 1)],
    );
    expect(report).toEqual([
      { ...card("same", 1), confirmed: true },
      // The revision the owner began writing against, not the cache's new one.
      { ...card("moved", 1), confirmed: false },
      { ...card("gone", 1), confirmed: false },
      { ...card("rekeyed", 1), confirmed: false },
      { ...card("new", 1), confirmed: false },
    ]);
    expect(ownerTodoReportOf(null, [card("same", 1)])).toBeNull();
    expect(ownerTodoReportOf([card("same", 1)], null)).toBeNull();
  });

  describe("the draft tracker", () => {
    it("confirms a card on the bar, unchanged, since the owner began writing", () => {
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      expect(tracker.reportAtSend(book())).toBeNull();
      tracker.onDraft("1", () => book());
      tracker.onDraft("1A", () => book());
      expect(tracker.reportAtSend(book())).toEqual([{ id: "t1", revision: 2, keys: ["A", "B"], confirmed: true }]);
    });

    it("does not confirm a card that changed while the owner wrote", () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      tracker.onDraft("1", () => current);
      current = book({ todos: [todo({ revision: 3 })] });
      tracker.onDraft("1A", () => current);
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", revision: 2, keys: ["A", "B"], confirmed: false }]);
      // A new draft begun on the new revision.
      tracker.onDraft("", () => current);
      tracker.onDraft("1A", () => current);
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", revision: 3, keys: ["A", "B"], confirmed: true }]);
    });

    it("reports nothing for a draft begun before it was followed, or before the bar loaded", () => {
      const restored = new OwnerTodoDraftTracker("chat-1", "1A");
      restored.onDraft("1A ", () => book());
      expect(restored.reportAtSend(book())).toBeNull();
      const early = new OwnerTodoDraftTracker("chat-1", "");
      early.onDraft("1", () => undefined);
      expect(early.reportAtSend(book())).toBeNull();
    });

    it("keeps the draft's start across a failed send, and starts over after a sent one", () => {
      let current = book();
      const tracker = new OwnerTodoDraftTracker("chat-1", "");
      tracker.onDraft("1A", () => current);
      // The send fails: the draft stays, and the card changes before the retry.
      current = book({ todos: [todo({ revision: 3 })] });
      expect(tracker.reportAtSend(current)).toEqual([{ id: "t1", revision: 2, keys: ["A", "B"], confirmed: false }]);
      // The draft clears once a send goes through.
      tracker.onDraft("", () => current);
      expect(tracker.reportAtSend(current)).toBeNull();
    });
  });

  it("reads a plain choice the way the server does", () => {
    const three = { id: "c3", number: 3, keys: ["A", "B", "合并"] };
    const five = { id: "c5", number: 5, keys: ["A", "B"] };
    const two = [three, five];
    const one = [three];
    // Mirrors agentrouter.TestParseOwnerChoices: "card:key" pairs, sorted; "" for not a plain choice.
    const cases: [string, typeof two, string][] = [
      ["3B", two, "c3:B"],
      ["#3 b", two, "c3:B"],
      ["3. B", two, "c3:B"],
      ["3：B", two, "c3:B"],
      ["3、B", two, "c3:B"],
      ["3 选 B", two, "c3:B"],
      ["3选择B", two, "c3:B"],
      ["好的，3B 吧。", two, "c3:B"],
      ["那就 3B", two, "c3:B"],
      ["ok 3B!", two, "c3:B"],
      ["3B 5A", two, "c3:B,c5:A"],
      ["3B，5A", two, "c3:B,c5:A"],
      ["3B 3B", two, "c3:B"],
      ["3合并", two, "c3:合并"],
      ["选 B", one, "c3:B"],
      ["B", one, "c3:B"],
      ["3B", one, "c3:B"],
      ["选 B", two, ""],
      ["别执行 3A", two, ""],
      ["3A 先别", two, ""],
      ["不要3A", two, ""],
      ["3B，但先等复审", two, ""],
      ["部署那张选 B", two, ""],
      ["3A 3B", two, ""],
      ["13B", two, ""],
      ["3Bx", two, ""],
      ["4B", two, ""],
      ["3", two, ""],
      ["好的", two, ""],
      ["", two, ""],
      ["3B", [], ""],
    ];
    for (const [text, cards, want] of cases) {
      const got = parseOwnerChoices(text, cards);
      const pairs = got ? [...got].map(([id, key]) => `${id}:${key}`).sort().join(",") : "";
      expect({ text, cards: cards.length, got: pairs }).toEqual({ text, cards: cards.length, got: want });
    }
  });

  describe("typed choices the owner confirms", () => {
    const merge = todo({ id: "m", number: 1, kind: "merge", head: "abc1234", issue_id: "i", issue_identifier: "M-1", revision: 4 });
    const deploy = todo({ id: "d", number: 2, kind: "deploy", head: "def5678", issue_id: "i", issue_identifier: "M-1" });
    const plain = todo({ id: "p", number: 3 });
    const approvals = (b: OwnerTodoBook | undefined, draft: string) => {
      const r = ownerTodoTypedConfirms(b, draft);
      return { approvals: r.confirms.map((a) => `${a.todo.id}:${a.key}`), others: r.others };
    };

    it("tells a plain choice on a merge or deploy card apart, in the bar's order", () => {
      const b = book({ todos: [merge, deploy, plain] });
      expect(approvals(b, "1A")).toEqual({ approvals: ["m:A"], others: false });
      expect(approvals(b, "好的，2B 1a 吧")).toEqual({ approvals: ["m:A", "d:B"], others: false });
      expect(approvals(b, "1A 3B")).toEqual({ approvals: ["m:A"], others: true });
      expect(approvals(b, "3B")).toEqual({ approvals: [], others: true });
      expect(isOwnerTodoApproval(merge) && isOwnerTodoApproval(deploy) && !isOwnerTodoApproval(plain)).toBe(true);
    });

    it("holds nothing that is not a plain choice, or off the book's rules", () => {
      const b = book({ todos: [merge, plain] });
      expect(approvals(b, "别执行 1A")).toEqual({ approvals: [], others: false });
      expect(approvals(b, "1A，但先等复审")).toEqual({ approvals: [], others: false });
      expect(approvals(book({ todos: [merge], book_rules: false }), "1A")).toEqual({ approvals: [], others: false });
      expect(approvals(book({ todos: [merge], chat_active: false }), "1A")).toEqual({ approvals: [], others: false });
      expect(approvals(undefined, "1A")).toEqual({ approvals: [], others: false });
    });

    // R8: a card the agent changed after writing it may have been read at an
    // older version (the bar folded while it changed): its typed choice is
    // confirmed by the owner too, not recorded from the message.
    it("asks for a confirmation on an ordinary card changed since it was written", () => {
      const changed = todo({ id: "c", number: 4, revision: 2 });
      expect(ownerTodoNeedsConfirm(changed) && !ownerTodoNeedsConfirm(plain) && ownerTodoNeedsConfirm(deploy)).toBe(true);
      const b = book({ todos: [plain, changed] });
      expect(approvals(b, "4B")).toEqual({ approvals: ["c:B"], others: false });
      expect(approvals(b, "3A 4B")).toEqual({ approvals: ["c:B"], others: true });
      expect(approvals(b, "3A")).toEqual({ approvals: [], others: true });
    });

    it("takes a bare key when the approval is the only open card", () => {
      expect(approvals(book({ todos: [merge] }), "选 B")).toEqual({ approvals: ["m:B"], others: false });
    });

    it("keeps showing the open approvals of a draft once another it named is decided", () => {
      const decided = { ...merge, status: "decided" as const, chosen_key: "A" };
      expect(approvals(book({ todos: [decided, deploy, plain] }), "1A 2B")).toEqual({ approvals: ["d:B"], others: false });
    });
  });

  it("holds a typed approval back from the send, and reports an ordinary card typed on the bar", () => {
    registerChatStore(createChatStore({ storage: defaultStorage }));
    const { qc, wrapper } = setup();
    qc.setQueryData(
      ownerTodoKey("ws", "chat-1"),
      book({ todos: [todo({ id: "m", kind: "merge", head: "abc1234", revision: 2 }), todo({ id: "p", number: 3 })] }),
    );
    const { result } = renderHook(() => useOwnerTodoSend("ws", "chat-1"), { wrapper });
    expect(result.current.holdsConfirm("chat-1", "1A")).toBe(true);
    expect(result.current.holdsConfirm("chat-1", "1A 3B")).toBe(true);
    expect(result.current.holdsConfirm("chat-1", "3B")).toBe(false);
    expect(result.current.holdsConfirm("chat-1", "别执行 1A")).toBe(false);
    expect(result.current.holdsConfirm("chat-2", "1A")).toBe(false);
    qc.setQueryData(
      ownerTodoKey("ws", "chat-1"),
      book({ todos: [todo({ id: "m", kind: "merge", head: "abc1234", revision: 2 }), todo({ id: "p", number: 3 }), todo({ id: "c", number: 4, revision: 2 })] }),
    );
    expect(result.current.holdsConfirm("chat-1", "4B")).toBe(true);
    expect(result.current.holdsConfirm("chat-1", "3B")).toBe(false);
    qc.setQueryData(
      ownerTodoKey("ws", "chat-1"),
      book({ todos: [todo({ id: "m", kind: "merge", head: "abc1234", revision: 2 }), todo({ id: "p", number: 3 })] }),
    );
    act(() => useChatStore.getState().setInputDraft("chat-1", "3B"));
    expect(result.current.report("chat-1")).toEqual([
      { id: "m", revision: 2, keys: ["A", "B"], confirmed: true },
      { id: "p", revision: 1, keys: ["A", "B"], confirmed: true },
    ]);
    expect(result.current.report("chat-2")).toBeNull();
    act(() => useChatStore.getState().clearInputDraft("chat-1"));
    expect(result.current.report("chat-1")).toBeNull();
  });

  it("reports before the send under a fresh submission id, and never fails it", async () => {
    const cards = [{ ...card("t1", 2), confirmed: true }];
    const first = await reportOwnerTodoView("ws", "chat-1", "1A", cards);
    const second = await reportOwnerTodoView("ws", "chat-1", "1A", cards);
    expect(first).toMatch(/^[0-9a-f-]{36}$/);
    expect(second).not.toBe(first);
    const posts = calls.filter((c) => c.method === "POST");
    expect(posts[0]!.url).toBe("https://api.example.test/api/router/chats/chat-1/todos/view");
    expect(JSON.parse(posts[0]!.body!)).toEqual({ submission_id: first, content: "1A", cards });

    expect(await reportOwnerTodoView("ws", "chat-1", "1A", null)).toBeNull();
    expect(await reportOwnerTodoView("ws", "chat-1", "1A", [])).toBeNull();
    expect(await reportOwnerTodoView("ws", "chat-1", "x".repeat(OWNER_TODO_REPORT_MAX_CONTENT + 1), cards)).toBeNull();
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(2);

    // A failed report: the message goes without a submission id.
    answer = () => ({ status: 500, body: { error: "boom" } });
    expect(await reportOwnerTodoView("ws", "chat-1", "1B", cards)).toBeNull();
  });

  it("sends a chat message under the submission id", async () => {
    answer = () => ({ body: { message_id: "m-1", task_id: "t-1", created_at: "2026-12-10T00:00:00Z" } });
    await new ApiClient("https://api.example.test").sendChatMessage("chat-1", "1A", undefined, { submissionId: "sub-1" });
    const post = calls.find((c) => c.method === "POST")!;
    expect(JSON.parse(post.body!)).toEqual({ content: "1A", steer: true, submission_id: "sub-1" });
  });
});
