/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: the chat list's working indicator (M-363).
// Modified for the mouse9527/multica fork: references kept and the first read (M-366).
import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { listRouterChatsScopeIssues, listRouterChatsWorking } from "./api";
import type { RouterChatWorking, RouterWorkingIssue } from "./types";
import { routerKeys } from "./queries";
import {
  applyRouterChatsWorkingAction,
  ROUTER_WORKING_COALESCE_MS,
  useRouterChatWorkingInList,
  useRouterChatsWorking,
  useRouterChatsWorkingRead,
} from "./working";

const server = vi.hoisted(() => ({
  chats: [] as RouterChatWorking[],
  scope: [] as string[],
}));

vi.mock("./api", () => ({
  listRouterChatsWorking: vi.fn(async () => server.chats),
  listRouterChatsScopeIssues: vi.fn(async () => server.scope),
}));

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

const listChats = vi.mocked(listRouterChatsWorking);
const listScope = vi.mocked(listRouterChatsScopeIssues);

function working(issueId: string, taskIds: string[]): RouterWorkingIssue {
  return {
    issue_id: issueId,
    identifier: `M-${issueId}`,
    title: `Issue ${issueId}`,
    status: "in_progress",
    runs: taskIds.map((taskId) => ({
      task_id: taskId,
      agent_id: "agent-1",
      agent_name: "Builder",
      status: "running",
      started_at: "2026-11-30T00:00:00Z",
    })),
  };
}

function chat(id: string, issues: RouterWorkingIssue[]): RouterChatWorking {
  return { chat_session_id: id, issues };
}

function newClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

function wrapper(qc: QueryClient) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  };
}

/** The list: one sync, and a row for each of two chats. */
function renderList(qc = newClient(), projectIds: string[] = []) {
  return renderHook(
    () => {
      useRouterChatsWorking("ws-1", { enabled: true, projectIds });
      return {
        a: useRouterChatWorkingInList("ws-1", "chat-a"),
        b: useRouterChatWorkingInList("ws-1", "chat-b"),
      };
    },
    { wrapper: wrapper(qc) },
  );
}

const ids = (issues: RouterWorkingIssue[]) => issues.map((i) => i.issue_id);

describe("applyRouterChatsWorkingAction", () => {
  it("applies an action to every chat and drops a chat left with nothing being worked on", () => {
    const chats = [chat("chat-a", [working("i1", ["t1"])]), chat("chat-b", [working("i1", ["t1"]), working("i2", ["t2"])])];
    const after = applyRouterChatsWorkingAction(chats, { kind: "remove-run", taskId: "t1" });
    expect(after.map((c) => [c.chat_session_id, ids(c.issues)])).toEqual([["chat-b", ["i2"]]]);
    const patched = applyRouterChatsWorkingAction(chats, { kind: "patch-issue", issueId: "i1", patch: { status: "done" } });
    expect(patched.map((c) => c.issues[0]?.status)).toEqual(["done", "done"]);
  });

  it("keeps what an action does not change, so rows reading it do not render again", () => {
    const a = chat("chat-a", [working("i1", ["t1"])]);
    const b = chat("chat-b", [working("i2", ["t2"]), working("i3", ["t3"])]);
    const chats = [a, b];

    const removed = applyRouterChatsWorkingAction(chats, { kind: "remove-run", taskId: "t1" });
    expect(removed).toEqual([b]);
    expect(removed[0]).toBe(b);

    const patched = applyRouterChatsWorkingAction(chats, { kind: "patch-issue", issueId: "i2", patch: { title: "New" } });
    expect(patched[0]).toBe(a);
    expect(patched[1]).not.toBe(b);
    expect(patched[1]!.issues[1]).toBe(b.issues[1]);

    // Nothing changes: the same list comes back.
    for (const action of [
      { kind: "remove-run", taskId: "t9" },
      { kind: "remove-issue", issueId: "i9" },
      { kind: "patch-issue", issueId: "i9", patch: { status: "done" } },
      { kind: "patch-issue", issueId: "i1", patch: { status: b.issues[0]!.status, title: a.issues[0]!.title } },
      { kind: "refetch" },
    ] as const) {
      expect(applyRouterChatsWorkingAction(chats, action)).toBe(chats);
    }
  });
});

describe("useRouterChatsWorkingRead", () => {
  it("says whether the list has been read, without reading it", async () => {
    vi.clearAllMocks();
    const qc = newClient();
    const { result } = renderHook(() => useRouterChatsWorkingRead("ws-1"), { wrapper: wrapper(qc) });
    expect(result.current).toBe(false);
    act(() => {
      qc.setQueryData(routerKeys.chatsWorking("ws-1"), []);
    });
    await waitFor(() => expect(result.current).toBe(true));
    expect(listChats).not.toHaveBeenCalled();
  });
});

describe("useRouterChatsWorking", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listChats.mockImplementation(async () => server.chats);
    listScope.mockImplementation(async () => server.scope);
    ws.handlers.clear();
    ws.reconnects.clear();
    server.chats = [];
    server.scope = ["i1", "i2"];
  });

  it("reads all chats once, however many rows read them", async () => {
    server.chats = [chat("chat-a", [working("i1", ["t1"])])];
    const { result } = renderList();
    await waitFor(() => expect(ids(result.current.a)).toEqual(["i1"]));
    expect(result.current.b).toEqual([]);
    expect(listChats).toHaveBeenCalledTimes(1);
    expect(listScope).toHaveBeenCalledTimes(1);
  });

  it("a row alone reads nothing", async () => {
    const qc = newClient();
    renderHook(() => useRouterChatWorkingInList("ws-1", "chat-a"), { wrapper: wrapper(qc) });
    await new Promise((r) => setTimeout(r, ROUTER_WORKING_COALESCE_MS));
    expect(listChats).not.toHaveBeenCalled();
  });

  it("follows runs starting and ending in any chat's scopes, from events alone", async () => {
    const qc = newClient();
    const { result } = renderList(qc);
    await waitFor(() => expect(listScope).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(listChats).toHaveBeenCalledTimes(1));
    expect(result.current.a).toEqual([]);

    // A claim and its start arrive together: one read answers both.
    server.chats = [chat("chat-a", [working("i1", ["t1"])]), chat("chat-b", [working("i2", ["t2"])])];
    emit("task:dispatch", { issue_id: "i1", task_id: "t1" });
    emit("task:running", { issue_id: "i2", task_id: "t2" });
    await waitFor(() => expect(ids(result.current.a)).toEqual(["i1"]));
    await waitFor(() => expect(ids(result.current.b)).toEqual(["i2"]));
    expect(listChats).toHaveBeenCalledTimes(2);

    // A run outside every chat's scopes is ignored.
    emit("task:running", { issue_id: "elsewhere", task_id: "t9" });
    await new Promise((r) => setTimeout(r, ROUTER_WORKING_COALESCE_MS * 2));
    expect(listChats).toHaveBeenCalledTimes(2);

    // A run ends: its chat's row clears at once, with no request.
    emit("task:completed", { issue_id: "i1", task_id: "t1", status: "completed" });
    expect(qc.getQueryData<RouterChatWorking[]>(routerKeys.chatsWorking("ws-1"))?.map((c) => c.chat_session_id)).toEqual([
      "chat-b",
    ]);
    await waitFor(() => expect(result.current.a).toEqual([]));
    expect(ids(result.current.b)).toEqual(["i2"]);
    expect(listChats).toHaveBeenCalledTimes(2);
  });

  it("reads everything again after a reconnect", async () => {
    server.chats = [chat("chat-a", [working("i1", ["t1"])])];
    const { result } = renderList();
    await waitFor(() => expect(ids(result.current.a)).toEqual(["i1"]));

    // While the socket was down, t1 ended and a run started in chat-b's scopes.
    server.chats = [chat("chat-b", [working("i2", ["t2"])])];
    const scopeReads = listScope.mock.calls.length;
    act(() => ws.reconnects.forEach((cb) => cb()));
    await waitFor(() => expect(ids(result.current.b)).toEqual(["i2"]));
    expect(result.current.a).toEqual([]);
    expect(listScope.mock.calls.length).toBeGreaterThan(scopeReads);
  });

  it("notices a run on an issue that just joined a chat's scopes", async () => {
    const { result } = renderList(newClient(), ["p1"]);
    await waitFor(() => expect(listScope).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(listChats).toHaveBeenCalledTimes(1));

    server.scope = ["i1", "i2", "i3"];
    server.chats = [chat("chat-a", [working("i3", ["t3"])])];
    emit("issue:created", { issue: { id: "i3", project_id: "p1" } });
    emit("task:dispatch", { issue_id: "i3", task_id: "t3" });
    await waitFor(() => expect(ids(result.current.a)).toEqual(["i3"]));
    expect(listScope).toHaveBeenCalledTimes(2);
  });
});
