import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import {
  CHAT_ROW_KEY_ATTR,
  readReadingAnchor,
  useHoldReadingPosition,
  type HoldReadingPosition,
} from "./hold-reading-position";

// mouse9527/multica fork (M-360). jsdom has no layout, so this models one: a
// scroller with a viewport, and rows stacked from the top of its content whose
// rects follow `scrollTop`. Changing a row's height is what Virtuoso measuring
// a row looks like to the page; the hook only sees the layout and the events.

const VIEWPORT = 600;

let now = 0;
let frames = new Map<number, FrameRequestCallback>();
let nextFrame = 1;

function renderFrames(count = 40) {
  for (let i = 0; i < count; i++) {
    const callbacks = [...frames.values()];
    frames.clear();
    now += 16;
    act(() => {
      for (const callback of callbacks) callback(now);
    });
  }
}

beforeEach(() => {
  now = 1_000;
  frames = new Map();
  nextFrame = 1;
  vi.spyOn(Date, "now").mockImplementation(() => now);
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
    const id = nextFrame++;
    frames.set(id, callback);
    return id;
  });
  vi.stubGlobal("cancelAnimationFrame", (id: number) => {
    frames.delete(id);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

function list(heights: Record<string, number>) {
  const state = { scrollTop: 0, heights: { ...heights }, order: Object.keys(heights) };
  const el = document.createElement("div");
  document.body.appendChild(el);

  const contentHeight = () => state.order.reduce((sum, key) => sum + (state.heights[key] ?? 0), 0);
  const clamp = (top: number) => Math.max(0, Math.min(top, contentHeight() - VIEWPORT));
  const rect = (top: number, height: number) =>
    ({ top, bottom: top + height, height, left: 0, right: 0, width: 0, x: 0, y: top, toJSON: () => ({}) }) as DOMRect;

  el.getBoundingClientRect = () => rect(0, VIEWPORT);
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => state.scrollTop,
    set: (value: number) => {
      state.scrollTop = clamp(value);
    },
  });

  const rows = () => {
    el.innerHTML = "";
    let y = 0;
    for (const key of state.order) {
      const row = document.createElement("div");
      row.setAttribute(CHAT_ROW_KEY_ATTR, key);
      const top = y;
      const height = state.heights[key] ?? 0;
      row.getBoundingClientRect = () => rect(top - state.scrollTop, height);
      el.appendChild(row);
      y += height;
    }
  };
  rows();

  const scrollEvent = () => act(() => void el.dispatchEvent(new Event("scroll")));

  return {
    el,
    get scrollTop() {
      return state.scrollTop;
    },
    /** Screen offset of a row's top edge inside the scroller. */
    rowTop(key: string) {
      return el.querySelector(`[${CHAT_ROW_KEY_ATTR}="${key}"]`)!.getBoundingClientRect().top;
    },
    /** The reader scrolls with the wheel. */
    readerScrollsTo(top: number) {
      act(() => void el.dispatchEvent(new WheelEvent("wheel", { deltaY: top - state.scrollTop })));
      state.scrollTop = clamp(top);
      scrollEvent();
    },
    /** A row is measured at a new height; nobody scrolls. */
    resize(key: string, height: number, hold?: HoldReadingPosition) {
      state.heights[key] = height;
      rows();
      state.scrollTop = clamp(state.scrollTop);
      act(() => hold?.onContentChanged());
    },
    /** Rows are added in front, and the list scrolls by their height (Virtuoso's prepend). */
    prepend(added: Record<string, number>, hold?: HoldReadingPosition) {
      const height = Object.values(added).reduce((sum, h) => sum + h, 0);
      state.order = [...Object.keys(added), ...state.order];
      Object.assign(state.heights, added);
      rows();
      state.scrollTop = clamp(state.scrollTop + height);
      act(() => hold?.onContentChanged());
      scrollEvent();
    },
    mouseDown() {
      act(() => void el.dispatchEvent(new MouseEvent("mousedown", { bubbles: true })));
    },
    mouseUp() {
      act(() => void window.dispatchEvent(new MouseEvent("mouseup")));
    },
    /** The scroller moves with no input (a scrollbar drag looks like this between mousedown and mouseup). */
    moveTo(top: number) {
      state.scrollTop = clamp(top);
      scrollEvent();
    },
  };
}

function hold(el: HTMLElement, following = () => false) {
  return renderHook(() => useHoldReadingPosition(el, { active: true, isFollowing: following }))
    .result.current;
}

function settle() {
  now += 1_000;
}

const ROWS = { a: 300, b: 300, c: 300, d: 300, e: 300, f: 300 };

describe("readReadingAnchor", () => {
  it("picks the first row still on screen", () => {
    const l = list(ROWS);
    l.moveTo(450);
    expect(readReadingAnchor(l.el)).toEqual({ key: "b", offset: -150 });
  });
});

describe("useHoldReadingPosition", () => {
  it("keeps the row being read in place when rows above it are measured shorter", () => {
    const l = list(ROWS);
    const h = hold(l.el);
    l.readerScrollsTo(700);
    settle();
    const before = l.rowTop("c");

    l.resize("a", 120, h);
    renderFrames();

    expect(l.rowTop("c")).toBe(before);
    expect(l.scrollTop).toBe(520);
  });

  it("keeps it in place after an older page lands and settles at the top (the reproduced case)", () => {
    const l = list({ n1: 400, n2: 400, n3: 400, n4: 400 });
    const h = hold(l.el);
    // The reader drags the scrollbar to the top.
    l.readerScrollsTo(300);
    l.mouseDown();
    l.moveTo(0);
    l.mouseUp();
    settle();

    // The older page lands with estimated heights, compensated by the list…
    l.prepend({ o1: 400, o2: 400, o3: 400 }, h);
    renderFrames();
    const before = l.rowTop("n1");
    expect(before).toBe(0);

    // …and its rows are measured shorter a moment later, with no compensation.
    l.resize("o1", 150, h);
    l.resize("o2", 150, h);
    l.resize("o3", 150, h);
    renderFrames();

    expect(l.rowTop("n1")).toBe(before);
  });

  it("leaves growth below the row being read alone", () => {
    const l = list(ROWS);
    const h = hold(l.el);
    l.readerScrollsTo(700);
    settle();

    l.resize("f", 900, h);
    renderFrames();

    expect(l.scrollTop).toBe(700);
  });

  it("waits while the reader is scrolling, then holds where they stopped", () => {
    const l = list(ROWS);
    const h = hold(l.el);
    l.readerScrollsTo(700);
    const stoppedAt = l.rowTop("c");

    l.resize("a", 120, h);
    renderFrames(1);
    expect(l.scrollTop).toBe(700);

    // The reader stopped before the row above was measured.
    renderFrames();
    expect(l.rowTop("c")).toBe(stoppedAt);
    expect(l.scrollTop).toBe(520);
  });

  it("waits while a button is held on the list (scrollbar drag), then holds", () => {
    const l = list(ROWS);
    const h = hold(l.el);
    l.readerScrollsTo(700);
    settle();
    const before = l.rowTop("c");
    l.mouseDown();

    l.resize("a", 120, h);
    renderFrames();
    expect(l.scrollTop).toBe(700);

    l.mouseUp();
    renderFrames();
    expect(l.rowTop("c")).toBe(before);
  });

  it("does not correct while following the live end", () => {
    const l = list(ROWS);
    const h = hold(l.el, () => true);
    l.readerScrollsTo(700);
    settle();

    l.resize("a", 120, h);
    renderFrames();

    expect(l.scrollTop).toBe(700);
  });

  it("lets a navigation move the list, then holds where it left it", () => {
    const l = list(ROWS);
    const h = hold(l.el);
    l.readerScrollsTo(700);
    settle();

    act(() => h.navigated());
    l.moveTo(900);
    expect(l.rowTop("d")).toBe(0);
    l.resize("a", 120, h);
    renderFrames(1);
    expect(l.scrollTop).toBe(900);

    renderFrames();
    expect(l.rowTop("d")).toBe(0);
  });

  it("takes a scroll from elsewhere as the new reading position", () => {
    const l = list(ROWS);
    const h = hold(l.el);
    l.readerScrollsTo(700);
    settle();

    // Find in page scrolls with no input; nothing was being corrected.
    l.moveTo(300);
    const before = l.rowTop("b");
    l.resize("a", 120, h);
    renderFrames();

    expect(l.rowTop("b")).toBe(before);
  });
});
