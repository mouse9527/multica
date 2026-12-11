/**
 * @vitest-environment jsdom
 */
// Added by the mouse9527/multica fork: an issue key on the owner's to-do bar opens its issue only when exactly one of the owner's workspaces has it (M-764).
import { act, renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn<(path: string, init?: RequestInit) => Promise<unknown>>());

vi.mock("../api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../api")>();
  return { ...actual, api: { request } };
});

import { ApiError } from "../api";
import { workspaceKeys } from "../workspace/queries";
import { useOwnerTodoIssueRef } from "./owner-todo-issue-ref";

const B = { id: "ws-b", slug: "build", issue_prefix: "B" };
const B2 = { id: "ws-b2", slug: "build-two", issue_prefix: "B" };
const M = { id: "ws-m", slug: "mouse", issue_prefix: "M" };

/** Each workspace's answer, settled by hand. */
function answers() {
  const pending = new Map<string, { resolve: (v: unknown) => void; reject: (e: unknown) => void }>();
  request.mockImplementation((_path, init) => {
    const wsId = (init?.headers as Record<string, string>)["X-Workspace-ID"] ?? "";
    return new Promise((resolve, reject) => pending.set(wsId, { resolve, reject }));
  });
  return pending;
}

function render(workspaces: unknown[]) {
  // The seeded workspace list is never read again.
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  qc.setQueryData(workspaceKeys.list(), workspaces);
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
  return { qc, ...renderHook(() => useOwnerTodoIssueRef("B-406"), { wrapper }) };
}

describe("useOwnerTodoIssueRef", () => {
  beforeEach(() => request.mockReset());

  it("opens the issue once every workspace with the prefix has answered and one has it", async () => {
    const pending = answers();
    const { result } = render([M, B, B2]);
    await waitFor(() => expect(pending.size).toBe(2));
    expect(request).not.toHaveBeenCalledWith(expect.anything(), { headers: { "X-Workspace-Slug": "", "X-Workspace-ID": "ws-m" } });
    await act(async () => pending.get("ws-b")!.resolve({ id: "issue-b", identifier: "B-406" }));
    // The other workspace has not answered: no link yet, so none can swap later.
    expect(result.current).toBeNull();
    await act(async () => pending.get("ws-b2")!.reject(new ApiError("issue not found", 404, "Not Found")));
    await waitFor(() => expect(result.current).toEqual({ id: "issue-b", identifier: "B-406", slug: "build" }));
  });

  it("stays text when two workspaces have the key", async () => {
    const pending = answers();
    const { qc, result } = render([B, B2]);
    await waitFor(() => expect(pending.size).toBe(2));
    await act(async () => {
      pending.get("ws-b")!.resolve({ id: "issue-b", identifier: "B-406" });
      pending.get("ws-b2")!.resolve({ id: "issue-b2", identifier: "B-406" });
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
    expect(request).not.toHaveBeenCalled();
  });
});
