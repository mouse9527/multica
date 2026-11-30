// @vitest-environment node
// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { isChatIterationMessage, iterateChatSession } from ".";

let calls: { method: string; url: string; headers: unknown }[] = [];

function serve(route: () => Response) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      calls.push({ method: init.method ?? "GET", url, headers: init.headers });
      return route();
    }),
  );
}

beforeEach(() => setApiInstance(new ApiClient("https://api.example.test")));
afterEach(() => vi.unstubAllGlobals());

describe("iterateChatSession", () => {
  it("posts to the session and returns both chats", async () => {
    serve(() =>
      Response.json({
        old_session: { id: "old-1", status: "archived" },
        new_session: { id: "new-1", title: "Mika（续 2）", status: "active" },
      }),
    );
    await expect(iterateChatSession("ws-1", "old-1")).resolves.toEqual({
      oldSessionId: "old-1",
      newSessionId: "new-1",
      newTitle: "Mika（续 2）",
    });
    expect(calls).toHaveLength(1);
    expect(calls[0]?.method).toBe("POST");
    expect(calls[0]?.url).toBe("https://api.example.test/api/chat/sessions/old-1/iterate");
  });

  it("rejects a malformed response instead of opening nothing", async () => {
    serve(() => Response.json({ unexpected: true }));
    await expect(iterateChatSession("ws-1", "old-1")).rejects.toThrow(/unexpected response/);
  });

  it("surfaces a refusal", async () => {
    serve(() => Response.json({ error: "the chat has a turn queued or running" }, { status: 409 }));
    await expect(iterateChatSession("ws-1", "old-1")).rejects.toThrow();
  });
});

describe("isChatIterationMessage", () => {
  it("recognizes the carryover and the notice only", () => {
    expect(isChatIterationMessage({ message_kind: "chat_iteration" })).toBe(true);
    expect(isChatIterationMessage({ message_kind: "chat_iteration_notice" })).toBe(true);
    expect(isChatIterationMessage({ message_kind: "message" })).toBe(false);
    expect(isChatIterationMessage({})).toBe(false);
  });
});
