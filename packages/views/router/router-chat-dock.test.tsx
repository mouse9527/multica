// Added by the mouse9527/multica fork: one region above the input of a Super Agent chat (M-732), dragged between three heights (M-938), never sideways (M-946), by its top line (M-952), never put away by a pull in the list, back at half when a to-do comes (M-1094).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen } from "@testing-library/react";
import type { OwnerTodoBook } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { RouterChatDock } from "./router-chat-dock";
import { DOCK_CHATS_STORAGE_KEY, DOCK_SNAP_STORAGE_KEY } from "./router-chat-dock-snap";

const state = vi.hoisted(() => ({
  flags: new Set<string>(),
  /** undefined: the list of Super Agent chats is not read yet. */
  superAgent: false as boolean | undefined,
  book: undefined as OwnerTodoBook | undefined,
  bars: [] as { sessionId: string | null | undefined; agentName: string | null | undefined }[],
  keyboard: null as { occludedBottom: number; viewportHeight: number } | null,
  empty: false,
  field: false,
  /** The bars have the to-do bar's summary row. */
  row: false,
  /** The chats whose book was read. */
  read: new Set<string>(),
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({ useFeatureEnabled: (key: string) => state.flags.has(key) }));
vi.mock("@multica/core/router", () => ({
  OWNER_TODO_FLAG: "owner_todo_v1",
  ROUTER_CHAT_FLAG: "router_chat",
  useOwnerTodoBook: (_ws: string, chat: string, { enabled }: { enabled: boolean }) => {
    if (enabled) state.read.add(chat);
    return { data: enabled ? state.book : undefined };
  },
}));
vi.mock("./router-chat-marker", () => ({
  useIsRouterChat: () => state.superAgent,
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
      const full = useDockFull();
      state.bars.push({ sessionId: props.sessionId, agentName: props.agentName });
      if (state.empty) return null;
      return (
        <div data-testid="bars" data-full={String(full)}>
          {state.row ? <button type="button" data-testid="row" data-owner-todo-summary /> : null}
          {state.field ? <textarea data-testid="field" /> : null}
        </div>
      );
    },
  };
});

beforeEach(() => {
  state.flags = new Set();
  state.superAgent = false;
  state.book = undefined;
  state.bars = [];
  state.keyboard = null;
  state.empty = false;
  state.field = false;
  state.row = false;
  state.read = new Set();
  localStorage.clear();
});

function dock(sessionId: string | null = "chat-1") {
  return renderWithI18n(
    <RouterChatDock
      sessionId={sessionId}
      agentName="Mika"
      wakeup={state.empty ? null : <div data-testid="wakeup" />}
      queue={state.empty ? null : <div data-testid="queue" />}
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
    // The column scrolls inside the region's height cap, never sideways:
    // long words and hashes break to its width.
    expect(region!.className).toMatch(/max-h-/);
    expect(region!.className).toMatch(/\bmin-w-0\b/);
    expect(column.className).toMatch(/overflow-y-auto/);
    expect(column.className).toMatch(/overflow-x-hidden/);
    expect(column.className).toMatch(/wrap-anywhere/);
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

/** The region of a chat that has the to-do book without being a Super Agent's: a pull in its list still moves it. */
function dockedPilot() {
  state.flags = new Set(["router_chat", "owner_todo_v1"]);
  state.book = { enabled: true, book_rules: false, chat_active: true, todos: [] };
  const view = dock();
  return { ...view, region: () => view.container.querySelector<HTMLElement>('[data-slot="router-chat-dock"]')! };
}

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

/** Where the region's top edge is laid out; its top line is TOP..TOP + 48. */
const TOP = 400;
/** A press on the region's top line. */
const LINE = TOP + 20;
/** A press in the list, below the top line. */
const LIST = TOP + 100;

/**
 * Lays the region out as a browser would: it is startPx tall, its top edge
 * at top (unless the test lays it out itself), and can grow to fullPx, the
 * conversation column it sits in having nothing else that holds its height.
 */
function layout(region: HTMLElement, startPx: number, fullPx: number, top: number | null = TOP) {
  Object.defineProperty(region, "offsetHeight", { configurable: true, value: startPx });
  Object.defineProperty(region.parentElement!, "clientHeight", { configurable: true, value: fullPx });
  if (top === null) return;
  Object.defineProperty(region, "getBoundingClientRect", {
    configurable: true,
    value: () => ({ top, bottom: top + startPx, left: 0, right: 0, width: 0, height: startPx, x: 0, y: top, toJSON: () => ({}) }),
  });
}

// jsdom's PointerEvent support is inconsistent; MouseEvent carries clientY and
// buttons, and React and the window listeners dispatch by event type, so the
// handlers receive what they need. The button is held until pointerup unless
// told otherwise.
function pointerOn(el: Element | Window, type: string, clientY: number, pointerType = "mouse", buttons = type === "pointerup" ? 0 : 1) {
  const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientY, buttons });
  Object.defineProperty(event, "pointerType", { value: pointerType });
  act(() => {
    el.dispatchEvent(event);
  });
  return event;
}

/** A mouse on what the region holds. */
function pointer(type: string, clientY: number) {
  pointerOn(screen.getByTestId("bars"), type, clientY);
}

describe("the region's three heights (M-938)", () => {
  it("starts at half with no handle or button in view; the keyboard's are unseen until focused", () => {
    const { region } = docked();
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    expect(region().querySelector("[data-dock-top-row]")).toBeNull();
    const keys = region().querySelector("[data-dock-keys]")!;
    expect(keys.className).toMatch(/(^|\s)sr-only(\s|$)/);
    expect(keys.className).toContain("has-[:focus-visible]:not-sr-only");
    expect(keys).toContainElement(handle());
    expect(keys).toContainElement(fullButton());
    expect(handle()).toHaveAttribute("aria-valuetext", en.dock.snap_half);
    expect(handle()).toHaveAttribute("tabindex", "0");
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

  it("follows a drag on the top line and snaps to the nearest height on release", () => {
    const { region } = docked();
    layout(region(), 300, 800);

    // Up 400px from 300px: the region follows to 700px, and lands full.
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE - 400);
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    expect(region().className).toMatch(/\bselect-none\b/);
    expect(region().style.height).toBe("700px");
    pointer("pointerup", LINE - 400);
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    expect(region().style.height).toBe("");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("full");

    // Down to 120px from full: nearest collapsed.
    layout(region(), 800, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE + 680);
    pointer("pointerup", LINE + 680);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");

    // Up to 420px from collapsed: nearest half.
    layout(region(), 56, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE - 364);
    pointer("pointerup", LINE - 364);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("keeps a drag within the column and the collapsed line", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE - 1400);
    expect(region().style.height).toBe("800px");
    pointer("pointermove", LINE + 900);
    expect(region().style.height).toBe("56px");
    pointer("pointerup", LINE + 900);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("keeps its height after a press that does not move, or a drag the browser cancels", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE - 2);
    pointer("pointerup", LINE - 2);
    expect(region()).toHaveAttribute("data-dock-snap", "half");

    pointer("pointerdown", LINE);
    pointer("pointermove", LINE - 400);
    pointer("pointercancel", LINE - 400);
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

  it("lands collapsed when pulled down from a half as short as collapsed", () => {
    // Only a folded bar: half is one line tall, so the height cannot follow the pull.
    const { region } = docked();
    layout(region(), 56, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE + 200);
    expect(region().style.height).toBe("56px");
    pointer("pointerup", LINE + 200);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("ignores Esc while the region is hidden for having nothing in it, keeping full screen", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    state.empty = true;
    const { region } = docked();
    expect(region().querySelector("[data-dock-column]")).toBeEmptyDOMElement();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("full");
  });
});

const listOf = (region: HTMLElement) => region.querySelector<HTMLElement>("[data-dock-column]")!;

/** A finger's move as the browser reports it to touch listeners. */
function touchMove(el: Element, clientY: number) {
  const event = new Event("touchmove", { bubbles: true, cancelable: true });
  Object.defineProperty(event, "touches", { value: [{ clientY }] });
  act(() => {
    el.dispatchEvent(event);
  });
  return event;
}

describe("dragging the region by its top line (M-952)", () => {
  it("leaves the list to scroll under a finger at every height", () => {
    for (const snap of ["collapsed", "half", "full"] as const) {
      localStorage.setItem(DOCK_SNAP_STORAGE_KEY, snap);
      const view = docked();
      expect(view.region().className).not.toMatch(/\btouch-none\b/);
      expect(listOf(view.region()).className).not.toMatch(/\btouch-none\b/);
      view.unmount();
    }
  });

  it.each([
    ["a Super Agent chat", docked, 0],
    ["a chat that only has the book, however far its list is scrolled", dockedPilot, 120],
  ])("takes a finger on the top line at every height, in %s", (_name, open, scrollTop) => {
    const { region } = open();
    layout(region(), 300, 800);
    Object.defineProperty(listOf(region()), "scrollTop", { configurable: true, value: scrollTop });
    const bars = screen.getByTestId("bars");
    // Half: up 400px goes full.
    pointerOn(bars, "pointerdown", LINE, "touch");
    pointerOn(bars, "pointermove", LINE - 400, "touch");
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    expect(region().style.height).toBe("700px");
    pointerOn(bars, "pointerup", LINE - 400, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    // Full: up again follows (and stays full); down 60px goes back a step.
    layout(region(), 800, 800);
    pointerOn(bars, "pointerdown", LINE, "touch");
    pointerOn(bars, "pointermove", LINE - 100, "touch");
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    pointerOn(bars, "pointerup", LINE - 100, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    pointerOn(bars, "pointerdown", LINE, "touch");
    pointerOn(bars, "pointermove", LINE + 60, "touch");
    pointerOn(bars, "pointerup", LINE + 60, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("leaves a finger going up in the list to the list, at half and at full", () => {
    for (const snap of ["half", "full"] as const) {
      localStorage.setItem(DOCK_SNAP_STORAGE_KEY, snap);
      const view = docked();
      layout(view.region(), snap === "full" ? 800 : 300, 800);
      const bars = screen.getByTestId("bars");
      pointerOn(bars, "pointerdown", LIST, "touch");
      pointerOn(bars, "pointermove", LIST - 100, "touch");
      // Coming back down in the same press is still the list's.
      pointerOn(bars, "pointermove", LIST + 200, "touch");
      expect(view.region()).not.toHaveAttribute("data-dock-dragging");
      pointerOn(bars, "pointerup", LIST + 200, "touch");
      expect(view.region()).toHaveAttribute("data-dock-snap", snap);
      view.unmount();
    }
  });

  it("follows a mouse flung off the region and let go over the conversation", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", LINE);
    // The first move is already above the region, over the conversation.
    pointerOn(document.body, "pointermove", LINE - 400);
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    expect(region().style.height).toBe("700px");
    pointerOn(document.body, "pointerup", LINE - 400);
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    // Coming back over the region with no button held drags nothing.
    pointerOn(screen.getByTestId("bars"), "pointermove", LINE + 300, "mouse", 0);
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });

  it("drops a mouse drag whose release it never saw", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE - 100);
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    // Let go outside the window: the next move has no button held.
    pointerOn(window, "pointermove", LINE - 300, "mouse", 0);
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    expect(region().style.height).toBe("");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    pointer("pointermove", LINE - 400);
    expect(region()).not.toHaveAttribute("data-dock-dragging");
  });

  it("comes down one step at most when pulled down from the top of the list, in a chat that only has the book", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const { region } = dockedPilot();
    layout(region(), 800, 800);
    const bars = screen.getByTestId("bars");
    // A long pull from full: the height stops at half and it lands half,
    // never collapsed.
    pointerOn(bars, "pointerdown", LIST, "touch");
    pointerOn(bars, "pointermove", LIST + 600, "touch");
    expect(region().style.height).toBe("400px");
    pointerOn(bars, "pointerup", LIST + 600, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    // Pulled down then back up past where it started: no higher than it was.
    layout(region(), 300, 800);
    pointerOn(bars, "pointerdown", LIST, "touch");
    pointerOn(bars, "pointermove", LIST + 100, "touch");
    pointerOn(bars, "pointermove", LIST - 300, "touch");
    expect(region().style.height).toBe("300px");
    pointerOn(bars, "pointerup", LIST - 300, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("comes down a step when pulled down from the top of the list, at half and at full, in a chat that only has the book", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const { region } = dockedPilot();
    layout(region(), 800, 800);
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", LIST, "touch");
    pointerOn(bars, "pointermove", LIST + 300, "touch");
    expect(region().style.height).toBe("500px");
    pointerOn(bars, "pointerup", LIST + 300, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");

    layout(region(), 300, 800);
    pointerOn(bars, "pointerdown", LIST, "touch");
    pointerOn(bars, "pointermove", LIST + 60, "touch");
    pointerOn(bars, "pointerup", LIST + 60, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("leaves a pull down in the list to the list while it is scrolled", () => {
    for (const snap of ["half", "full"] as const) {
      localStorage.setItem(DOCK_SNAP_STORAGE_KEY, snap);
      const view = docked();
      layout(view.region(), snap === "full" ? 800 : 300, 800);
      Object.defineProperty(listOf(view.region()), "scrollTop", { configurable: true, value: 120 });
      const bars = screen.getByTestId("bars");
      pointerOn(bars, "pointerdown", LIST, "touch");
      pointerOn(bars, "pointermove", LIST + 300, "touch");
      expect(view.region()).not.toHaveAttribute("data-dock-dragging");
      pointerOn(bars, "pointerup", LIST + 300, "touch");
      expect(view.region()).toHaveAttribute("data-dock-snap", snap);
      view.unmount();
    }
  });

  it("leaves a mouse in the list to select text; the top line drags with a mouse, selecting nothing", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    const bars = screen.getByTestId("bars");
    const inList = pointerOn(bars, "pointerdown", LIST);
    expect(inList.defaultPrevented).toBe(false);
    pointerOn(bars, "pointermove", LIST - 400);
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    pointerOn(bars, "pointerup", LIST - 400);
    expect(region()).toHaveAttribute("data-dock-snap", "half");

    const onLine = pointerOn(bars, "pointerdown", LINE);
    expect(onLine.defaultPrevented).toBe(true);
    pointerOn(bars, "pointermove", LINE - 400);
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    pointerOn(bars, "pointerup", LINE - 400);
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });

  it("keeps a finger's moves from the browser once the region may take them", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const { region } = docked();
    layout(region(), 800, 800);
    const bars = screen.getByTestId("bars");
    // On the top line every move is the region's, up or down: the list under
    // it does not scroll.
    pointerOn(bars, "pointerdown", LINE, "touch");
    expect(touchMove(bars, LINE - 2).defaultPrevented).toBe(true);
    expect(touchMove(bars, LINE + 2).defaultPrevented).toBe(true);
    pointerOn(bars, "pointerup", LINE + 2, "touch");
    // From the top of the list, going down: the region's, not the list's bounce.
    pointerOn(bars, "pointerdown", LIST, "touch");
    expect(touchMove(bars, LIST + 2).defaultPrevented).toBe(true);
    pointerOn(bars, "pointerup", LIST + 2, "touch");
    // Going up: the list scrolls.
    pointerOn(bars, "pointerdown", LIST, "touch");
    expect(touchMove(bars, LIST - 2).defaultPrevented).toBe(false);
    pointerOn(bars, "pointerup", LIST - 2, "touch");
    // No press on the region: nothing is kept.
    expect(touchMove(bars, LIST + 300).defaultPrevented).toBe(false);
  });

  it("keeps dragging when the part a finger pressed loses its capture to the region", () => {
    // A finger's press is captured by the part it pressed; the region taking
    // the capture makes that part lose it, and that event bubbles.
    const taken: Element[] = [];
    const proto = HTMLElement.prototype as unknown as { setPointerCapture?: (id: number) => void };
    const original = Object.getOwnPropertyDescriptor(proto, "setPointerCapture");
    proto.setPointerCapture = function (this: HTMLElement) {
      taken.push(this);
      screen.getByTestId("bars").dispatchEvent(new MouseEvent("lostpointercapture", { bubbles: true }));
    };
    try {
      const { region } = docked();
      layout(region(), 300, 800);
      const bars = screen.getByTestId("bars");
      pointerOn(bars, "pointerdown", LINE, "touch");
      pointerOn(bars, "pointermove", LINE - 100, "touch");
      expect(taken).toEqual([region()]);
      expect(region()).toHaveAttribute("data-dock-dragging", "true");
      pointerOn(bars, "pointermove", LINE - 400, "touch");
      expect(region().style.height).toBe("700px");
      pointerOn(bars, "pointerup", LINE - 400, "touch");
      expect(region()).toHaveAttribute("data-dock-snap", "full");

      // The region itself losing the capture ends the drag where it was.
      layout(region(), 800, 800);
      pointerOn(bars, "pointerdown", LINE, "touch");
      pointerOn(bars, "pointermove", LINE + 300, "touch");
      expect(region()).toHaveAttribute("data-dock-dragging", "true");
      act(() => {
        region().dispatchEvent(new MouseEvent("lostpointercapture", { bubbles: true }));
      });
      expect(region()).not.toHaveAttribute("data-dock-dragging");
      pointerOn(bars, "pointerup", LINE + 300, "touch");
      expect(region()).toHaveAttribute("data-dock-snap", "full");
    } finally {
      if (original) Object.defineProperty(proto, "setPointerCapture", original);
      else Reflect.deleteProperty(proto, "setPointerCapture");
    }
  });

  it("leaves a text field its own touch, even on the top line", () => {
    state.field = true;
    const { region } = docked();
    layout(region(), 300, 800);
    const field = screen.getByTestId("field");
    pointerOn(field, "pointerdown", LINE, "touch");
    pointerOn(field, "pointermove", LINE - 400, "touch");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    pointerOn(field, "pointerup", LINE - 400, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("lets a press on the top line that does not move tap what is under it, and keeps the click a drag ends from it", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    // A tap on the full screen button.
    pointerOn(fullButton(), "pointerdown", LINE, "touch");
    pointerOn(fullButton(), "pointerup", LINE, "touch");
    fireEvent.click(fullButton(), { detail: 1 });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    // A drag down from the restore button: the click that follows is not a tap.
    layout(region(), 800, 800);
    pointerOn(restoreButton(), "pointerdown", LINE, "touch");
    pointerOn(restoreButton(), "pointermove", LINE + 60, "touch");
    pointerOn(restoreButton(), "pointerup", LINE + 60, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    fireEvent.click(fullButton(), { detail: 1 });
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    // The next click is a tap again.
    fireEvent.click(fullButton(), { detail: 1 });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });

  it("lets a click from the keyboard through right after a drag", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointer("pointerdown", LINE);
    pointer("pointermove", LINE + 60);
    pointer("pointerup", LINE + 60);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
    fireEvent.click(fullButton(), { detail: 0 });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });
});

/**
 * The soft keyboard covers the bottom of a 1000px layout: the visible area
 * ends occludedBottom above it and is viewportHeight tall. The region's
 * bottom edge is laid out at layoutBottom (the input sits under it), and a
 * lift moves it up, as a transform would.
 */
function keyboardUp(keyboard: { occludedBottom: number; viewportHeight: number }, layoutBottom: number) {
  state.keyboard = keyboard;
  dockEdge.bottom = layoutBottom;
  Object.defineProperty(document.documentElement, "clientHeight", { configurable: true, value: 1000 });
  return vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const lift = Number.parseFloat(this.style.getPropertyValue("--dock-keyboard-lift") || "0");
    const bottom = dockEdge.bottom - lift;
    return { top: bottom - 300, bottom, left: 0, right: 0, width: 0, height: 300, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
}

/** Where the region's bottom edge is laid out; the input under it can move it. */
const dockEdge = { bottom: 0 };

/** The ResizeObservers alive, with what each watches. */
const observers: { callback: ResizeObserverCallback; watched: Set<Element> }[] = [];

class FakeResizeObserver {
  private entry: { callback: ResizeObserverCallback; watched: Set<Element> };
  constructor(callback: ResizeObserverCallback) {
    this.entry = { callback, watched: new Set() };
    observers.push(this.entry);
  }
  observe(el: Element) {
    this.entry.watched.add(el);
  }
  unobserve(el: Element) {
    this.entry.watched.delete(el);
  }
  disconnect() {
    this.entry.watched.clear();
  }
}

/** The browser reporting a size change on el. */
function resized(el: Element) {
  act(() => {
    for (const o of observers) {
      if (o.watched.has(el)) o.callback([], o as unknown as ResizeObserver);
    }
  });
}

describe("the region with the soft keyboard up (M-938)", () => {
  beforeEach(() => {
    observers.length = 0;
    vi.stubGlobal("ResizeObserver", FakeResizeObserver);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    Reflect.deleteProperty(document.documentElement, "clientHeight");
  });

  it("fits the visible space above it while the keyboard leaves it in view", () => {
    // Visible 550..950; the region ends at 900, above the input.
    keyboardUp({ occludedBottom: 50, viewportHeight: 400 }, 900);
    const { region } = docked();
    const cap = () => region().style.getPropertyValue("--dock-keyboard-cap");
    expect(cap()).toBe("350px");
    expect(region().className).toContain("max-h-[min(50%,var(--dock-keyboard-cap))]");
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("");
    // Collapsed is already one line: nothing to give up.
    fireEvent.keyDown(handle(), { key: "Home" });
    expect(cap()).toBe("");
    expect(region().className).not.toContain("max-h-(--dock-keyboard-cap)");
  });

  it("keeps a region that was already full within the visible space", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    keyboardUp({ occludedBottom: 50, viewportHeight: 400 }, 900);
    const { region } = docked();
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    expect(region().style.getPropertyValue("--dock-keyboard-cap")).toBe("350px");
    expect(region().className).toContain("max-h-(--dock-keyboard-cap)");
  });

  it("lifts itself onto the visible bottom when the keyboard covers it", () => {
    // The keyboard covers the bottom 300px; the input takes the bottom 100px,
    // so the region's lower 200px would sit behind the keyboard.
    keyboardUp({ occludedBottom: 300, viewportHeight: 400 }, 900);
    const { region } = docked();
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("200px");
    expect(region().className).toContain("-translate-y-(--dock-keyboard-lift)");
    // Visible 300..700: the region, lifted to end at 700, is at most 400px.
    expect(region().style.getPropertyValue("--dock-keyboard-cap")).toBe("400px");
    // It keeps the lift as it changes height, and in collapsed too.
    fireEvent.keyDown(handle(), { key: "Home" });
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("200px");
  });

  it("follows the input under it growing while the keyboard stays as it is", () => {
    // Visible 300..700, the region lifted 200px from 900 to end at 700.
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    keyboardUp({ occludedBottom: 300, viewportHeight: 400 }, 900);
    const { region, container } = docked();
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("200px");
    // A multi-line draft makes the input 60px taller: the region's bottom
    // edge is laid out at 840, and the column reports the change.
    dockEdge.bottom = 840;
    resized(container);
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("140px");
    expect(region().style.getPropertyValue("--dock-keyboard-cap")).toBe("400px");
    // Taller again, so the region's bottom is in view: no lift, the cap the space above it.
    dockEdge.bottom = 650;
    resized(container);
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("");
    expect(region().style.getPropertyValue("--dock-keyboard-cap")).toBe("350px");
  });

  it("follows a part added under it while the keyboard stays as it is", async () => {
    keyboardUp({ occludedBottom: 300, viewportHeight: 400 }, 900);
    const { region, container } = docked();
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("200px");
    dockEdge.bottom = 860;
    await act(async () => {
      container.appendChild(document.createElement("div"));
      // MutationObserver callbacks run as a microtask.
      await Promise.resolve();
    });
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("160px");
  });

  it("goes no higher than half, by a drag, the button or the keys, leaving the input in view", () => {
    keyboardUp({ occludedBottom: 300, viewportHeight: 400 }, 900);
    const { region } = docked();
    // Lifted 200px, the region's top edge is at 400: a press at 420 is on its top line.
    layout(region(), 300, 800, null);
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", 420, "touch");
    pointerOn(bars, "pointermove", 0, "touch");
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    pointerOn(bars, "pointerup", 0, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    // The full screen button cannot be pressed.
    expect(fullButton()).toBeDisabled();
    fireEvent.click(fullButton());
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    // The keys stop at half too, and still go down.
    fireEvent.keyDown(handle(), { key: "ArrowUp" });
    fireEvent.keyDown(handle(), { key: "End" });
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    fireEvent.keyDown(handle(), { key: "Home" });
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
    fireEvent.keyDown(handle(), { key: "End" });
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("restores a region that was already full when the keyboard came up", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    keyboardUp({ occludedBottom: 300, viewportHeight: 400 }, 900);
    const { region } = docked();
    expect(restoreButton()).toBeEnabled();
    fireEvent.click(restoreButton());
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    fireEvent.click(fullButton());
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("drops the lift and the cap when the keyboard goes down", () => {
    keyboardUp({ occludedBottom: 300, viewportHeight: 400 }, 900);
    const { region, rerender } = docked();
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("200px");
    state.keyboard = null;
    rerender(
      <RouterChatDock sessionId="chat-1" agentName="Mika" wakeup={<div data-testid="wakeup" />} queue={<div data-testid="queue" />} />,
    );
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("");
    expect(region().style.getPropertyValue("--dock-keyboard-cap")).toBe("");
  });
});

const todo = (id: string, status: "open" | "decided" = "open") =>
  ({ id, status }) as OwnerTodoBook["todos"][number];
const book = (...todos: OwnerTodoBook["todos"]): OwnerTodoBook => ({ enabled: true, book_rules: true, chat_active: true, todos });

/** A phone or a tablet: its first pointer is a finger. */
function touchScreen() {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === "(pointer: coarse)",
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }));
}

/** A finger from y, by px down (or up, below 0). */
function swipe(el: Element, y: number, px: number) {
  pointerOn(el, "pointerdown", y, "touch");
  const move = touchMove(el, y + px);
  pointerOn(el, "pointermove", y + px, "touch");
  pointerOn(el, "pointerup", y + px, "touch");
  return move;
}

describe("a finger in the list of a Super Agent chat in a browser (M-1094)", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("changes no height, pulled down from the top of the list or in a list too short to scroll", () => {
    for (const snap of ["half", "full"] as const) {
      localStorage.setItem(DOCK_SNAP_STORAGE_KEY, snap);
      const view = docked();
      layout(view.region(), snap === "full" ? 800 : 300, 800);
      const bars = screen.getByTestId("bars");
      for (const px of [60, 300, 600]) {
        pointerOn(bars, "pointerdown", LIST, "touch");
        // The page behind it does not take the pull either.
        expect(touchMove(bars, LIST + px).defaultPrevented).toBe(true);
        pointerOn(bars, "pointermove", LIST + px, "touch");
        expect(view.region()).not.toHaveAttribute("data-dock-dragging");
        expect(view.region().style.height).toBe("");
        pointerOn(bars, "pointerup", LIST + px, "touch");
        expect(view.region()).toHaveAttribute("data-dock-snap", snap);
      }
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe(snap);
      view.unmount();
    }
  });

  it("goes by the to-do bar's summary row, not by a wakeup strip above it", () => {
    state.row = true;
    const { region } = docked();
    layout(region(), 300, 800);
    const row = screen.getByTestId("row");
    const strip = screen.getByTestId("wakeup");
    // The strip takes the top line; pulled down, it moves nothing.
    swipe(strip, LINE, 300);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    swipe(strip, LINE, -300);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    // The row under it, past the top line, goes through the three heights.
    swipe(row, LIST, -300);
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    layout(region(), 800, 800);
    swipe(row, LIST, 60);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    layout(region(), 300, 800);
    swipe(row, LIST, 60);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
    // Collapsed, the strip is the one line there is: it opens the region.
    layout(region(), 56, 800);
    swipe(strip, LINE, -60);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    // A mouse goes by the top line, whatever is on it.
    layout(region(), 300, 800);
    pointerOn(row, "pointerdown", LIST);
    pointerOn(row, "pointermove", LIST + 100);
    pointerOn(row, "pointerup", LIST + 100);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    pointerOn(strip, "pointerdown", LINE);
    pointerOn(strip, "pointermove", LINE + 100);
    pointerOn(strip, "pointerup", LINE + 100);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });

  it("without a to-do bar, changes no height where the top line was, once it is scrolled away; back at the top it does", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    const list = listOf(region());
    Object.defineProperty(list, "scrollTop", { configurable: true, value: 120 });
    const bars = screen.getByTestId("bars");
    // The list scrolls under it.
    expect(swipe(bars, LINE, 200).defaultPrevented).toBe(false);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    Object.defineProperty(list, "scrollTop", { configurable: true, value: 0 });
    swipe(bars, LINE, 200);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
    // One line is all there is: any of it opens the region.
    Object.defineProperty(list, "scrollTop", { configurable: true, value: 120 });
    layout(region(), 56, 800);
    swipe(bars, LINE, -60);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("is still a tap when it does not move, and not one after a pull", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    pointerOn(fullButton(), "pointerdown", LIST, "touch");
    pointerOn(fullButton(), "pointermove", LIST + 100, "touch");
    pointerOn(fullButton(), "pointerup", LIST + 100, "touch");
    fireEvent.click(fullButton(), { detail: 1 });
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    pointerOn(fullButton(), "pointerdown", LIST, "touch");
    pointerOn(fullButton(), "pointerup", LIST, "touch");
    fireEvent.click(fullButton(), { detail: 1 });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });

  it("still brings the region down a step in the desktop app", () => {
    vi.stubGlobal("desktopAPI", {});
    const { region } = docked();
    layout(region(), 300, 800);
    swipe(screen.getByTestId("bars"), LIST, 60);
    expect(region()).toHaveAttribute("data-dock-snap", "collapsed");
  });
});

describe("a Super Agent chat collapsed on a phone or a tablet (M-1094)", () => {
  const OLD = todo("old");
  const NEW = todo("new");
  const region = () => document.querySelector<HTMLElement>('[data-slot="router-chat-dock"]')!;
  const snap = () => region().getAttribute("data-dock-snap");
  const chat = (sessionId = "chat-1") => (
    <>
      <RouterChatDock sessionId={sessionId} agentName="Mika" wakeup={null} queue={null} />
      <input data-testid="composer" />
    </>
  );
  const open = (sessionId?: string) => renderWithI18n(chat(sessionId));
  /** Collapses the region as the owner does: a finger pulling its top line down. */
  function collapse() {
    layout(region(), 300, 800);
    swipe(screen.getByTestId("bars"), LINE, 300);
    expect(snap()).toBe("collapsed");
  }

  beforeEach(() => {
    touchScreen();
    state.flags = new Set(["router_chat", "owner_todo_v1"]);
    state.superAgent = true;
    state.book = book(OLD);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    Reflect.deleteProperty(document.documentElement, "clientHeight");
  });

  it("brings it back to half at once, and leaves it there once that to-do is decided", () => {
    const view = open();
    collapse();
    view.rerender(chat());
    expect(snap()).toBe("collapsed");
    state.book = book(OLD, NEW);
    view.rerender(chat());
    expect(snap()).toBe("half");
    state.book = book(OLD, todo("new", "decided"));
    view.rerender(chat());
    expect(snap()).toBe("half");
    // Collapsed again with that to-do there, it stays so.
    state.book = book(OLD, NEW);
    view.rerender(chat());
    collapse();
    view.rerender(chat());
    expect(snap()).toBe("collapsed");
  });

  it("keeps what the owner is typing, the focus and the caret, in the input and on a card", () => {
    state.field = true;
    const view = open();
    collapse();
    for (const [id, arrived] of [["composer", NEW], ["field", todo("newer")]] as const) {
      const el = screen.getByTestId<HTMLInputElement | HTMLTextAreaElement>(id);
      fireEvent.change(el, { target: { value: "half a sentence" } });
      el.focus();
      el.setSelectionRange(4, 6);
      state.book = book(...state.book!.todos, arrived);
      view.rerender(chat());
      expect(snap()).toBe("half");
      expect(screen.getByTestId(id)).toBe(el);
      expect(el).toHaveFocus();
      expect(el.value).toBe("half a sentence");
      expect([el.selectionStart, el.selectionEnd]).toEqual([4, 6]);
      collapse();
    }
  });

  it("stays above the soft keyboard when it comes back", () => {
    keyboardUp({ occludedBottom: 50, viewportHeight: 400 }, 900);
    localStorage.setItem(DOCK_CHATS_STORAGE_KEY, JSON.stringify({ "chat-1": ["old"] }));
    const view = open();
    expect(snap()).toBe("collapsed");
    state.book = book(OLD, NEW);
    view.rerender(chat());
    expect(snap()).toBe("half");
    // Its bottom edge stays where it was, above the input, and it grows no
    // taller than the visible space over it.
    expect(region().style.getPropertyValue("--dock-keyboard-lift")).toBe("");
    expect(region().style.getPropertyValue("--dock-keyboard-cap")).toBe("350px");
  });

  it("brings it back when the to-do came while the page was closed; with none it stays collapsed", () => {
    const first = open();
    collapse();
    first.unmount();
    const second = open();
    expect(snap()).toBe("collapsed");
    second.unmount();
    state.book = book(OLD, NEW);
    const third = open();
    expect(snap()).toBe("half");
    third.unmount();
    // Reopened, not collapsed by the owner since: still half, with that to-do gone too.
    state.book = book(OLD);
    open();
    expect(snap()).toBe("half");
  });

  it("is collapsed alone: another chat opens at half, and nothing is asked of the server", () => {
    const fetched = vi.fn();
    vi.stubGlobal("fetch", fetched);
    const first = open("chat-1");
    collapse();
    expect([...state.read]).toEqual(["chat-1"]);
    expect(fetched).not.toHaveBeenCalled();
    first.unmount();
    // Its to-dos were there all along; the owner never put them away here.
    state.book = book(todo("elsewhere"));
    const second = open("chat-2");
    expect(snap()).toBe("half");
    collapse();
    second.unmount();
    // Each stays as it was left, there and back.
    state.book = book(OLD);
    const third = open("chat-1");
    expect(snap()).toBe("collapsed");
    state.book = book(todo("elsewhere"));
    third.rerender(chat("chat-2"));
    expect(snap()).toBe("collapsed");
    state.book = book(OLD);
    third.rerender(chat("chat-1"));
    expect(snap()).toBe("collapsed");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).not.toBe("collapsed");
  });

  it("stays collapsed whatever height another chat takes, and comes back to half, not to that", () => {
    const first = open("chat-1");
    collapse();
    first.unmount();
    const second = open("chat-2");
    fireEvent.click(fullButton());
    expect(snap()).toBe("full");
    second.unmount();
    const third = open("chat-1");
    expect(snap()).toBe("collapsed");
    state.book = book(OLD, NEW);
    third.rerender(chat("chat-1"));
    expect(snap()).toBe("half");
  });

  it("collapsed from full screen, leaves the other chats at half", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const first = open("chat-1");
    expect(snap()).toBe("full");
    layout(region(), 800, 800);
    swipe(screen.getByTestId("bars"), LINE, 740);
    expect(snap()).toBe("collapsed");
    first.unmount();
    open("chat-2");
    expect(snap()).toBe("half");
  });

  it("collapsed from its own half, leaves another chat's full screen alone", () => {
    const first = open("chat-1");
    collapse();
    first.unmount();
    const second = open("chat-2");
    fireEvent.click(fullButton());
    second.unmount();
    // Back at half for a new to-do, while the device is at full.
    state.book = book(OLD, NEW);
    const third = open("chat-1");
    expect(snap()).toBe("half");
    collapse();
    third.unmount();
    open("chat-2");
    expect(snap()).toBe("full");
  });

  it("cannot be collapsed before its to-dos are read, by a pull or the keys, and keeps no trace of the try", () => {
    state.book = undefined;
    const first = open();
    layout(region(), 300, 800);
    swipe(screen.getByTestId("bars"), LINE, 300);
    expect(snap()).toBe("half");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    fireEvent.keyDown(handle(), { key: "Home" });
    expect(snap()).toBe("half");
    expect(localStorage.getItem(DOCK_CHATS_STORAGE_KEY)).toBeNull();
    // Whatever the first read brings, there and after a reload: at half.
    state.book = book(OLD, NEW);
    first.rerender(chat());
    expect(snap()).toBe("half");
    first.unmount();
    state.book = undefined;
    const second = open();
    state.book = book(OLD);
    second.rerender(chat());
    expect(snap()).toBe("half");
    // Read now: collapsed, it stays so for that one, and opens for the next.
    collapse();
    second.rerender(chat());
    expect(snap()).toBe("collapsed");
    state.book = book(OLD, NEW);
    second.rerender(chat());
    expect(snap()).toBe("half");
  });

  it("stays collapsed over a reload while its to-dos are read again", () => {
    const first = open();
    collapse();
    first.unmount();
    state.book = undefined;
    const second = open();
    expect(snap()).toBe("collapsed");
    state.book = book(OLD);
    second.rerender(chat());
    expect(snap()).toBe("collapsed");
  });

  describe("while it is not known whether the chat is a Super Agent's, its to-dos read first", () => {
    beforeEach(() => {
      state.superAgent = undefined;
    });

    /** Tries to collapse it: a pull in the list, one on the line, the keys. */
    function tryToCollapse() {
      layout(region(), 300, 800);
      const pull = swipe(screen.getByTestId("bars"), LIST, 300);
      expect(pull.defaultPrevented).toBe(true);
      expect(snap()).toBe("half");
      swipe(screen.getByTestId("bars"), LINE, 300);
      expect(snap()).toBe("half");
      fireEvent.keyDown(handle(), { key: "Home" });
      expect(snap()).toBe("half");
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).not.toBe("collapsed");
      expect(localStorage.getItem(DOCK_CHATS_STORAGE_KEY)).toBeNull();
    }

    it("cannot be collapsed, for itself or for the device; known as a Super Agent's, it can", () => {
      const view = open();
      tryToCollapse();
      state.superAgent = true;
      view.rerender(chat());
      expect(snap()).toBe("half");
      collapse();
      view.unmount();
      // Another chat, only with the book, was never collapsed.
      state.superAgent = false;
      open("chat-2");
      expect(snap()).toBe("half");
    });

    it("cannot be collapsed; known as one that only has the book, it is as before", () => {
      const view = open();
      tryToCollapse();
      state.superAgent = false;
      view.rerender(chat());
      expect(snap()).toBe("half");
      // A pull in its list collapses it, and the device.
      layout(region(), 300, 800);
      swipe(screen.getByTestId("bars"), LIST, 60);
      expect(snap()).toBe("collapsed");
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("collapsed");
      expect(localStorage.getItem(DOCK_CHATS_STORAGE_KEY)).toBeNull();
      view.unmount();
      // The device stays collapsed while the next one is not known yet.
      state.superAgent = undefined;
      open("chat-2");
      expect(snap()).toBe("collapsed");
    });

    it("shows one collapsed on its own as it was left, before and after it is known", () => {
      localStorage.setItem(DOCK_CHATS_STORAGE_KEY, JSON.stringify({ "chat-1": ["old"] }));
      const view = open();
      expect(snap()).toBe("collapsed");
      state.superAgent = true;
      view.rerender(chat());
      expect(snap()).toBe("collapsed");
      state.book = book(OLD, NEW);
      view.rerender(chat());
      expect(snap()).toBe("half");
    });

    it("back at half for a new to-do, stays there once that is decided, known or not", () => {
      localStorage.setItem(DOCK_CHATS_STORAGE_KEY, JSON.stringify({ "chat-1": ["old"] }));
      state.book = book(OLD, NEW);
      const first = open();
      expect(snap()).toBe("half");
      state.book = book(OLD, todo("new", "decided"));
      first.rerender(chat());
      expect(snap()).toBe("half");
      state.book = book(OLD);
      first.rerender(chat());
      expect(snap()).toBe("half");
      first.unmount();
      // The list of Super Agent chats still not read, as when it fails.
      const second = open();
      expect(snap()).toBe("half");
      state.superAgent = true;
      second.rerender(chat());
      expect(snap()).toBe("half");
    });

    it("on a computer's touch screen, a pull in the list brings it down a step as before", () => {
      vi.unstubAllGlobals();
      open();
      layout(region(), 300, 800);
      swipe(screen.getByTestId("bars"), LIST, 60);
      expect(snap()).toBe("collapsed");
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("collapsed");
      expect(localStorage.getItem(DOCK_CHATS_STORAGE_KEY)).toBeNull();
    });

    it("leaves full screen for half", () => {
      localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
      open();
      layout(region(), 800, 800);
      swipe(screen.getByTestId("bars"), LINE, 740);
      expect(snap()).toBe("half");
    });

    it("on a computer is collapsed by its line as before", () => {
      vi.unstubAllGlobals();
      open();
      layout(region(), 300, 800);
      pointer("pointerdown", LINE);
      pointer("pointermove", LINE + 300);
      pointer("pointerup", LINE + 300);
      expect(snap()).toBe("collapsed");
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("collapsed");
    });
  });

  it("leaves full screen for half before its to-dos are read, however far it is pulled", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    state.book = undefined;
    open();
    layout(region(), 800, 800);
    swipe(screen.getByTestId("bars"), LINE, 740);
    expect(snap()).toBe("half");
    expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("half");
  });

  it("collapsed with its to-dos read and none there, opens for the first one", () => {
    for (const none of [book(), { ...book(), enabled: false }]) {
      localStorage.clear();
      state.book = none;
      const view = open();
      collapse();
      state.book = book(NEW);
      view.rerender(chat());
      expect(snap()).toBe("half");
      view.unmount();
    }
  });

  it("follows the device again once its height is chosen in it", () => {
    const first = open("chat-1");
    collapse();
    layout(region(), 56, 800);
    swipe(screen.getByTestId("bars"), LINE, -60);
    expect(snap()).toBe("half");
    fireEvent.click(fullButton());
    first.unmount();
    open("chat-1");
    expect(snap()).toBe("full");
  });

  describe("on a device kept collapsed, before this or by a chat that only has the book", () => {
    beforeEach(() => {
      localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "collapsed");
    });

    it("opens at half with an open to-do, and stays there once it is decided, until collapsed there", () => {
      const first = open();
      expect(snap()).toBe("half");
      state.book = book(todo("old", "decided"));
      first.rerender(chat());
      expect(snap()).toBe("half");
      first.unmount();
      state.book = book();
      const second = open();
      expect(snap()).toBe("half");
      collapse();
      second.unmount();
      open();
      expect(snap()).toBe("collapsed");
      // The device's own height is not this chat's to change by that.
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("collapsed");
    });

    it("stays collapsed with none open, until one comes", () => {
      state.book = book();
      const view = open();
      expect(snap()).toBe("collapsed");
      state.book = book(NEW);
      view.rerender(chat());
      expect(snap()).toBe("half");
    });

    it("stays collapsed on a computer, in the desktop app, and in a chat that only has the book", () => {
      vi.unstubAllGlobals();
      const first = open();
      expect(snap()).toBe("collapsed");
      first.unmount();
      touchScreen();
      state.superAgent = false;
      const second = open();
      expect(snap()).toBe("collapsed");
      second.unmount();
      state.superAgent = true;
      vi.stubGlobal("desktopAPI", {});
      open();
      expect(snap()).toBe("collapsed");
    });
  });

  it("does nothing on a computer, or in a chat that only has the book", () => {
    const cases: (() => void)[] = [
      () => vi.unstubAllGlobals(),
      () => {
        touchScreen();
        vi.stubGlobal("desktopAPI", {});
      },
      () => {
        vi.unstubAllGlobals();
        touchScreen();
        state.superAgent = false;
      },
    ];
    for (const setUp of cases) {
      setUp();
      localStorage.clear();
      state.book = book(OLD);
      const view = open();
      collapse();
      state.book = book(OLD, NEW);
      view.rerender(chat());
      expect(snap()).toBe("collapsed");
      // One height for every chat, kept as before.
      expect(localStorage.getItem(DOCK_SNAP_STORAGE_KEY)).toBe("collapsed");
      expect(localStorage.getItem(DOCK_CHATS_STORAGE_KEY)).toBeNull();
      expect([...state.read]).toEqual(["chat-1"]);
      view.unmount();
    }
  });
});
