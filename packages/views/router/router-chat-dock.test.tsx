// Added by the mouse9527/multica fork: one region above the input of a Super Agent chat (M-732), dragged between three heights (M-938), anywhere on it and never sideways (M-946).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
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
  empty: false,
  field: false,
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
      const full = useDockFull();
      state.bars.push({ sessionId: props.sessionId, agentName: props.agentName });
      if (state.empty) return null;
      return (
        <div data-testid="bars" data-full={String(full)}>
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
function pointerOn(el: Element, type: string, clientY: number, pointerType = "mouse") {
  act(() => {
    const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientY });
    Object.defineProperty(event, "pointerType", { value: pointerType });
    el.dispatchEvent(event);
  });
}

function pointer(type: string, clientY: number) {
  pointerOn(handle(), type, clientY);
}

describe("the region's three heights (M-938)", () => {
  it("starts at half with a handle on its top edge and a full screen button", () => {
    const { region } = docked();
    expect(region()).toHaveAttribute("data-dock-snap", "half");
    expect(handle()).toHaveAttribute("aria-valuetext", en.dock.snap_half);
    expect(handle()).toHaveAttribute("tabindex", "0");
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

  it("lands collapsed when pulled down from a half as short as collapsed", () => {
    // Only a folded bar: half is one line tall, so the height cannot follow the pull.
    const { region } = docked();
    layout(region(), 84, 800);
    pointer("pointerdown", 500);
    pointer("pointermove", 700);
    expect(region().style.height).toBe("84px");
    pointer("pointerup", 700);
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

describe("dragging the region anywhere on it (M-946)", () => {
  it("below full, takes a finger anywhere on it and keeps the list from scrolling", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    expect(region().className).toMatch(/\btouch-none\b/);
    expect(listOf(region()).className).toMatch(/\btouch-none\b/);
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", 500, "touch");
    pointerOn(bars, "pointermove", 100, "touch");
    expect(region()).toHaveAttribute("data-dock-dragging", "true");
    expect(region().style.height).toBe("700px");
    pointerOn(bars, "pointerup", 100, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    // At full the list scrolls under a finger.
    expect(region().className).not.toMatch(/\btouch-none\b/);
    expect(listOf(region()).className).not.toMatch(/\btouch-none\b/);
  });

  it("leaves a mouse in the list to select text; the top row drags with a mouse", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", 500);
    pointerOn(bars, "pointermove", 100);
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    pointerOn(bars, "pointerup", 100);
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("at full, leaves the list to scroll, and comes down when pulled down from the list's top", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const { region } = docked();
    layout(region(), 800, 800);
    const bars = screen.getByTestId("bars");
    // Up from the top scrolls the list.
    pointerOn(bars, "pointerdown", 400, "touch");
    pointerOn(bars, "pointermove", 300, "touch");
    pointerOn(bars, "pointermove", 600, "touch");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    pointerOn(bars, "pointerup", 600, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    // Down from the top brings the region down.
    pointerOn(bars, "pointerdown", 100, "touch");
    pointerOn(bars, "pointermove", 400, "touch");
    expect(region().style.height).toBe("500px");
    pointerOn(bars, "pointerup", 400, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("at full, leaves a pull down to the list while it is scrolled", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const { region } = docked();
    layout(region(), 800, 800);
    Object.defineProperty(listOf(region()), "scrollTop", { configurable: true, value: 120 });
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", 100, "touch");
    pointerOn(bars, "pointermove", 400, "touch");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    pointerOn(bars, "pointerup", 400, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "full");
  });

  it("keeps a finger's moves from the browser once the region may take them", () => {
    localStorage.setItem(DOCK_SNAP_STORAGE_KEY, "full");
    const { region } = docked();
    layout(region(), 800, 800);
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", 100, "touch");
    // Going down from the top of the list: the region's, not the list's bounce.
    expect(touchMove(bars, 102).defaultPrevented).toBe(true);
    pointerOn(bars, "pointerup", 102, "touch");
    // Going up: the list scrolls.
    pointerOn(bars, "pointerdown", 100, "touch");
    expect(touchMove(bars, 98).defaultPrevented).toBe(false);
    pointerOn(bars, "pointerup", 98, "touch");
    // No press on the region: nothing is kept.
    expect(touchMove(bars, 300).defaultPrevented).toBe(false);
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
      pointerOn(bars, "pointerdown", 500, "touch");
      pointerOn(bars, "pointermove", 400, "touch");
      expect(taken).toEqual([region()]);
      expect(region()).toHaveAttribute("data-dock-dragging", "true");
      pointerOn(bars, "pointermove", 100, "touch");
      expect(region().style.height).toBe("700px");
      pointerOn(bars, "pointerup", 100, "touch");
      expect(region()).toHaveAttribute("data-dock-snap", "full");

      // The region itself losing the capture ends the drag where it was.
      layout(region(), 800, 800);
      pointerOn(bars, "pointerdown", 100, "touch");
      pointerOn(bars, "pointermove", 400, "touch");
      expect(region()).toHaveAttribute("data-dock-dragging", "true");
      act(() => {
        region().dispatchEvent(new MouseEvent("lostpointercapture", { bubbles: true }));
      });
      expect(region()).not.toHaveAttribute("data-dock-dragging");
      pointerOn(bars, "pointerup", 400, "touch");
      expect(region()).toHaveAttribute("data-dock-snap", "full");
    } finally {
      if (original) Object.defineProperty(proto, "setPointerCapture", original);
      else Reflect.deleteProperty(proto, "setPointerCapture");
    }
  });

  it("leaves a text field its own touch", () => {
    state.field = true;
    const { region } = docked();
    layout(region(), 300, 800);
    const field = screen.getByTestId("field");
    pointerOn(field, "pointerdown", 500, "touch");
    pointerOn(field, "pointermove", 100, "touch");
    expect(region()).not.toHaveAttribute("data-dock-dragging");
    pointerOn(field, "pointerup", 100, "touch");
    expect(region()).toHaveAttribute("data-dock-snap", "half");
  });

  it("lets a press that does not move tap what is under it, and keeps the click a drag ends from it", () => {
    const { region } = docked();
    layout(region(), 300, 800);
    // A tap on the full screen button.
    pointerOn(fullButton(), "pointerdown", 500, "touch");
    pointerOn(fullButton(), "pointerup", 500, "touch");
    fireEvent.click(fullButton(), { detail: 1 });
    expect(region()).toHaveAttribute("data-dock-snap", "full");
    // A drag down from the restore button: the click that follows is not a tap.
    layout(region(), 800, 800);
    pointerOn(restoreButton(), "pointerdown", 100, "touch");
    pointerOn(restoreButton(), "pointermove", 160, "touch");
    pointerOn(restoreButton(), "pointerup", 160, "touch");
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
    pointer("pointerdown", 500);
    pointer("pointermove", 560);
    pointer("pointerup", 560);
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
    layout(region(), 300, 800);
    const bars = screen.getByTestId("bars");
    pointerOn(bars, "pointerdown", 500, "touch");
    pointerOn(bars, "pointermove", 0, "touch");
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
