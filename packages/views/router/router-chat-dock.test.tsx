// Added by the mouse9527/multica fork: one region above the input of a Super Agent chat (M-732).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import type { OwnerTodoBook } from "@multica/core/router";
import { RouterChatDock } from "./router-chat-dock";

const state = vi.hoisted(() => ({
  flags: new Set<string>(),
  superAgent: false,
  book: undefined as OwnerTodoBook | undefined,
  bars: [] as { sessionId: string | null | undefined; agentName: string | null | undefined }[],
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({ useFeatureEnabled: (key: string) => state.flags.has(key) }));
vi.mock("@multica/core/router", () => ({
  OWNER_TODO_FLAG: "owner_todo_v1",
  ROUTER_CHAT_FLAG: "router_chat",
  useOwnerTodoBook: (_ws: string, _chat: string, { enabled }: { enabled: boolean }) => ({
    data: enabled ? state.book : undefined,
  }),
}));
vi.mock("./router-chat-marker", () => ({
  useRouterChatSummary: (chatId: string) =>
    state.superAgent ? { chat_session_id: chatId, scopes: [], paused_reasons: [] } : null,
}));
// The to-do bar and pending events have their own tests.
vi.mock("./router-chat-pending", () => ({
  RouterChatPendingBar: (props: { sessionId: string | null | undefined; agentName?: string | null }) => {
    state.bars.push({ sessionId: props.sessionId, agentName: props.agentName });
    return <div data-testid="bars" />;
  },
}));

beforeEach(() => {
  state.flags = new Set();
  state.superAgent = false;
  state.book = undefined;
  state.bars = [];
});

function dock(sessionId: string | null = "chat-1") {
  return render(
    <RouterChatDock
      sessionId={sessionId}
      agentName="Mika"
      wakeup={<div data-testid="wakeup" />}
      queue={<div data-testid="queue" />}
    />,
  );
}

/** The test ids of the container's children, in order. */
function order(el: Element) {
  return [...el.children].map((c) => c.getAttribute("data-testid") ?? c.getAttribute("data-slot"));
}

describe("the region above a Super Agent chat's input", () => {
  it("leaves the strip and the queue as upstream while the fork's flags are off", () => {
    state.superAgent = true;
    const { container } = dock();
    expect(order(container)).toEqual(["wakeup", "queue"]);
    expect(state.bars).toEqual([]);
  });

  it("leaves them as upstream in a chat that is neither a Super Agent nor has the book", () => {
    state.flags = new Set(["router_chat", "owner_todo_v1"]);
    state.book = { enabled: false, book_rules: false, chat_active: true, todos: [] };
    const { container } = dock();
    expect(order(container)).toEqual(["wakeup", "queue"]);
    expect(container.querySelector('[data-slot="router-chat-dock"]')).toBeNull();
  });

  it("puts the strip, the fork's bars and the queue in one region in the input's column", () => {
    state.flags = new Set(["router_chat", "owner_todo_v1"]);
    state.superAgent = true;
    const { container } = dock();
    const region = container.querySelector('[data-slot="router-chat-dock"]');
    expect(region).not.toBeNull();
    expect(order(container)).toEqual(["router-chat-dock"]);
    const column = region!.firstElementChild!;
    expect(order(column)).toEqual(["wakeup", "bars", "queue"]);
    // The column scrolls inside the region's height cap.
    expect(region!.className).toMatch(/max-h-/);
    expect(column.className).toMatch(/overflow-y-auto/);
    expect(state.bars.at(-1)).toEqual({ sessionId: "chat-1", agentName: "Mika" });
  });

  it("docks a pilot chat with the book that is not a Super Agent chat", () => {
    state.flags = new Set(["owner_todo_v1"]);
    state.book = { enabled: true, book_rules: false, chat_active: true, todos: [] };
    const { container } = dock();
    expect(container.querySelector('[data-slot="router-chat-dock"]')).not.toBeNull();
  });

  it("leaves a new chat without a session as upstream", () => {
    state.flags = new Set(["router_chat", "owner_todo_v1"]);
    state.superAgent = true;
    const { container } = dock(null);
    expect(order(container)).toEqual(["wakeup", "queue"]);
  });
});
