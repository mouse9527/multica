/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { getRouterChatPending, sendRouterChatPending } from "./api";
import {
  isRouterPendingFor,
  ROUTER_PENDING_RECHECK_MS,
  routerPendingSecondsLeft,
  useRouterChatPending,
  useSendRouterChatPending,
} from "./pending";
import { routerKeys } from "./queries";
import type { RouterChatPending } from "./types";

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

const NOW = Date.parse("2026-12-08T08:00:00Z");

function pending(over: Partial<RouterChatPending> = {}): RouterChatPending {
  return {
    chat_session_id: "chat-1",
    count: 1,
    events: [
      {
        id: "e1",
        subscription_id: "s1",
        kind: "comment_created",
        issue_id: "i1",
        issue_identifier: "M-1",
        issue_title: "One",
        actor_type: "member",
        actor_id: "u1",
        actor_name: "Owner",
        from_status: "",
        to_status: "",
        to_assignee_type: "",
        to_assignee_id: "",
        to_assignee_name: "",
        occurred_at: "2026-12-08T07:59:55Z",
      },
    ],
    due_at: new Date(NOW + 10_000).toISOString(),
    estimated_at: new Date(NOW + 25_000).toISOString(),
    blocked: false,
    dispatch_interval_seconds: 15,
    ...over,
  };
}

let calls: { method: string; url: string }[] = [];
let answer: () => unknown = () => pending();

beforeEach(() => {
  setApiInstance(new ApiClient("https://api.example.test"));
  calls = [];
  answer = () => pending();
  ws.handlers.clear();
  ws.reconnects.clear();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      calls.push({ method: init.method ?? "GET", url });
      return Response.json(answer());
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("pending reads", () => {
  it("reads a chat's pending events with defaults for missing fields", async () => {
    answer = () => ({ count: 1, events: [{ id: "e1" }], due_at: null });
    const got = await getRouterChatPending("ws", "chat-1");
    expect(calls).toEqual([{ method: "GET", url: "https://api.example.test/api/router/chats/chat-1/pending" }]);
    expect(got.count).toBe(1);
    expect(got.events[0]).toMatchObject({ id: "e1", kind: "", issue_identifier: "", actor_name: "", actor_type: null });
    expect(got.estimated_at).toBeNull();
    expect(got.blocked).toBe(false);
  });

  it("reads a malformed answer as nothing pending", async () => {
    answer = () => ({ count: "three", events: "nope" });
    const got = await getRouterChatPending("ws", "chat-1");
    expect(got).toMatchObject({ chat_session_id: "chat-1", count: 0, events: [], due_at: null, estimated_at: null });
  });

  it("posts send-now and fails on a malformed answer", async () => {
    answer = () => ({ dispatched: 1, pending: pending({ count: 0, events: [] }) });
    expect((await sendRouterChatPending("ws", "chat-1")).dispatched).toBe(1);
    expect(calls.at(-1)).toEqual({ method: "POST", url: "https://api.example.test/api/router/chats/chat-1/pending/send" });
    answer = () => ({ dispatched: "yes" });
    await expect(sendRouterChatPending("ws", "chat-1")).rejects.toThrow(/unexpected response/);
  });
});

describe("helpers", () => {
  it("matches announcements to their chat only", () => {
    expect(isRouterPendingFor({ chat_session_id: "chat-1" }, "chat-1")).toBe(true);
    expect(isRouterPendingFor({ chat_session_id: "chat-2" }, "chat-1")).toBe(false);
    expect(isRouterPendingFor(null, "chat-1")).toBe(false);
  });

  it("counts seconds to the estimate, stopping at zero", () => {
    expect(routerPendingSecondsLeft(pending(), NOW)).toBe(25);
    expect(routerPendingSecondsLeft(pending(), NOW + 24_100)).toBe(1);
    expect(routerPendingSecondsLeft(pending(), NOW + 60_000)).toBe(0);
    expect(routerPendingSecondsLeft(pending({ estimated_at: null }), NOW)).toBeNull();
  });
});

function setup() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  return { qc, wrapper };
}

const reads = () => calls.filter((c) => c.method === "GET").length;

describe("useRouterChatPending", () => {
  it("reads again on its chat's announcement and on reconnect, not on another chat's", async () => {
    const { wrapper } = setup();
    const { result } = renderHook(() => useRouterChatPending("ws", "chat-1", { enabled: true }), { wrapper });
    await waitFor(() => expect(result.current.data?.count).toBe(1));
    expect(reads()).toBe(1);

    emit("chat:router_pending", { chat_session_id: "chat-2" });
    emit("chat:router_pending", { chat_session_id: "chat-1" });
    await waitFor(() => expect(reads()).toBe(2));

    act(() => ws.reconnects.forEach((cb) => cb()));
    await waitFor(() => expect(reads()).toBe(3));
  });

  it("reads again when its chat is announced during the first read", async () => {
    // The first read started before the event and answers without it; the
    // announcement arrives while it is still in flight.
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    let n = 0;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        calls.push({ method: init.method ?? "GET", url });
        n += 1;
        if (n === 1) {
          await held;
          return Response.json(pending({ count: 0, events: [], due_at: null, estimated_at: null }));
        }
        return Response.json(pending());
      }),
    );
    const { wrapper } = setup();
    const { result } = renderHook(() => useRouterChatPending("ws", "chat-1", { enabled: true }), { wrapper });
    await waitFor(() => expect(reads()).toBe(1));

    emit("chat:router_pending", { chat_session_id: "chat-1" });
    await waitFor(() => expect(reads()).toBe(2));
    await waitFor(() => expect(result.current.data?.count).toBe(1));

    // The stale first answer arriving late changes nothing.
    await act(async () => {
      release();
      await held;
    });
    expect(result.current.data?.count).toBe(1);
    expect(reads()).toBe(2);
  });

  it("reads nothing and listens to nothing while disabled", () => {
    const { wrapper } = setup();
    renderHook(() => useRouterChatPending("ws", "chat-1", { enabled: false }), { wrapper });
    expect(reads()).toBe(0);
    expect(ws.handlers.get("chat:router_pending")?.size ?? 0).toBe(0);
  });

  it("reads once more after the estimated send time, and does not poll", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.setSystemTime(NOW);
    const { wrapper } = setup();
    const { result } = renderHook(() => useRouterChatPending("ws", "chat-1", { enabled: true }), { wrapper });
    await waitFor(() => expect(result.current.data?.count).toBe(1));
    expect(reads()).toBe(1);
    // The same estimate again: no further timer.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(25_000 + ROUTER_PENDING_RECHECK_MS);
    });
    await waitFor(() => expect(reads()).toBe(2));
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5 * 60_000);
    });
    expect(reads()).toBe(2);
  });
});

describe("useSendRouterChatPending", () => {
  it("puts what is pending after the send into the cache", async () => {
    const { qc, wrapper } = setup();
    answer = () => ({ dispatched: 1, pending: pending({ count: 0, events: [], due_at: null, estimated_at: null }) });
    const { result } = renderHook(() => useSendRouterChatPending("ws", "chat-1"), { wrapper });
    await act(async () => {
      await result.current.mutateAsync();
    });
    expect(qc.getQueryData<RouterChatPending>(routerKeys.pending("ws", "chat-1"))?.count).toBe(0);
  });
});
