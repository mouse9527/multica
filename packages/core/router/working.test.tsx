/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).
import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { listRouterChatScopeIssues, listRouterChatWorking } from "./api";
import type { RouterWorkingIssue } from "./types";
import { routerKeys } from "./queries";
import {
  applyRouterWorkingAction,
  ROUTER_WORKING_COALESCE_MS,
  routerWorkingAction,
  useRouterChatWorking,
  type RouterWorkingContext,
} from "./working";

const server = vi.hoisted(() => ({
  working: [] as RouterWorkingIssue[],
  scope: [] as string[],
}));

vi.mock("./api", () => ({
  listRouterChatWorking: vi.fn(async () => server.working),
  listRouterChatScopeIssues: vi.fn(async () => server.scope),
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

const listWorking = vi.mocked(listRouterChatWorking);
const listScope = vi.mocked(listRouterChatScopeIssues);

function working(issueId: string, taskIds: string[], over: Partial<RouterWorkingIssue> = {}): RouterWorkingIssue {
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
    ...over,
  };
}

function ctx(
  over: Partial<Record<"scopeIssueIds" | "projectIds" | "workingIssueIds", string[]>> & { scopeLoaded?: boolean } = {},
): RouterWorkingContext {
  return {
    scopeIssueIds: new Set(over.scopeIssueIds ?? ["i1", "i2"]),
    projectIds: new Set(over.projectIds ?? ["p1"]),
    workingIssueIds: new Set(over.workingIssueIds ?? ["i1"]),
    scopeLoaded: over.scopeLoaded ?? true,
  };
}

describe("routerWorkingAction", () => {
  it("reads the list again when a run starts on an issue of the scopes", () => {
    expect(routerWorkingAction("task:dispatch", { issue_id: "i2", task_id: "t" }, ctx())).toEqual({ kind: "refetch" });
    expect(routerWorkingAction("task:running", { issue_id: "i1", task_id: "t" }, ctx())).toEqual({ kind: "refetch" });
  });

  it("ignores runs outside the scopes and runs with no issue", () => {
    expect(routerWorkingAction("task:dispatch", { issue_id: "other", task_id: "t" }, ctx())).toEqual({ kind: "ignore" });
    expect(routerWorkingAction("task:running", { chat_session_id: "c", task_id: "t" }, ctx())).toEqual({ kind: "ignore" });
    expect(routerWorkingAction("task:completed", { issue_id: "other", task_id: "t" }, ctx())).toEqual({ kind: "ignore" });
  });

  it("drops a run that ends, fails, is cancelled or parks", () => {
    for (const type of ["task:completed", "task:failed", "task:cancelled", "task:waiting_local_directory"] as const) {
      expect(routerWorkingAction(type, { issue_id: "i1", task_id: "t1" }, ctx())).toEqual({ kind: "remove-run", taskId: "t1" });
    }
  });

  it("acts on a run ending on an issue not listed yet, when it may be in the scopes", () => {
    const remove = { kind: "remove-run", taskId: "t2" };
    expect(routerWorkingAction("task:completed", { issue_id: "i2", task_id: "t2" }, ctx())).toEqual(remove);
    expect(
      routerWorkingAction("task:completed", { issue_id: "other", task_id: "t2" }, ctx({ scopeIssueIds: [], scopeLoaded: false })),
    ).toEqual(remove);
  });

  it("patches a listed issue's column and title in place", () => {
    const action = routerWorkingAction(
      "issue:updated",
      { issue: { id: "i1", identifier: "M-1", title: "Renamed", status: "in_review" }, status_changed: true },
      ctx(),
    );
    expect(action).toEqual({ kind: "patch-issue", issueId: "i1", patch: { identifier: "M-1", title: "Renamed", status: "in_review" } });
    expect(routerWorkingAction("issue:updated", { issue: { id: "i2", status: "done" } }, ctx())).toEqual({
      kind: "patch-issue",
      issueId: "i2",
      patch: { status: "done" },
    });
    expect(routerWorkingAction("issue:updated", { issue: { id: "other", status: "done" } }, ctx())).toEqual({ kind: "ignore" });
  });

  it("reads the scopes again when an issue joins or leaves them", () => {
    const scopeChange = { kind: "refetch-scope" };
    expect(routerWorkingAction("issue:created", { issue: { id: "n", parent_issue_id: "i1" } }, ctx())).toEqual(scopeChange);
    expect(routerWorkingAction("issue:created", { issue: { id: "n", project_id: "p1" } }, ctx())).toEqual(scopeChange);
    expect(routerWorkingAction("issue:created", { issue: { id: "n", project_id: "p9" } }, ctx())).toEqual({ kind: "ignore" });
    expect(
      routerWorkingAction("issue:updated", { issue: { id: "i2", parent_issue_id: null }, parent_changed: true }, ctx()),
    ).toEqual(scopeChange);
    expect(
      routerWorkingAction("issue:updated", { issue: { id: "x", project_id: "p1" }, project_changed: true }, ctx()),
    ).toEqual(scopeChange);
    expect(
      routerWorkingAction("issue:updated", { issue: { id: "x", project_id: "p9" }, project_changed: true }, ctx()),
    ).toEqual({ kind: "ignore" });
  });

  it("removes a deleted issue", () => {
    expect(routerWorkingAction("issue:deleted", { issue_id: "i1" }, ctx())).toEqual({ kind: "remove-issue", issueId: "i1" });
    expect(routerWorkingAction("issue:deleted", { issue_id: "other" }, ctx())).toEqual({ kind: "ignore" });
  });
});

describe("applyRouterWorkingAction", () => {
  it("keeps an issue while another run is on it and drops it with its last run", () => {
    const list = [working("i1", ["t1", "t2"]), working("i2", ["t3"])];
    const afterOne = applyRouterWorkingAction(list, { kind: "remove-run", taskId: "t1" });
    expect(afterOne.map((i) => [i.issue_id, i.runs.map((r) => r.task_id)])).toEqual([
      ["i1", ["t2"]],
      ["i2", ["t3"]],
    ]);
    const afterLast = applyRouterWorkingAction(afterOne, { kind: "remove-run", taskId: "t3" });
    expect(afterLast.map((i) => i.issue_id)).toEqual(["i1"]);
  });
});

function wrapper(qc: QueryClient) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  };
}

/** What the panel's cache holds now, before React Query tells the component (it notifies on a later tick). */
function cached(qc: QueryClient) {
  return qc.getQueryData<RouterWorkingIssue[]>(routerKeys.working("ws-1", "chat-1"));
}

function newClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

function renderWorking(projectIds: string[] = [], qc = newClient()) {
  return renderHook(() => useRouterChatWorking("ws-1", "chat-1", { enabled: true, projectIds }), {
    wrapper: wrapper(qc),
  });
}

/** Holds the next list reads until released, answering each with what the server had when it was read. */
function holdWorkingReads() {
  const held: { answer: RouterWorkingIssue[]; release: () => void }[] = [];
  listWorking.mockImplementation(() => {
    const answer = server.working;
    return new Promise((resolve) => {
      held.push({ answer, release: () => resolve(answer) });
    });
  });
  return held;
}

describe("useRouterChatWorking", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listWorking.mockImplementation(async () => server.working);
    listScope.mockImplementation(async () => server.scope);
    ws.handlers.clear();
    ws.reconnects.clear();
    server.working = [];
    server.scope = ["i1", "i2"];
  });

  it("lists a run as it starts and drops it as it ends, from events alone", async () => {
    const qc = newClient();
    const { result } = renderWorking([], qc);
    await waitFor(() => expect(listScope).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.issues).toEqual([]);
    const reads = listWorking.mock.calls.length;

    // A claim and its start arrive together: one read answers both.
    server.working = [working("i1", ["t1"])];
    emit("task:dispatch", { issue_id: "i1", task_id: "t1" });
    emit("task:running", { issue_id: "i1", task_id: "t1" });
    await waitFor(() => expect(result.current.issues.map((i) => i.issue_id)).toEqual(["i1"]));
    expect(listWorking).toHaveBeenCalledTimes(reads + 1);

    // A run outside the scopes is not this panel's business.
    emit("task:running", { issue_id: "elsewhere", task_id: "t9" });
    await new Promise((r) => setTimeout(r, ROUTER_WORKING_COALESCE_MS * 2));
    expect(listWorking).toHaveBeenCalledTimes(reads + 1);

    // The column changes in place: the cache at once, the panel on the next tick.
    emit("issue:updated", { issue: { id: "i1", status: "in_review" }, status_changed: true });
    expect(cached(qc)?.[0]?.status).toBe("in_review");
    await waitFor(() => expect(result.current.issues[0]?.status).toBe("in_review"));

    // The run ends: the issue leaves at once, with no request.
    emit("task:completed", { issue_id: "i1", task_id: "t1", status: "completed" });
    expect(cached(qc)).toEqual([]);
    await waitFor(() => expect(result.current.issues).toEqual([]));
    expect(listWorking).toHaveBeenCalledTimes(reads + 1);
  });

  it("reads everything again after a reconnect", async () => {
    server.working = [working("i1", ["t1"])];
    const qc = newClient();
    const { result } = renderWorking([], qc);
    await waitFor(() => expect(result.current.issues.map((i) => i.issue_id)).toEqual(["i1"]));

    // While the socket was down, t1 ended and a run started on i2.
    server.working = [working("i2", ["t2"])];
    const scopeReads = listScope.mock.calls.length;
    act(() => ws.reconnects.forEach((cb) => cb()));
    await waitFor(() => expect(result.current.issues.map((i) => i.issue_id)).toEqual(["i2"]));
    expect(listScope.mock.calls.length).toBeGreaterThan(scopeReads);

    // Events after the reconnect apply to the realigned list.
    await waitFor(() => expect(result.current.isFetching).toBe(false));
    emit("task:failed", { issue_id: "i2", task_id: "t2", status: "failed" });
    expect(cached(qc)).toEqual([]);
    await waitFor(() => expect(result.current.issues).toEqual([]));
  });

  it("notices a run on an issue that just joined the scopes", async () => {
    const { result } = renderWorking(["p1"]);
    await waitFor(() => expect(listScope).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(result.current.isLoading).toBe(false));

    // The new issue's run may be reported before its id is known here; the
    // read that follows the scope change picks it up.
    server.scope = ["i1", "i2", "i3"];
    server.working = [working("i3", ["t3"])];
    emit("issue:created", { issue: { id: "i3", project_id: "p1" } });
    emit("task:dispatch", { issue_id: "i3", task_id: "t3" });
    await waitFor(() => expect(result.current.issues.map((i) => i.issue_id)).toEqual(["i3"]));
    expect(listScope).toHaveBeenCalledTimes(2);
  });

  it("reads both again when the panel is opened again", async () => {
    const qc = newClient();
    server.working = [working("i1", ["t1"])];
    const first = renderWorking([], qc);
    await waitFor(() => expect(first.result.current.issues.map((i) => i.issue_id)).toEqual(["i1"]));
    first.unmount();

    // Nothing listens while the chat is closed: t1 ends, i3 joins the scopes
    // and a run starts on it.
    server.working = [working("i3", ["t3"])];
    server.scope = ["i1", "i2", "i3"];
    const scopeReads = listScope.mock.calls.length;
    const second = renderWorking([], qc);
    await waitFor(() => expect(second.result.current.issues.map((i) => i.issue_id)).toEqual(["i3"]));
    expect(listScope.mock.calls.length).toBeGreaterThan(scopeReads);
  });

  it("keeps a run that ended off the list when a read started before the end answers after it", async () => {
    const { result } = renderWorking();
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    const held = holdWorkingReads();

    // The start's read reaches the server while t1 is running...
    server.working = [working("i1", ["t1"])];
    emit("task:running", { issue_id: "i1", task_id: "t1" });
    await waitFor(() => expect(held).toHaveLength(1));

    // ...t1 ends and its event arrives before that read's answer.
    server.working = [];
    emit("task:completed", { issue_id: "i1", task_id: "t1", status: "completed" });
    await waitFor(() => expect(held).toHaveLength(2));
    await act(async () => {
      held[0]!.release();
      held[1]!.release();
    });
    await waitFor(() => expect(result.current.isFetching).toBe(false));
    expect(result.current.issues).toEqual([]);
  });

  it("keeps a run that ended during the first read off the list", async () => {
    const held = holdWorkingReads();
    server.working = [working("i1", ["t1"])];
    const { result } = renderWorking();
    await waitFor(() => expect(held).toHaveLength(1));

    // i1 is not listed yet; the read in flight would list it.
    server.working = [];
    emit("task:completed", { issue_id: "i1", task_id: "t1", status: "completed" });
    await waitFor(() => expect(held).toHaveLength(2));
    await act(async () => {
      held[0]!.release();
      held[1]!.release();
    });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.issues).toEqual([]);
  });
});
