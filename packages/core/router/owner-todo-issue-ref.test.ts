// @vitest-environment node
// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue in any of the owner's workspaces (M-764).
import { beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn<(path: string, init?: RequestInit) => Promise<unknown>>());

vi.mock("../api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../api")>();
  return { ...actual, api: { request } };
});

import { ApiError } from "../api";
import { getOwnerTodoIssueRef, ownerTodoIssueWorkspaces } from "./owner-todo-issue-ref";

const M = { id: "ws-m", slug: "mouse", issue_prefix: "M" };
const B = { id: "ws-b", slug: "build", issue_prefix: "B" };
const B2 = { id: "ws-b2", slug: "build-two", issue_prefix: "b" };

describe("ownerTodoIssueWorkspaces", () => {
  it("names the workspaces whose prefix the key carries, the current one first", () => {
    expect(ownerTodoIssueWorkspaces("B-406", [M, B, B2], "ws-m")).toEqual([B, B2]);
    expect(ownerTodoIssueWorkspaces("B-406", [M, B, B2], "ws-b2")).toEqual([B2, B]);
    expect(ownerTodoIssueWorkspaces("M-700", [M, B], "ws-b")).toEqual([M]);
  });

  it("names none for a key no workspace carries, or no key at all", () => {
    expect(ownerTodoIssueWorkspaces("X-1", [M, B], "ws-m")).toEqual([]);
    expect(ownerTodoIssueWorkspaces("406", [M, B], "ws-m")).toEqual([]);
    expect(ownerTodoIssueWorkspaces("-406", [M, B], "ws-m")).toEqual([]);
  });
});

describe("getOwnerTodoIssueRef", () => {
  beforeEach(() => request.mockReset());

  it("reads the key in that workspace, not the one on the page", async () => {
    request.mockResolvedValue({ id: "issue-406", identifier: "B-406", title: "Apply" });
    await expect(getOwnerTodoIssueRef(B, "B-406")).resolves.toEqual({ id: "issue-406", identifier: "B-406", slug: "build" });
    expect(request).toHaveBeenCalledWith("/api/issues/B-406", {
      headers: { "X-Workspace-Slug": "", "X-Workspace-ID": "ws-b" },
    });
  });

  it("is null when the workspace has no such issue or the owner may not see it", async () => {
    request.mockRejectedValueOnce(new ApiError("issue not found", 404, "Not Found"));
    await expect(getOwnerTodoIssueRef(B, "B-999")).resolves.toBeNull();
    request.mockRejectedValueOnce(new ApiError("forbidden", 403, "Forbidden"));
    await expect(getOwnerTodoIssueRef(B, "B-406")).resolves.toBeNull();
  });

  it("is null for an answer without an issue", async () => {
    request.mockResolvedValue({ error: "nope" });
    await expect(getOwnerTodoIssueRef(B, "B-406")).resolves.toBeNull();
  });

  it("lets other failures through, so the read is retried", async () => {
    request.mockRejectedValue(new ApiError("down", 503, "Service Unavailable"));
    await expect(getOwnerTodoIssueRef(B, "B-406")).rejects.toBeInstanceOf(ApiError);
  });
});
