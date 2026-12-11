// @vitest-environment node
// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue in any of the owner's workspaces (M-764).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, ApiError, setApiInstance } from "../api";
import { getOwnerTodoIssueRef, ownerTodoIssueWorkspaces, pickOwnerTodoIssueRef } from "./owner-todo-issue-ref";

const M = { id: "ws-m", slug: "mouse", issue_prefix: "M" };
const B = { id: "ws-b", slug: "build", issue_prefix: "B" };
const B2 = { id: "ws-b2", slug: "build-two", issue_prefix: "b" };
const D = { id: "ws-d", slug: "digits", issue_prefix: "2B" };

describe("ownerTodoIssueWorkspaces", () => {
  it("names every workspace whose prefix the key carries", () => {
    expect(ownerTodoIssueWorkspaces("B-406", [M, B, B2])).toEqual([B, B2]);
    expect(ownerTodoIssueWorkspaces("M-700", [M, B])).toEqual([M]);
    expect(ownerTodoIssueWorkspaces("2B-406", [M, B, D])).toEqual([D]);
  });

  it("names none for a key no workspace carries, or no key at all", () => {
    expect(ownerTodoIssueWorkspaces("X-1", [M, B])).toEqual([]);
    expect(ownerTodoIssueWorkspaces("1-2", [M, B, D])).toEqual([]);
    expect(ownerTodoIssueWorkspaces("406", [M, B])).toEqual([]);
    expect(ownerTodoIssueWorkspaces("-406", [M, B])).toEqual([]);
  });
});

describe("pickOwnerTodoIssueRef", () => {
  const inB = { id: "issue-b", identifier: "B-406", slug: "build" };
  const inB2 = { id: "issue-b2", identifier: "B-406", slug: "build-two" };

  it("opens the one issue found once every workspace has answered", () => {
    expect(pickOwnerTodoIssueRef([inB])).toBe(inB);
    expect(pickOwnerTodoIssueRef([null, inB2])).toBe(inB2);
  });

  // M-764 review R1: two workspaces share the prefix; which one the key means
  // cannot be told, and an answer arriving later must not swap the target.
  it("opens nothing while a workspace has not answered, or when two have the key", () => {
    expect(pickOwnerTodoIssueRef([inB, undefined])).toBeNull();
    expect(pickOwnerTodoIssueRef([undefined, inB2])).toBeNull();
    expect(pickOwnerTodoIssueRef([inB, inB2])).toBeNull();
  });

  it("opens nothing when no workspace has the key, or there is none to ask", () => {
    expect(pickOwnerTodoIssueRef([null, null])).toBeNull();
    expect(pickOwnerTodoIssueRef([])).toBeNull();
  });
});

describe("getOwnerTodoIssueRef", () => {
  let calls: { url: string; headers: Record<string, string> }[] = [];
  let answer: () => { status?: number; body: unknown } = () => ({ body: {} });

  beforeEach(() => {
    setApiInstance(new ApiClient("https://api.example.test"));
    calls = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        calls.push({ url, headers: (init.headers ?? {}) as Record<string, string> });
        const { status = 200, body } = answer();
        return Response.json(body, { status });
      }),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("reads the key in that workspace, not the one on the page", async () => {
    answer = () => ({ body: { id: "issue-406", identifier: "B-406", title: "Apply" } });
    await expect(getOwnerTodoIssueRef(B, "B-406")).resolves.toEqual({ id: "issue-406", identifier: "B-406", slug: "build" });
    expect(calls).toHaveLength(1);
    expect(calls[0]!.url).toBe("https://api.example.test/api/issues/B-406");
    expect(calls[0]!.headers).toMatchObject({ "X-Workspace-Slug": "", "X-Workspace-ID": "ws-b" });
  });

  it("is null when the workspace has no such issue or the owner may not see it", async () => {
    answer = () => ({ status: 404, body: { error: "issue not found" } });
    await expect(getOwnerTodoIssueRef(B, "B-999")).resolves.toBeNull();
    answer = () => ({ status: 403, body: { error: "forbidden" } });
    await expect(getOwnerTodoIssueRef(B, "B-406")).resolves.toBeNull();
  });

  it("is null for an answer without an issue", async () => {
    answer = () => ({ body: { error: "nope" } });
    await expect(getOwnerTodoIssueRef(B, "B-406")).resolves.toBeNull();
  });

  it("lets other failures through, so the read is retried", async () => {
    answer = () => ({ status: 500, body: { error: "down" } });
    const failure = await getOwnerTodoIssueRef(B, "B-406").then(
      () => null,
      (e: unknown) => e,
    );
    expect(failure).toBeInstanceOf(ApiError);
    expect((failure as ApiError).status).toBe(500);
  });
});
