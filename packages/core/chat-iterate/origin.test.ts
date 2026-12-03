// @vitest-environment node
// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { CHAT_ITERATION_CARRYOVER_LABEL, getChatSessionOrigin } from ".";

const OLD_ID = "11111111-2222-7333-8444-000000000006";
// The head server/internal/chatiterate.OriginOf returns.
const head =
  `${CHAT_ITERATION_CARRYOVER_LABEL}\n从「Mika（续 6）」迭代而来（手动迭代）。旧对话已归档为只读历史，这里是最近的对话和未结事项，接着做即可；不要重复已经完成的事。\n\n` +
  `## 来源\n- 原 chat：「Mika（续 6）」（${OLD_ID}），已归档\n- 原对话里还在排队的 1 轮已移到这里，它们的消息在这条之后\n\n`;

let calls: { method: string; url: string; headers: unknown }[] = [];

function serve(body: unknown) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      calls.push({ method: init.method ?? "GET", url, headers: init.headers });
      return Response.json(body);
    }),
  );
}

beforeEach(() => setApiInstance(new ApiClient("https://api.example.test")));
afterEach(() => vi.unstubAllGlobals());

describe("getChatSessionOrigin", () => {
  it("reads where a continued chat came from", async () => {
    serve({ origin: { message_id: "m-1", head, owner_replied: false } });
    await expect(getChatSessionOrigin("ws-1", "new-1")).resolves.toEqual({
      fromSessionId: OLD_ID,
      fromTitle: "Mika（续 6）",
      reason: "手动迭代",
      movedTurns: 1,
      messageId: "m-1",
      ownerReplied: false,
    });
    expect(calls[0]?.method).toBe("GET");
    expect(calls[0]?.url).toBe("https://api.example.test/api/chat/sessions/new-1/iteration-origin");
  });

  it("is null for a chat that was not continued", async () => {
    serve({ origin: null });
    await expect(getChatSessionOrigin("ws-1", "chat-1")).resolves.toBeNull();
  });

  it("degrades malformed answers instead of failing", async () => {
    serve({ origin: "yes" });
    await expect(getChatSessionOrigin("ws-1", "new-1")).resolves.toBeNull();
    serve({});
    await expect(getChatSessionOrigin("ws-1", "new-1")).resolves.toBeNull();
    serve({ origin: { message_id: "m-1", head: "not a carryover" } });
    await expect(getChatSessionOrigin("ws-1", "new-1")).resolves.toBeNull();
    serve({ origin: { head, owner_replied: "no" } });
    await expect(getChatSessionOrigin("ws-1", "new-1")).resolves.toMatchObject({ messageId: "", ownerReplied: false });
  });
});
