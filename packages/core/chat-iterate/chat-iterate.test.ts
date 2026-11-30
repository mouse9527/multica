// @vitest-environment node
// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, api, setApiInstance } from "../api";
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

// M-360: the kinds must survive the API schema, or the carryover renders as a
// full reply at the top of every iterated chat.
describe("chat iteration messages from the API", () => {
  it("keep their kinds when a message page is parsed", async () => {
    const message = (id: string, kind: string) => ({
      id,
      chat_session_id: "new-1",
      role: "assistant",
      content: "carried over",
      task_id: null,
      created_at: "2026-11-30T00:00:00Z",
      message_kind: kind,
    });
    serve(() =>
      Response.json({
        messages: [message("m1", "chat_iteration"), message("m2", "chat_iteration_notice"), message("m3", "message")],
        limit: 50,
        has_more: false,
        next_cursor: null,
      }),
    );
    const page = await api.listChatMessagesPage("new-1");
    expect(page.messages.map((m) => isChatIterationMessage(m))).toEqual([true, true, false]);
  });
});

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
