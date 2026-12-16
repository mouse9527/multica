// Added by the mouse9527/multica fork: one region above the input of a Super Agent chat (M-732), dragged between three heights (M-938).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen } from "@testing-library/react";
import type { OwnerTodoBook } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { RouterChatDock } from "./router-chat-dock";
import { DOCK_SNAP_STORAGE_KEY } from "./router-chat-dock-snap";

const state = vi.hoisted(() => ({
  flags: new Set<string>(),
  superAgent: false,
  book: undefined as OwnerTodoBook | undefined,
  bars: [] as { sessionId: string | null | undefined; agentName: string | null | undefined }[],
  keyboard: null as { occludedBottom: number; viewportHeight: number } | null,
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
vi.mock("../chat/components/use-visual-viewport-keyboard", () => ({
  useVisualViewportKeyboard: () => state.keyboard,
}));
// The to-do bar and pending events have their own tests; the stand-in shows
// whether the region tells them it is full screen.
vi.mock("./router-chat-pending", async () => {
  const { useDockFull } = await import("./router-chat-dock-snap");
  return {
    RouterChatPendingBar: (props: { sessionId: string | null | undefined; agentName?: string | null }) => {
      state.bars.push({ sessionId: props.sessionId, agentName: props.agentName });
      return <div data-testid="bars" data-full={String(useDockFull())} />;
    },
  };
});

beforeEach(() => {
  state.flags = new Set();
  state.superAgent = false;
  state.book = undefined;
  state.bars = [];
  state.keyboard = null;
  localStorage.clear();
});

function dock(sessionId: string | null = "chat-1") {
  return renderWithI18n(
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
    const column = region!.querySelector("[data-dock-column]")!;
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

/** A Super Agent chat's region, docked. */
function docked(sessionId = "chat-1") {
  state.flags = new Set(["router_chat", "owner_todo_v1"]);
  state.superAgent = true;
  const view = dock(sessionId);
  return { ...view, region: () => view.container.querySelector<HTMLElement>('[data-slot="router-chat-dock"]')! };
}

const handle = () => screen.getByRole("separator", { name: en.dock.handle });
const fullButton = () => screen.getByRole("button", { name: en.dock.full });
const restoreButton = () => screen.getByRole("button", { name: en.dock.restore });

/**
 * Lays the region out as a browser would: it is startPx tall and can grow to
 * fullPx, the conversation column it sits in having nothing else that holds
 * its height.
 */
function layout(region: HTMLElement, startPx: number, fullPx: number) {
  Object.defineProperty(region, "offsetHeight", { configurable: true, value: startPx });
  Object.defineProperty(region.parentElement!, "clientHeight", { configurable: true, value: fullPx });
}

// jsdom's PointerEvent support is inconsistent; MouseEvent carries clientY and
// React dispatches by event type, so the handlers receive what they need.
function pointer(type: string, clientY: number) {
  act(() => {
    handle().dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, clientY }));
  });
}

describe("the region's three heights (M-938)", () => {
  it("starts at half with a handle on its top edge and a full screen button", () => {
    const { region } = docked();
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    expect(handle()).toHaveAttribute("aria-valuetext", en.dock.snap_half);
    expect(handle()).toHaveAttribute("tabindex", "0");
    // The handle is the only part that takes a drag; the list keeps its own scroll.
    expect(handle().className).toMatch(/touch-none/);
    expect(region().querySelector("[data-dock-column]")!.className).not.toMatch(/touch-none/);
    expect(fullButton()).toBeInTheDocument();
  });

  it("goes full screen from the button, tells the bars, and comes back with the button or Esc", () => {
    const { region } = docked();
    fireEvent.click(fullButton());
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(screen.getByTestId("bars")).toHaveAttribute("data-full", "true");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("full");

    fireEvent.click(restoreButton());
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    expect(screen.getByTestId("bars")).toHaveAttribute("data-full", "false");

    fireEvent.click(fullButton());
    fireEvent.keyDown(document, { key: "Escape" });
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("half");
  });

  it("restores to the height it went full screen from", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "collapsed");
    const { region } = docked();
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
    fireEvent.click(fullButton());
    fireEvent.keyDown(document, { key: "Escape" });
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("leaves an Esc that something above it took, and does nothing with Esc unless full screen", () => {
    const { region } = docked();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(region()).toHaveAttribute("data-dock-snap", "half");

    fireEvent.click(fullButton());
    const taken = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true });
    taken.preventDefault();
    act(() => {
      document.dispatchEvent(taken);
    });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });

  it("remembers the height for the next chat and the next visit", () => {
    const first = docked("chat-1");
    fireEvent.click(fullButton());
    first.unmount();
    const { region } = docked("chat-2");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    // Restoring from a kept full screen goes to half.
    fireEvent.click(restoreButton());
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("follows a drag on the handle and snaps to the nearest height on release", () => {
    const { region } = docked();
    layout(region(), 300, 800);

    // Up 400px from 300px: the region follows to 700px, and lands full.
    pointer("pointerdown", 500);
    pointer("pointermove", 100);
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    expect(region().style.height).toBe("700px");
    pointer("pointerup", 100);
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    expect(region().style.height).toBe("");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("full");

    // Down to 120px from full: nearest collapsed.
    layout(region(), 800, 800);
    pointer("pointerdown", 100);
    pointer("pointermove", 780);
    pointer("pointerup", 780);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");

    // Up to 420px from collapsed: nearest half.
    layout(region(), 84, 800);
    pointer("pointerdown", 700);
    pointer("pointermove", 364);
    pointer("pointerup", 364);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("keeps a drag within the column and the collapsed line", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", 500);
    pointer("pointermove", -900);
    expect(region().style.height).toBe("800px");
    pointer("pointermove", 1400);
    expect(region().style.height).toBe("84px");
    pointer("pointerup", 1400);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("keeps its height after a press that does not move, or a drag the browser cancels", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", 500);
    pointer("pointermove", 498);
    pointer("pointerup", 498);
    expect(region()).toHaveAttribute("data-dock-snap", "half");

    pointer("pointerdown", 500);
    pointer("pointermove", 100);
    pointer("pointercancel", 100);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    expect(region().style.height).toBe("");
  });

  it("moves a step with the arrow keys on the handle, and to either end with Home and End", () => {
    const { region } = docked();
    fireEvent.keyDown(handle(), { key: "ArrowUp" });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(handle()).toHaveAttribute("aria-valuetext", en.dock.snap_full);
    expect(restoreButton()).toHaveAttribute("aria-keyshortcuts", "Escape");
    fireEvent.keyDown(handle(), { key: "ArrowDown" });
    fireEvent.keyDown(handle(), { key: "ArrowDown" });
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
    expect(handle()).toHaveAttribute("aria-valuenow", "0");
    fireEvent.keyDown(handle(), { key: "End" });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    fireEvent.keyDown(handle(), { key: "Home" });
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("keeps within the visible height while the soft keyboard is up", () => {
    state.keyboard = { occludedBottom: 300, viewportHeight: 400 };
    const { region } = docked();
    const cap = () => region().style.getPropertyValue("--dock-keyboard-cap");
    expect(cap()).toBe("240px");
    expect(region().className).toContain("max-h-[min(50%,var(--dock-keyboard-cap))]");
    fireEvent.click(fullButton());
    expect(cap()).toBe("240px");
    expect(region().className).toContain("max-h-(--dock-keyboard-cap)");
    // Collapsed is already one line: nothing to give up.
    fireEvent.keyDown(handle(), { key: "Home" });
    expect(cap()).toBe("");
    expect(region().className).not.toContain("--dock-keyboard-cap");
  });
});
