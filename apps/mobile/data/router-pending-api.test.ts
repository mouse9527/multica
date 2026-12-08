// @vitest-environment node
// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { api } from "./api";

vi.hoisted(() => {
  process.env.EXPO_PUBLIC_API_URL = "https://api.example.test";
});

vi.mock("@/data/workspace-store", () => ({ getCurrentSlug: () => null }));

describe("api router pending", () => {
  beforeEach(() => {
    vi.spyOn(console, "log").mockImplementation(() => {});
    vi.spyOn(console, "warn").mockImplementation(() => {});
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("reads the chat's pending events with defaults", async () => {
    const fetchMock = vi.fn(async () =>
      Response.json({ chat_session_id: "c1", count: 2, events: [{ id: "e1" }], due_at: null }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const got = await api.getRouterChatPending("c1");
    expect(fetchMock).toHaveBeenCalledExactlyOnceWith(
      "https://api.example.test/api/router/chats/c1/pending",
      expect.any(Object),
    );
    expect(got.count).toBe(2);
    expect(got.events[0]).toMatchObject({ id: "e1", kind: "", actor_name: "" });
  });

  it("reads a server without Super Agent chats (404) as nothing pending", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({ error: "not found" }, { status: 404 })));
    await expect(api.getRouterChatPending("c1")).resolves.toMatchObject({ count: 0, events: [], estimated_at: null });
  });

  it("reads a malformed answer as nothing pending", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => Response.json({ count: "two" })));
    await expect(api.getRouterChatPending("c1")).resolves.toMatchObject({ count: 0, events: [] });
  });

  it("posts send-now and rejects a malformed answer", async () => {
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) =>
      Response.json({ dispatched: 1, pending: { chat_session_id: "c1", count: 0, events: [] } }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await expect(api.sendRouterChatPending("c1")).resolves.toMatchObject({ dispatched: 1, pending: { count: 0 } });
    expect(fetchMock.mock.calls[0]?.[0]).toBe("https://api.example.test/api/router/chats/c1/pending/send");
    expect(fetchMock.mock.calls[0]?.[1]?.method).toBe("POST");

    vi.stubGlobal("fetch", vi.fn(async () => Response.json({ dispatched: "yes" })));
    await expect(api.sendRouterChatPending("c1")).rejects.toThrow(/invalid/);
  });
});
