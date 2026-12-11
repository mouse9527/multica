/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: an issue key on the owner's to-do bar opens its issue only when exactly one of the owner's workspaces has it (M-764).
import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { workspaceKeys } from "../workspace/queries";
import { useOwnerTodoIssueRef } from "./owner-todo-issue-ref";

const B = { id: "ws-b", slug: "build", issue_prefix: "B" };
const B2 = { id: "ws-b2", slug: "build-two", issue_prefix: "B" };
const M = { id: "ws-m", slug: "mouse", issue_prefix: "M" };

type Answer = { status?: number; body: unknown };

/** Each workspace's read of the key, by workspace id, answered by hand. */
let pending = new Map<string, (answer: Answer) => void>();

beforeEach(() => {
  setApiInstance(new ApiClient("https://api.example.test"));
  pending = new Map();
  vi.stubGlobal(
    "fetch",
    vi.fn((_url: string, init: RequestInit = {}) => {
      const wsId = ((init.headers ?? {}) as Record<string, string>)["X-Workspace-ID"] ?? "";
      return new Promise<Response>((resolve) =>
        pending.set(wsId, ({ status = 200, body }) => resolve(Response.json(body, { status }))),
      );
    }),
  );
});

afterEach(() => {
  vi.unstubAllGlobals();
});

function answer(wsId: string, a: Answer) {
  const settle = pending.get(wsId);
  if (!settle) throw new Error(`no read in ${wsId}`);
  settle(a);
}

function render(workspaces: unknown[]) {
  // The seeded workspace list is never read again.
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(workspaceKeys.list(), workspaces);
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  return { qc, ...renderHook(() => useOwnerTodoIssueRef("B-406"), { wrapper }) };
}

describe("useOwnerTodoIssueRef", () => {
  it("opens the issue once every workspace with the prefix has answered and one has it", async () => {
    const { result } = render([M, B, B2]);
    await waitFor(() => expect([...pending.keys()].sort()).toEqual(["ws-b", "ws-b2"]));
    await act(async () => answer("ws-b", { body: { id: "issue-b", identifier: "B-406" } }));
    // The other workspace has not answered: no link yet, so none can swap later.
    expect(result.current).toBeNull();
    await act(async () => answer("ws-b2", { status: 404, body: { error: "issue not found" } }));
    await waitFor(() => expect(result.current).toEqual({ id: "issue-b", identifier: "B-406", slug: "build" }));
  });

  it("stays text when two workspaces have the key", async () => {
    const { qc, result } = render([B, B2]);
    await waitFor(() => expect(pending.size).toBe(2));
    await act(async () => {
      answer("ws-b", { body: { id: "issue-b", identifier: "B-406" } });
      answer("ws-b2", { body: { id: "issue-b2", identifier: "B-406" } });
    });
    // Both answered with the issue: which one the key means cannot be told.
    await waitFor(() => {
      for (const wsId of ["ws-b", "ws-b2"]) {
        expect(qc.getQueryState(["router", wsId, "owner-todo-issue", "B-406"])?.status).toBe("success");
      }
    });
    expect(result.current).toBeNull();
  });

  it("asks nobody for a key no workspace's prefix carries", () => {
    const { result } = render([M]);
    expect(result.current).toBeNull();
    expect(fetch).not.toHaveBeenCalled();
  });
});
