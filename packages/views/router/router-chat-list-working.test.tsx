// Added by the mouse9527/multica fork: the chat list's working indicator (M-363).
// Modified for the mouse9527/multica fork: motion and one sync per workspace (M-366).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { useAppearanceStore } from "@multica/core/appearance";
import { routerKeys, type RouterChatWorking, type RouterWorkingIssue } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import { RouterChatListMarker } from "./router-chat-marker";
import { RouterChatListWorkingSync } from "./router-chat-list-working";

const state = vi.hoisted(() => ({
  flags: { router_chat: true, router_chat_working: true } as Record<string, boolean>,
  chats: [] as unknown[],
  syncs: [] as { enabled: boolean; projectIds: readonly string[] }[],
  following: 0,
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({
  useFeatureEnabled: (key: string) => state.flags[key] ?? false,
}));
vi.mock("@multica/core/api", async (original) => ({
  ...(await original<typeof import("@multica/core/api")>()),
  api: { request: vi.fn() },
}));
// The sync's event handling is covered in core (chats-working.test.tsx);
// here it only records what it is asked to follow.
vi.mock("@multica/core/router", async (original) => {
  const { useEffect } = await import("react");
  return {
    ...(await original<typeof import("@multica/core/router")>()),
    useRouterChatsWorking: (_ws: string, opts: { enabled: boolean; projectIds: readonly string[] }) => {
      state.syncs.push(opts);
      // Counts the syncs that follow the events now.
      useEffect(() => {
        state.following++;
        return () => {
          state.following--;
        };
      }, []);
    },
  };
});
vi.mock("../agents/components/agent-avatar-stack", () => ({
  AgentAvatarStack: ({ agentIds }: { agentIds: string[] }) => <span data-testid="agent-stack">{agentIds.join(",")}</span>,
}));

const request = vi.mocked(api.request);

function routerChat(id: string, projectIds: string[] = ["proj-1"]) {
  return {
    chat_session_id: id,
    paused_reasons: [],
    scopes: projectIds.map((scopeId, i) => ({
      subscription_id: `sub-${id}-${i}`,
      scope_type: "project",
      scope_id: scopeId,
      name: "multica",
      identifier: "",
      visible: true,
      paused_reason: null,
    })),
  };
}

function issue(id: string, agents: [string, string][]): RouterWorkingIssue {
  return {
    issue_id: id,
    identifier: `M-${id}`,
    title: `Issue ${id}`,
    status: "in_progress",
    runs: agents.map(([agentId, name], i) => ({
      task_id: `${id}-t${i}`,
      agent_id: agentId,
      agent_name: name,
      status: "running",
      started_at: "2026-11-30T00:00:00Z",
    })),
  };
}

function show(ui: React.ReactElement, working?: RouterChatWorking[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  if (working) qc.setQueryData(routerKeys.chatsWorking("ws-1"), working);
  renderWithI18n(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
  return qc;
}

beforeEach(() => {
  vi.clearAllMocks();
  state.flags = { router_chat: true, router_chat_working: true };
  state.chats = [];
  state.syncs = [];
  state.following = 0;
  request.mockImplementation(async (path: string) => {
    if (path === "/api/router/chats") return { chats: state.chats };
    return undefined;
  });
});

describe("working indicator in the chat list", () => {
  it("shows the agents at work and the issue count on a Super Agent chat with runs", async () => {
    state.chats = [routerChat("chat-1")];
    show(<RouterChatListMarker sessionId="chat-1" />, [
      { chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"], ["a2", "Reviewer"]]), issue("i2", [["a1", "Builder"]])] },
    ]);
    const indicator = await screen.findByRole("img", { name: "Agents at work: Builder, Reviewer · Issues: 2" });
    expect(indicator).toHaveAttribute("data-router-working", "2");
    expect(screen.getByTestId("agent-stack")).toHaveTextContent("a1,a2");
  });

  it("shows nothing on a Super Agent chat no agent is working for", async () => {
    state.chats = [routerChat("chat-1"), routerChat("chat-2")];
    show(<RouterChatListMarker sessionId="chat-1" />, [{ chat_session_id: "chat-2", issues: [issue("i1", [["a1", "Builder"]])] }]);
    await screen.findByRole("img", { name: /^Super Agent/ });
    expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument();
  });

  it("shows nothing on a chat that is not a Super Agent chat", async () => {
    state.chats = [routerChat("chat-1")];
    show(<RouterChatListMarker sessionId="chat-9" />, [{ chat_session_id: "chat-9", issues: [issue("i1", [["a1", "Builder"]])] }]);
    await waitFor(() => expect(request).toHaveBeenCalledWith("/api/router/chats", expect.anything()));
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
  });

  it("shows nothing while router_chat_working is off", async () => {
    state.flags.router_chat_working = false;
    state.chats = [routerChat("chat-1")];
    show(<RouterChatListMarker sessionId="chat-1" />, [{ chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]])] }]);
    await screen.findByRole("img", { name: /^Super Agent/ });
    expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument();
  });

  it("updates as the shared list changes, as run events change it", async () => {
    state.chats = [routerChat("chat-1")];
    const qc = show(<RouterChatListMarker sessionId="chat-1" />, []);
    await screen.findByRole("img", { name: /^Super Agent/ });
    expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument();

    // A run starts in the chat's scopes.
    act(() => {
      qc.setQueryData(routerKeys.chatsWorking("ws-1"), [{ chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]])] }]);
    });
    expect(await screen.findByRole("img", { name: "Agents at work: Builder · Issues: 1" })).toBeInTheDocument();

    // It ends.
    act(() => {
      qc.setQueryData(routerKeys.chatsWorking("ws-1"), []);
    });
    await waitFor(() => expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument());
  });

  it("shows nothing until the list has been read", async () => {
    state.chats = [routerChat("chat-1")];
    const qc = show(<RouterChatListMarker sessionId="chat-1" />);
    await screen.findByRole("img", { name: /^Super Agent/ });
    expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument();
    act(() => {
      qc.setQueryData(routerKeys.chatsWorking("ws-1"), [{ chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]])] }]);
    });
    expect(await screen.findByRole("img", { name: "Agents at work: Builder · Issues: 1" })).toBeInTheDocument();
  });

  it("keeps what it showed while it leaves", async () => {
    state.chats = [routerChat("chat-1")];
    const qc = show(<RouterChatListMarker sessionId="chat-1" />, [
      { chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]]), issue("i2", [["a1", "Builder"]])] },
    ]);
    await screen.findByRole("img", { name: "Agents at work: Builder · Issues: 2" });
    act(() => {
      qc.setQueryData(routerKeys.chatsWorking("ws-1"), []);
    });
    // The cache notifies its readers asynchronously. While it leaves, the
    // indicator still reads as it did, and takes no input.
    await waitFor(() =>
      expect(screen.getByRole("img", { name: "Agents at work: Builder · Issues: 2" }).closest("[inert]")).not.toBeNull(),
    );
    await waitFor(() => expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument());
  });

  it("comes and goes at once with reduced motion", async () => {
    useAppearanceStore.getState().set({ reduceMotion: true });
    try {
      state.chats = [routerChat("chat-1")];
      const qc = show(<RouterChatListMarker sessionId="chat-1" />, []);
      await screen.findByRole("img", { name: /^Super Agent/ });
      act(() => {
        qc.setQueryData(routerKeys.chatsWorking("ws-1"), [{ chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]])] }]);
      });
      const indicator = await screen.findByRole("img", { name: "Agents at work: Builder · Issues: 1" });
      // No entry: it starts at full opacity rather than fading in.
      expect(indicator.closest<HTMLElement>("[data-router-working-motion]")?.style.opacity).not.toBe("0");
      act(() => {
        qc.setQueryData(routerKeys.chatsWorking("ws-1"), []);
      });
      // A duration of 0 lands on Motion's next frame, well before the 100ms
      // exit would end.
      await waitFor(() => expect(screen.queryByRole("img", { name: /^Agents at work/ })).not.toBeInTheDocument(), {
        timeout: 100,
      });
    } finally {
      useAppearanceStore.getState().reset();
    }
  });

  it("follows a count that changes right after it mounts with reduced motion, never showing the old width", async () => {
    // The content is as wide as its count, and resizes are reported as they
    // happen: what a browser does, which jsdom does not.
    const contentWidth = (el: Element) => {
      const n = el.querySelector("[data-router-working]")?.getAttribute("data-router-working");
      return n ? 30 + 13 * Number(n) : 0;
    };
    const observers = new Set<{ el: Element; cb: ResizeObserverCallback }>();
    const RealResizeObserver = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class {
      private entries: { el: Element; cb: ResizeObserverCallback }[] = [];
      constructor(private cb: ResizeObserverCallback) {}
      observe(el: Element) {
        const o = { el, cb: this.cb };
        this.entries.push(o);
        observers.add(o);
      }
      unobserve() {}
      disconnect() {
        this.entries.forEach((o) => observers.delete(o));
      }
    } as unknown as typeof ResizeObserver;
    const offsetWidth = vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(function (this: HTMLElement) {
      return contentWidth(this);
    });
    useAppearanceStore.getState().set({ reduceMotion: true });
    try {
      state.chats = [routerChat("chat-1")];
      const qc = show(<RouterChatListMarker sessionId="chat-1" />, [
        { chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]]), issue("i2", [["a1", "Builder"]])] },
      ]);
      const indicator = await screen.findByRole("img", { name: "Agents at work: Builder · Issues: 2" });
      const box = indicator.closest<HTMLElement>("[data-router-working-motion]")!;
      // Every width the indicator is given from here on.
      const widths: string[] = [box.style.width];
      const record = new MutationObserver(() => widths.push(box.style.width));
      record.observe(box, { attributes: true, attributeFilter: ["style"] });

      // Right after it mounts, the next read has one issue fewer.
      act(() => {
        qc.setQueryData(routerKeys.chatsWorking("ws-1"), [
          { chat_session_id: "chat-1", issues: [issue("i1", [["a1", "Builder"]])] },
        ]);
      });
      await screen.findByRole("img", { name: "Agents at work: Builder · Issues: 1" });
      act(() => {
        observers.forEach(({ el, cb }) =>
          cb(
            [{ target: el, borderBoxSize: [{ inlineSize: contentWidth(el), blockSize: 16 }] } as unknown as ResizeObserverEntry],
            {} as ResizeObserver,
          ),
        );
      });
      // Let Motion's frames run.
      await act(() => new Promise((resolve) => setTimeout(resolve, 100)));
      record.disconnect();

      // The indicator follows its content as it changes; it is never held at
      // a measured width, so it cannot show the old one (56px) for a frame.
      expect(widths.filter((w) => w !== "" && w !== "auto")).toEqual([]);
      expect(box.style.width === "" || box.style.width === "auto").toBe(true);
    } finally {
      useAppearanceStore.getState().reset();
      offsetWidth.mockRestore();
      globalThis.ResizeObserver = RealResizeObserver;
    }
  });
});

describe("RouterChatListWorkingSync", () => {
  it("follows every Super Agent chat's project scopes, once each", async () => {
    state.chats = [routerChat("chat-1", ["proj-1", "proj-2"]), routerChat("chat-2", ["proj-1"])];
    show(<RouterChatListWorkingSync />);
    await waitFor(() => expect(state.syncs.at(-1)).toEqual({ enabled: true, projectIds: ["proj-1", "proj-2"] }));
  });

  it("stays idle while the member has no Super Agent chat", async () => {
    show(<RouterChatListWorkingSync />);
    await waitFor(() => expect(request).toHaveBeenCalledWith("/api/router/chats", expect.anything()));
    expect(state.syncs.every((s) => !s.enabled)).toBe(true);
  });

  it("follows the events once while two lists are on screen, and hands over when one goes", async () => {
    state.chats = [routerChat("chat-1")];
    function TwoLists() {
      const [first, setFirst] = useState(true);
      return (
        <>
          <button type="button" onClick={() => setFirst(false)}>
            close first
          </button>
          {first && <RouterChatListWorkingSync />}
          <RouterChatListWorkingSync />
        </>
      );
    }
    show(<TwoLists />);
    await waitFor(() => expect(state.syncs.at(-1)?.enabled).toBe(true));
    expect(state.following).toBe(1);

    fireEvent.click(screen.getByRole("button", { name: "close first" }));
    await waitFor(() => expect(state.following).toBe(1));
    expect(state.syncs.at(-1)).toEqual({ enabled: true, projectIds: ["proj-1"] });
  });

  it("is not mounted while either flag is off", () => {
    state.flags.router_chat_working = false;
    show(<RouterChatListWorkingSync />);
    state.flags = { router_chat: false, router_chat_working: true };
    show(<RouterChatListWorkingSync />);
    expect(state.syncs).toEqual([]);
    expect(request).not.toHaveBeenCalled();
  });
});
