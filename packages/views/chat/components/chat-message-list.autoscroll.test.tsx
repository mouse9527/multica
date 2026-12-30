import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nProvider } from "@multica/core/i18n/react";
import { useAppearanceStore } from "@multica/core/appearance";
import { chatKeys } from "@multica/core/chat/queries";
import type { TaskMessagePayload } from "@multica/core/types";
import type { ReactElement } from "react";
import enChat from "../../locales/en/chat.json";
import { ChatMessageList, type ChatMessageEnterTransition } from "./chat-message-list";
import { resetRevealedLists } from "./stick-to-bottom";
import { getSavedChatScroll, resetChatViewMemory, saveChatScroll } from "./chat-view-memory";

// Auto-scroll wiring: the list must keep the live end visible through streaming
// growth and composer resizes, releasing only on real reader input. The latch
// decision table is canonical in transcript-follow.test.ts and the scroll
// geometry in stick-to-bottom.test.ts; this suite drives the real component
// through the DOM signals those decisions are wired to. Reader gestures here
// are wheel INPUT followed by the scroll it causes — position-only moves model
// the browser (clamps), input-led moves model the reader.

// Virtuoso cannot render rows in jsdom's zero-height viewport. The stub keeps
// the row count visible, surfaces `followOutput` verdicts as attributes,
// captures `totalListHeightChanged` so the harness can report content growth
// the way the real Virtuoso does, and answers `scrollToIndex` by moving the
// scroller to the bottom — the real component's job, and the only route the
// bottom-stick may take (MUL-6879).
let reportContentHeightChanged: (() => void) | undefined;
let pinCalls: unknown[] = [];
let scrollToCalls: unknown[] = [];
let scrollToLastItemEnd: (() => void) | undefined;

vi.mock("react-virtuoso", () => ({
  Virtuoso: ({
    ref,
    data,
    itemContent,
    computeItemKey,
    followOutput,
    totalListHeightChanged,
  }: {
    ref?: { current: unknown } | ((handle: unknown) => void);
    data: unknown[];
    itemContent: (i: number, item: unknown) => ReactElement;
    computeItemKey: (i: number, item: unknown) => string;
    followOutput?: boolean | "smooth" | "auto" | ((atBottom: boolean) => "smooth" | "auto" | false);
    totalListHeightChanged?: () => void;
  }) => {
    reportContentHeightChanged = totalListHeightChanged;
    const handle = {
      scrollToIndex: (location: unknown) => {
        pinCalls.push(location);
        scrollToLastItemEnd?.();
      },
      scrollTo: (location: unknown) => {
        scrollToCalls.push(location);
        scrollToLastItemEnd?.();
      },
    };
    if (typeof ref === "function") ref(handle);
    else if (ref) ref.current = handle;
    const evalFollow = (atBottom: boolean) =>
      typeof followOutput === "function" ? followOutput(atBottom) : followOutput;
    return (
      <div
        data-testid="virtuoso-rows"
        data-follow-at-bottom={String(evalFollow(true))}
        data-follow-away-from-bottom={String(evalFollow(false))}
      >
        {data.map((item, i) => (
          <div key={computeItemKey(i, item)} data-row-key={computeItemKey(i, item)}>
            {itemContent(i, item)}
          </div>
        ))}
      </div>
    );
  },
}));

const TEST_RESOURCES = { en: { chat: enChat } };
const TASK_ID = "6af44cbe-80ab-4dfe-b07d-bd3cfd588f4d";

const VIEWPORT = 600;

interface FakeObserver {
  targets: Element[];
  fire: () => void;
}

let observers: FakeObserver[] = [];
let animationFrames = new Map<number, FrameRequestCallback>();
let nextAnimationFrameId = 1;

function observedTargets(): Element[] {
  return observers.flatMap((o) => o.targets);
}

function fireResizeObservers() {
  act(() => {
    for (const observer of observers) observer.fire();
  });
}

function renderFrame() {
  const callbacks = [...animationFrames.values()];
  animationFrames.clear();
  now += 16;
  for (const callback of callbacks) callback(now);
}

// Confirmed motion gets a short settle window; tests control that clock.
let now = 0;
function gestureSettles() {
  now += 301;
}

// For tests that run under `vi.useFakeTimers({ toFake: ["setTimeout",
// "clearTimeout"] })`: the settle window passes and a pin touch deferred is
// decided.
function touchSettles() {
  now += 301;
  act(() => {
    vi.advanceTimersByTime(301);
  });
}

beforeEach(() => {
  observers = [];
  animationFrames = new Map();
  nextAnimationFrameId = 1;
  reportContentHeightChanged = undefined;
  pinCalls = [];
  scrollToCalls = [];
  scrollToLastItemEnd = undefined;
  now = 0;
  vi.spyOn(Date, "now").mockImplementation(() => now);
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
    const id = nextAnimationFrameId++;
    animationFrames.set(id, callback);
    return id;
  });
  vi.stubGlobal("cancelAnimationFrame", (id: number) => {
    animationFrames.delete(id);
  });
  vi.stubGlobal(
    "ResizeObserver",
    class {
      targets: Element[] = [];
      constructor(private callback: () => void) {
        observers.push(this as unknown as FakeObserver);
      }
      observe(target: Element) {
        this.targets.push(target);
      }
      unobserve(target: Element) {
        this.targets = this.targets.filter((t) => t !== target);
      }
      disconnect() {
        this.targets = [];
        observers = observers.filter((o) => (o as unknown as this) !== this);
      }
      fire() {
        this.callback();
      }
    },
  );
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

interface Scroller {
  el: HTMLElement;
  scrollTop: number;
  distanceFromBottom(): number;
  /** A streamed chunk grew the content; Virtuoso reports the new height. */
  grow(px: number): void;
  /** Virtuoso reports a new height, and React commits it right after. */
  growOnCommit(px: number): Promise<void>;
  /** Content shrank (a fold closing); the browser clamps scrollTop. */
  shrinkContent(px: number): void;
  /** The composer collapsed, giving the list `px` back; scrollTop clamps. */
  growViewport(px: number): void;
  /** The composer grew, taking `px` off the list's height. */
  shrinkViewport(px: number): void;
  /** Reader wheel input scrolling up by `px`, and the scroll it causes. */
  readerScrollsUp(px: number): void;
  /** Starts a one-finger touch gesture at `clientY`. */
  touchStart(clientY: number): void;
  /** Moves that finger and then scrolls the list up by `scrollPx`. */
  touchMove(clientY: number, scrollPx: number): void;
  /**
   * Moves that finger, and the scroll it causes lands only after the next
   * rendering frame — touch scrolling runs off the main thread (iOS).
   */
  touchMoveScrollsLate(clientY: number, scrollPx: number): void;
  /** Moves that finger over a nested scroller: the list does not move. */
  touchMoveWithoutScroll(clientY: number): void;
  /**
   * The newest row grows by `growPx` and touch momentum scrolls the list up
   * by `scrollPx`; the scroll event sees both before Virtuoso reports the
   * new height.
   */
  growWhileMomentumScrollsUp(growPx: number, scrollPx: number): void;
  touchEnd(): void;
  /**
   * A row above the viewport is mounted and measured `px` taller than its
   * estimate. Virtuoso keeps the rows on screen in place (scrollTop moves with
   * the content), then reports the new total height.
   */
  rowAboveMeasured(px: number): void;
  /**
   * The newest row grows by `growPx` and touch momentum scrolls the list up
   * by `scrollPx`; Virtuoso's height callback sees both before the scroll
   * event does.
   */
  growSeenBeforeMomentumScroll(growPx: number, scrollPx: number): void;
  /**
   * In one frame a row above is measured `abovePx` taller (Virtuoso holds the
   * rows on screen in place), the newest row grows by `endPx`, and momentum
   * scrolls the list up by `scrollPx`.
   */
  rowAboveAndEndGrowWhileMomentumScrollsUp(abovePx: number, endPx: number, scrollPx: number): void;
  /**
   * Mounts a 200px row the way Virtuoso does as it comes into its rendered
   * window, starting `contentTop` px into the content.
   */
  mountRow(contentTop: number): HTMLElement;
  /** Virtuoso unmounts a row that left its rendered window. */
  unmountRow(row: HTMLElement): void;
  /** Touch momentum scrolls the list after the finger lifts. */
  touchMomentumScrollsUp(px: number): void;
  /** Reader wheel input landing `fromBottom` px above the live end. */
  readerScrollsTo(fromBottom: number): void;
  /**
   * Wheel input the list never consumed: it bubbles from a nested scroller
   * (or hits a list with nothing to scroll), so no scroll event follows.
   */
  wheelWithoutScroll(px: number): void;
  /** PageUp bubbling from a focused control inside a row. */
  pageUpFromRowControl(): void;
  /** Shift+Space (pages UP) bubbling from a focused control inside a row. */
  shiftSpaceFromRowControl(): void;
  /** The browser scrolls the list itself (answering a key), no input seen. */
  browserScrollsListUp(px: number): void;
  /** Every `scrollToIndex` the bottom-stick asked Virtuoso for. */
  pinCalls(): unknown[];
  /** Writes to `scrollTop` from outside Virtuoso — always a bug (MUL-6879). */
  directScrollTopWrites(): number;
}

function scroller(el: HTMLElement, initialContent = 2000): Scroller {
  // mouse9527/multica fork (M-555): `rowTop` is where the rows start in the
  // content. The rows' boxes follow from it and `scrollTop`, so they move on
  // screen only when the list scrolls, or when a row above changes size
  // without compensation.
  const state = {
    scrollTop: 0,
    contentHeight: initialContent,
    viewportHeight: VIEWPORT,
    rowTop: 0,
  };
  // Open at the bottom, matching Virtuoso's `initialTopMostItemIndex: LAST`.
  state.scrollTop = Math.max(0, state.contentHeight - state.viewportHeight);
  let directScrollTopWrites = 0;

  const originalRect = Element.prototype.getBoundingClientRect;
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (
    this: Element,
  ) {
    const contentTop = this.getAttribute("data-content-top");
    if (contentTop !== null) {
      const top = Number(contentTop) - state.scrollTop;
      return { top, bottom: top + 200 } as DOMRect;
    }
    if (!this.matches('[data-mc="chat-message"]')) return originalRect.call(this);
    const top = state.rowTop - state.scrollTop;
    return { top, bottom: top + state.contentHeight - state.rowTop } as DOMRect;
  });

  Object.defineProperties(el, {
    scrollHeight: { configurable: true, get: () => state.contentHeight },
    clientHeight: { configurable: true, get: () => state.viewportHeight },
    scrollTop: {
      configurable: true,
      get: () => state.scrollTop,
      set: (value: number) => {
        directScrollTopWrites++;
        state.scrollTop = value;
      },
    },
  });

  // What the mock Virtuoso does for `scrollToIndex({ index: "LAST", align:
  // "end" })`: the list moves its own scroller. Nothing else may write
  // scrollTop, so this bypasses the counted setter.
  scrollToLastItemEnd = () => {
    state.scrollTop = Math.max(0, state.contentHeight - state.viewportHeight);
  };
  pinCalls = [];
  scrollToCalls = [];

  const scrollEvent = () => {
    act(() => {
      el.dispatchEvent(new Event("scroll"));
    });
  };

  const touchEvent = (type: string, clientY?: number) => {
    const event = new Event(type, { bubbles: true }) as TouchEvent;
    const points =
      clientY === undefined
        ? []
        : [{ identifier: 1, clientY } satisfies Pick<Touch, "identifier" | "clientY">];
    Object.defineProperty(event, "touches", {
      value: points,
    });
    Object.defineProperty(event, "changedTouches", { value: points });
    return event;
  };

  // Reader input: the wheel delta the hook judges intent from, then the
  // scroll it produces. Wheel up is a negative deltaY.
  const wheelBy = (px: number) => {
    act(() => {
      el.dispatchEvent(new WheelEvent("wheel", { deltaY: -px }));
    });
    state.scrollTop -= px;
    scrollEvent();
  };

  // Browser clamp after the scrollable extent shrank: scrollTop drops to the
  // new maximum and a scroll event fires, with no input anywhere.
  const clampAfterShrink = () => {
    state.scrollTop = Math.min(
      state.scrollTop,
      Math.max(0, state.contentHeight - state.viewportHeight),
    );
    scrollEvent();
  };

  const contentChanged = () => {
    act(() => {
      reportContentHeightChanged?.();
    });
  };

  return {
    el,
    get scrollTop() {
      return state.scrollTop;
    },
    distanceFromBottom() {
      return Math.max(0, state.contentHeight - state.scrollTop - state.viewportHeight);
    },
    grow(px) {
      state.contentHeight += px;
      contentChanged();
    },
    async growOnCommit(px) {
      await act(async () => {
        reportContentHeightChanged?.();
        queueMicrotask(() => {
          state.contentHeight += px;
        });
      });
    },
    shrinkContent(px) {
      state.contentHeight -= px;
      clampAfterShrink();
      contentChanged();
    },
    growViewport(px) {
      state.viewportHeight += px;
      clampAfterShrink();
      fireResizeObservers();
    },
    shrinkViewport(px) {
      state.viewportHeight -= px;
      fireResizeObservers();
    },
    readerScrollsUp(px) {
      wheelBy(px);
    },
    touchStart(clientY) {
      act(() => {
        el.dispatchEvent(touchEvent("touchstart", clientY));
      });
    },
    touchMove(clientY, scrollPx) {
      act(() => {
        el.dispatchEvent(touchEvent("touchmove", clientY));
      });
      state.scrollTop -= scrollPx;
      scrollEvent();
    },
    touchMoveScrollsLate(clientY, scrollPx) {
      act(() => {
        el.dispatchEvent(touchEvent("touchmove", clientY));
      });
      act(() => {
        renderFrame();
      });
      state.scrollTop -= scrollPx;
      scrollEvent();
    },
    touchMoveWithoutScroll(clientY) {
      act(() => {
        el.dispatchEvent(touchEvent("touchmove", clientY));
      });
    },
    growWhileMomentumScrollsUp(growPx, scrollPx) {
      state.contentHeight += growPx;
      state.scrollTop -= scrollPx;
      scrollEvent();
      contentChanged();
    },
    touchEnd() {
      act(() => {
        el.dispatchEvent(touchEvent("touchend"));
      });
    },
    rowAboveMeasured(px) {
      state.rowTop += px;
      state.contentHeight += px;
      state.scrollTop += px;
      scrollEvent();
      contentChanged();
    },
    growSeenBeforeMomentumScroll(growPx, scrollPx) {
      state.contentHeight += growPx;
      state.scrollTop -= scrollPx;
      contentChanged();
      scrollEvent();
    },
    mountRow(contentTop) {
      const row = document.createElement("div");
      row.setAttribute("data-mc", "chat-message");
      row.setAttribute("data-content-top", String(contentTop));
      el.appendChild(row);
      return row;
    },
    unmountRow(row) {
      row.remove();
    },
    rowAboveAndEndGrowWhileMomentumScrollsUp(abovePx, endPx, scrollPx) {
      state.rowTop += abovePx;
      state.contentHeight += abovePx + endPx;
      state.scrollTop += abovePx - scrollPx;
      scrollEvent();
      contentChanged();
    },
    touchMomentumScrollsUp(px) {
      state.scrollTop -= px;
      scrollEvent();
    },
    readerScrollsTo(fromBottom) {
      wheelBy(fromBottom - this.distanceFromBottom());
    },
    wheelWithoutScroll(px) {
      const nested = document.createElement("pre");
      el.appendChild(nested);
      act(() => {
        nested.dispatchEvent(new WheelEvent("wheel", { deltaY: -px, bubbles: true }));
      });
    },
    pageUpFromRowControl() {
      const control = document.createElement("button");
      el.appendChild(control);
      act(() => {
        control.dispatchEvent(new KeyboardEvent("keydown", { key: "PageUp", bubbles: true }));
      });
    },
    shiftSpaceFromRowControl() {
      const control = document.createElement("button");
      el.appendChild(control);
      act(() => {
        control.dispatchEvent(
          new KeyboardEvent("keydown", { key: " ", shiftKey: true, bubbles: true }),
        );
      });
    },
    browserScrollsListUp(px) {
      state.scrollTop -= px;
      scrollEvent();
    },
    pinCalls() {
      return pinCalls;
    },
    directScrollTopWrites() {
      return directScrollTopWrites;
    },
  };
}

function taskMsg(seq: number, content: string): TaskMessagePayload {
  return { task_id: TASK_ID, seq, type: "text", content } as TaskMessagePayload;
}

function renderStreamingChat({
  contentHeight = 2000,
  revealKey,
  enterTransition,
  onRevealed,
  liveRow = true,
}: {
  /** False renders no rows, for tests that mount and unmount their own. */
  liveRow?: boolean;
  contentHeight?: number;
  revealKey?: string;
  enterTransition?: ChatMessageEnterTransition | null;
  onRevealed?: () => void;
} = {}) {
  const qc = new QueryClient();
  qc.setQueryData(chatKeys.taskMessages(TASK_ID), [taskMsg(0, "Looking into it. ")]);

  const content = (active: boolean) => (
    <I18nProvider locale="en" resources={TEST_RESOURCES}>
      <QueryClientProvider client={qc}>
        <ChatMessageList
          active={active}
          revealKey={revealKey}
          enterTransition={enterTransition}
          onRevealed={onRevealed}
          messages={[]}
          pendingTask={liveRow ? { task_id: TASK_ID, status: "running" } : null}
          availability={undefined}
        />
      </QueryClientProvider>
    </I18nProvider>
  );
  const view = render(content(true));

  const el = view.container.querySelector<HTMLElement>("[data-tab-scroll-root]");
  if (!el) throw new Error("chat list did not render a scroll container");

  return {
    qc,
    view,
    setActive: (active: boolean) => view.rerender(content(active)),
    scroll: scroller(el, contentHeight),
    rowCount: () => view.container.querySelectorAll("[data-row-key]").length,
    followsAtBottom: () =>
      view.container
        .querySelector("[data-follow-at-bottom]")
        ?.getAttribute("data-follow-at-bottom"),
    streamChunk: (seq: number) => {
      act(() => {
        qc.setQueryData<TaskMessagePayload[]>(
          chatKeys.taskMessages(TASK_ID),
          (old = []) => [...old, taskMsg(seq, `chunk ${seq} `)],
        );
        // mouse9527/multica fork (M-555): Query notifies its observers from a
        // zero-delay timeout; under fake timers let it run so the list renders.
        if (vi.isFakeTimers()) vi.advanceTimersByTime(0);
      });
    },
  };
}

describe("ChatMessageList auto-scroll", () => {
  it("stops following and reveal polling before a closing list unmounts", () => {
    const { view, scroll, setActive, followsAtBottom } = renderStreamingChat();
    const observedBefore = observedTargets().length;
    const measure = vi.spyOn(scroll.el, "getBoundingClientRect");
    const staleHeightCallback = reportContentHeightChanged;

    setActive(false);

    expect(view.container.contains(scroll.el)).toBe(true);
    expect(followsAtBottom()).toBe("false");
    expect(observedTargets()).toHaveLength(observedBefore - 1);
    scroll.grow(120);
    scroll.shrinkViewport(72);
    scroll.browserScrollsListUp(100);
    act(() => staleHeightCallback?.());
    for (let frame = 0; frame < 20; frame++) act(() => renderFrame());

    expect(scroll.pinCalls()).toHaveLength(0);
    expect(measure).not.toHaveBeenCalled();
  });

  it("resumes following if a closing list is reopened before unmount", () => {
    const { scroll, setActive, followsAtBottom } = renderStreamingChat();

    setActive(false);
    scroll.grow(120);
    setActive(true);
    scroll.grow(120);

    expect(followsAtBottom()).toBe("auto");
    expect(scroll.pinCalls()).toHaveLength(1);
    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("preserves the reader's released follow across an interrupted close", () => {
    const { scroll, setActive, followsAtBottom } = renderStreamingChat();

    scroll.readerScrollsUp(240);
    setActive(false);
    scroll.grow(120);
    setActive(true);
    scroll.grow(120);

    expect(followsAtBottom()).toBe("false");
    expect(scroll.pinCalls()).toHaveLength(0);
    expect(scroll.distanceFromBottom()).toBe(480);
  });

  it("follows a streaming reply whose row count never changes", () => {
    const { scroll, streamChunk, rowCount } = renderStreamingChat();

    const rowsBefore = rowCount();
    for (let seq = 1; seq <= 30; seq++) {
      streamChunk(seq);
      scroll.grow(180);
    }

    expect(rowCount()).toBe(rowsBefore);
    expect(scroll.distanceFromBottom()).toBe(0);
  });

  // MUL-6879: the pin used to write `scrollTop = scrollHeight - clientHeight`
  // on the container. In a virtualised list that height is an estimate over
  // the unrendered rows, so the pin landed Virtuoso somewhere it then
  // re-measured, moving the estimate — and the next height change pinned
  // again. The loop swallowed the reader's wheel scrolls, leaving the list
  // shaking and immovable. Corrections must go through Virtuoso.
  it("corrects through Virtuoso rather than writing scrollTop on the container", () => {
    const { scroll } = renderStreamingChat();

    scroll.grow(180);
    scroll.shrinkViewport(72);

    expect(scroll.pinCalls()).toEqual([
      { index: "LAST", align: "end" },
      { index: "LAST", align: "end" },
    ]);
    expect(scroll.directScrollTopWrites()).toBe(0);
  });

  // MUL-6879: Virtuoso opens the list by scrolling to where it PREDICTS the
  // newest message is, paints there, and only then measures the rows and
  // corrects — so the first painted frame showed the wrong part of the
  // conversation and the next one jumped. Readiness is judged from the
  // newest row's own box, because during the estimate the scroll geometry
  // reports the viewport as being at the live end.
  it("stays hidden until the newest message has actually landed at the bottom", () => {
    const { view, scroll } = renderStreamingChat();

    const box = (el: Element, top: number, bottom: number) => {
      el.getBoundingClientRect = () => ({ top, bottom }) as DOMRect;
    };
    box(scroll.el, 0, VIEWPORT);
    const liveEndRow = view.container.querySelector("[data-chat-live-end]");
    if (!liveEndRow) throw new Error("the newest row is not marked as the live end");

    const frames = (count: number) => {
      for (let i = 0; i < count; i++) act(() => renderFrame());
    };

    expect(scroll.el.className).toContain("invisible");

    // Rows are on screen, but sitting where the estimate put them: below the
    // fold, still to be corrected. This is the frame that used to flicker.
    box(liveEndRow, 4600, 5200);
    frames(20);
    expect(scroll.el.className).toContain("invisible");

    // The correction lands and the newest row reaches the bottom — but the
    // list holds until the content has stopped moving there.
    box(liveEndRow, VIEWPORT - 200, VIEWPORT - 16);
    frames(2);
    expect(scroll.el.className).toContain("invisible");

    frames(20);
    expect(scroll.el.className).not.toContain("invisible");
  });

  // A row settling after its first paint — an image decoding, a code block
  // highlighting — moves the content under a reader pinned to the bottom.
  // Reaching the live end once is not enough to reveal (MUL-6879).
  it("keeps waiting while rows are still changing size at the live end", () => {
    const { view, scroll } = renderStreamingChat();

    const box = (el: Element, top: number, bottom: number) => {
      el.getBoundingClientRect = () => ({ top, bottom }) as DOMRect;
    };
    box(scroll.el, 0, VIEWPORT);
    const liveEndRow = view.container.querySelector("[data-chat-live-end]");
    if (!liveEndRow) throw new Error("the newest row is not marked as the live end");
    box(liveEndRow, VIEWPORT - 200, VIEWPORT - 16);

    // Content keeps arriving: every settle window restarts.
    for (let i = 0; i < 6; i++) {
      scroll.grow(120);
      act(() => renderFrame());
      act(() => renderFrame());
    }
    expect(scroll.el.className).toContain("invisible");

    // It stops, and the list appears.
    for (let i = 0; i < 20; i++) act(() => renderFrame());
    expect(scroll.el.className).not.toContain("invisible");
  });

  // MUL-8417: the floating window remounts its list on every open. A
  // conversation already revealed in this page session has no cold content left
  // to settle, so it shows as soon as it lands — but it still has to land.
  describe("revealing a conversation again", () => {
    const frames = (count: number) => {
      for (let i = 0; i < count; i++) act(() => renderFrame());
    };
    const mountAtLiveEnd = (options: Parameters<typeof renderStreamingChat>[0]) => {
      const chat = renderStreamingChat(options);
      const box = (el: Element, top: number, bottom: number) => {
        el.getBoundingClientRect = () => ({ top, bottom }) as DOMRect;
      };
      box(chat.scroll.el, 0, VIEWPORT);
      const liveEndRow = chat.view.container.querySelector("[data-chat-live-end]");
      if (!liveEndRow) throw new Error("the newest row is not marked as the live end");
      return {
        ...chat,
        land: () => box(liveEndRow, VIEWPORT - 200, VIEWPORT - 16),
        predictBelowFold: () => box(liveEndRow, 4600, 5200),
      };
    };

    beforeEach(() => resetRevealedLists());

    it("skips the settle window once the conversation has been revealed", () => {
      const first = mountAtLiveEnd({ revealKey: "session-1" });
      first.land();
      frames(2);
      expect(first.scroll.el.className).toContain("invisible");
      frames(20);
      expect(first.scroll.el.className).not.toContain("invisible");
      first.view.unmount();

      const again = mountAtLiveEnd({ revealKey: "session-1" });
      expect(again.scroll.el.className).toContain("invisible");
      again.predictBelowFold();
      frames(20);
      expect(again.scroll.el.className).toContain("invisible");

      again.land();
      frames(2);
      expect(again.scroll.el.className).not.toContain("invisible");
    });

    it("still settles a conversation it has not revealed", () => {
      const first = mountAtLiveEnd({ revealKey: "session-1" });
      first.land();
      frames(20);
      first.view.unmount();

      const other = mountAtLiveEnd({ revealKey: "session-2" });
      other.land();
      frames(2);
      expect(other.scroll.el.className).toContain("invisible");
    });

    it("still settles every mount of an unnamed list", () => {
      const first = mountAtLiveEnd({});
      first.land();
      frames(20);
      first.view.unmount();

      const again = mountAtLiveEnd({});
      again.land();
      frames(2);
      expect(again.scroll.el.className).toContain("invisible");
    });

    it("reports the reveal, and again when a closing list is reopened", () => {
      const onRevealed = vi.fn();
      const chat = mountAtLiveEnd({ revealKey: "session-1", onRevealed });
      chat.land();
      frames(2);
      expect(onRevealed).not.toHaveBeenCalled();
      frames(20);
      expect(onRevealed).toHaveBeenCalledTimes(1);

      chat.setActive(false);
      expect(onRevealed).toHaveBeenCalledTimes(1);
      chat.setActive(true);
      expect(onRevealed).toHaveBeenCalledTimes(2);
    });
  });

  it("keeps the newest content clear of a composer that grew", () => {
    const { scroll } = renderStreamingChat();

    scroll.shrinkViewport(72);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("stays pinned when the composer collapses", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    streamChunk(1);
    scroll.grow(180);
    scroll.growViewport(72);

    for (let seq = 2; seq <= 3; seq++) {
      streamChunk(seq);
      scroll.grow(180);
    }

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("stays pinned when content shrinks", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    streamChunk(1);
    scroll.grow(180);
    scroll.shrinkContent(400);

    for (let seq = 2; seq <= 3; seq++) {
      streamChunk(seq);
      scroll.grow(180);
    }

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  // The base behavior `atBottomThreshold` always granted: a trackpad nudge
  // inside the edge zone is not the reader leaving.
  it("keeps following after a small trackpad nudge near the live end", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.readerScrollsUp(2);
    gestureSettles();

    streamChunk(1);
    scroll.grow(180);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("releases when touch momentum carries a flick past the threshold", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.touchStart(100);
    scroll.touchMove(115, 15);
    scroll.touchEnd();
    scroll.touchMomentumScrollsUp(15);
    const parked = scroll.scrollTop;

    streamChunk(1);
    scroll.grow(180);

    expect(scroll.scrollTop).toBe(parked);
  });

  it("leaves a fractional touch drag in progress", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

    scroll.touchStart(100);
    scroll.touchMove(112, 12.5);
    streamChunk(1);

    expect(scroll.distanceFromBottom()).toBe(12.5);
    expect(followsAtBottom()).toBe("auto");
    scroll.touchEnd();
  });

  it("resumes pinning after a sub-threshold touch ends", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.touchStart(100);
    scroll.touchMove(112, 12);
    scroll.touchEnd();
    gestureSettles();
    streamChunk(1);
    scroll.grow(180);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  // mouse9527/multica fork (M-555): on iOS a reader flicking up from the
  // bottom was pulled straight back. The drag's scrolls landed after their
  // touch frame, so none counted as the reader's, and the first momentum
  // scroll — or a row above being measured as it came into range — pinned the
  // list to the bottom. A touch gesture is now judged by how far the rows on
  // screen moved.
  describe("touch gestures (M-555)", () => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    });

    it("leaves a flick alone when its scrolls land late and rows above are measured", () => {
      const { scroll } = renderStreamingChat({ contentHeight: 4000 });

      scroll.touchStart(100);
      scroll.touchMoveScrollsLate(110, 10);
      scroll.touchMoveScrollsLate(125, 15);
      scroll.touchEnd();
      scroll.touchMomentumScrollsUp(30);
      scroll.rowAboveMeasured(240);
      scroll.touchMomentumScrollsUp(40);
      scroll.rowAboveMeasured(180);
      scroll.touchMomentumScrollsUp(50);
      const parked = scroll.scrollTop;
      touchSettles();
      scroll.rowAboveMeasured(120);

      expect(scroll.pinCalls()).toHaveLength(0);
      expect(scroll.distanceFromBottom()).toBe(145);
      expect(scroll.scrollTop).toBe(parked + 120);
    });

    it("credits a quick flick whose scrolls all land after the finger lifts", () => {
      const { scroll, streamChunk, followsAtBottom } = renderStreamingChat({ contentHeight: 4000 });

      scroll.touchStart(100);
      scroll.touchMoveWithoutScroll(110);
      scroll.touchMoveWithoutScroll(130);
      scroll.touchEnd();
      scroll.touchMomentumScrollsUp(30);
      scroll.touchMomentumScrollsUp(60);
      scroll.touchMomentumScrollsUp(60);
      touchSettles();
      streamChunk(1);
      scroll.grow(180);

      expect(followsAtBottom()).toBe("false");
      expect(scroll.pinCalls()).toHaveLength(0);
      expect(scroll.distanceFromBottom()).toBe(330);
    });

    it("leaves a swipe where it ended when rows above are measured after it", () => {
      const { scroll, streamChunk } = renderStreamingChat({ contentHeight: 4000 });

      scroll.touchStart(100);
      scroll.touchMove(160, 60);
      scroll.touchEnd();
      touchSettles();
      scroll.rowAboveMeasured(200);

      expect(scroll.pinCalls()).toHaveLength(0);
      expect(scroll.distanceFromBottom()).toBe(60);

      // Past the release distance: a streamed chunk leaves the reader there.
      const parked = scroll.scrollTop;
      streamChunk(1);
      scroll.grow(150);
      expect(scroll.scrollTop).toBe(parked);
    });

    it("brings a final chunk that lands just after a nested-scroller drag into view once the touch settles", () => {
      const { scroll, streamChunk } = renderStreamingChat();

      scroll.touchStart(100);
      scroll.touchMoveWithoutScroll(130);
      scroll.touchEnd();
      streamChunk(1);
      scroll.grow(150);
      expect(scroll.distanceFromBottom()).toBe(150); // held off while the touch settles

      touchSettles();

      expect(scroll.distanceFromBottom()).toBe(0);
    });

    it("does not count growth at the end as the reader's swipe when a scroll sees it first", () => {
      const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

      scroll.touchStart(100);
      scroll.touchMove(112, 12);
      scroll.touchEnd();
      scroll.growWhileMomentumScrollsUp(150, 5); // the reader took 17px, not 167px
      streamChunk(1);
      expect(followsAtBottom()).toBe("auto");

      touchSettles();

      expect(scroll.distanceFromBottom()).toBe(0);
    });

    it("counts the reader's swipe when the height callback sees it before the scroll does", () => {
      const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

      scroll.touchStart(100);
      scroll.touchMove(120, 20);
      scroll.touchEnd();
      scroll.growSeenBeforeMomentumScroll(150, 110); // the reader took 130px
      streamChunk(1);
      expect(followsAtBottom()).toBe("false");

      touchSettles();

      expect(scroll.pinCalls()).toHaveLength(0);
      expect(scroll.distanceFromBottom()).toBe(280);
    });

    // Virtuoso renders only the rows near the viewport, so a fast flick
    // unmounts the row a sample was measured on and mounts new ones.
    it("keeps the reader's swipe when the measured row is unmounted mid-flick", () => {
      const { scroll } = renderStreamingChat({ contentHeight: 4000, liveRow: false });
      const first = scroll.mountRow(3500);
      scroll.mountRow(3700);

      scroll.touchStart(100);
      scroll.touchMove(120, 20);
      scroll.touchEnd();
      scroll.unmountRow(first);
      scroll.mountRow(3200);
      scroll.touchMomentumScrollsUp(110); // the reader took 130px
      touchSettles();

      expect(scroll.pinCalls()).toHaveLength(0);
      expect(scroll.distanceFromBottom()).toBe(130);
    });

    it("keeps the reader's swipe when every measured row is swapped out mid-flick", () => {
      const { scroll } = renderStreamingChat({ contentHeight: 4000, liveRow: false });
      const rows = [scroll.mountRow(3500), scroll.mountRow(3700)];

      scroll.touchStart(100);
      scroll.touchMove(120, 20);
      scroll.touchEnd();
      for (const row of rows) scroll.unmountRow(row);
      scroll.mountRow(3100);
      scroll.mountRow(3300);
      scroll.touchMomentumScrollsUp(110); // the reader took 130px
      touchSettles();

      expect(scroll.pinCalls()).toHaveLength(0);
      expect(scroll.distanceFromBottom()).toBe(130);
    });

    it("keeps following when a row above, the newest row and a swipe all move in one frame", () => {
      const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

      scroll.touchStart(100);
      scroll.touchMove(112, 12);
      scroll.touchEnd();
      scroll.rowAboveAndEndGrowWhileMomentumScrollsUp(80, 150, 5); // the reader took 17px
      streamChunk(1);
      expect(followsAtBottom()).toBe("auto");

      touchSettles();

      expect(scroll.distanceFromBottom()).toBe(0);
    });
  });

  it("re-engages when a touch drags a released list back to the live end", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat({ contentHeight: 4000 });

    scroll.touchStart(100);
    scroll.touchMove(200, 100);
    scroll.touchEnd();
    gestureSettles();
    expect(followsAtBottom()).toBe("false");

    scroll.touchStart(200);
    scroll.touchMove(120, -80);
    expect(followsAtBottom()).toBe("auto");
    scroll.touchEnd();
    gestureSettles();
    streamChunk(1);
    scroll.grow(180);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("stays at the bottom while rows above and the newest row settle their heights", () => {
    const { scroll } = renderStreamingChat({ contentHeight: 4000 });

    scroll.rowAboveMeasured(240);
    scroll.grow(36); // a reference card in the newest message loads
    scroll.rowAboveMeasured(-40);
    scroll.grow(12);

    expect(scroll.distanceFromBottom()).toBe(0);
    expect(scroll.directScrollTopWrites()).toBe(0);
  });

  it("releases immediately on a single wheel notch and accumulates sub-threshold ticks during a fast stream", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    streamChunk(1);
    scroll.grow(180);

    // 10px sub-threshold ticks each answered by a chunk that pins back still
    // accumulate across pins and release on the third tick (30px > 24px).
    for (let seq = 2; seq <= 4; seq++) {
      scroll.readerScrollsUp(10);
      streamChunk(seq);
      scroll.grow(180);
    }
    const parked = scroll.scrollTop;
    gestureSettles();
    streamChunk(5);
    scroll.grow(180);

    expect(scroll.scrollTop).toBe(parked);
    expect(scroll.distanceFromBottom()).toBe(370);
  });

  it("releases on a single 60px mouse wheel notch without yanking back during streaming", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    streamChunk(1);
    scroll.grow(180);
    const pinsBefore = scroll.pinCalls().length;

    scroll.readerScrollsUp(60);
    const parked = scroll.scrollTop;

    for (let seq = 2; seq <= 5; seq++) {
      streamChunk(seq);
      scroll.grow(180);
    }

    expect(scroll.scrollTop).toBe(parked);
    expect(scroll.pinCalls().length).toBe(pinsBefore);
  });

  it("releases when streaming grows scrollHeight in the same frame as an upward wheel scroll", () => {
    const { scroll, streamChunk } = renderStreamingChat();
    const pinsBefore = scroll.pinCalls().length;

    // Simulate a streaming chunk growing scrollHeight right before the scroll
    // event for the reader's wheel-up fires (mixed scrollHeight + scrollTop).
    act(() => {
      scroll.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -60 }));
    });
    scroll.grow(120);
    // Reset pinsBefore after the pre-scroll resize pin, then deliver the wheel's scroll.
    const pinsAfterGrow = scroll.pinCalls().length;
    scroll.readerScrollsUp(60);
    const parked = scroll.scrollTop;

    streamChunk(1);
    scroll.grow(240);

    expect(scroll.scrollTop).toBe(parked);
    expect(scroll.pinCalls().length).toBe(pinsAfterGrow);
    expect(pinsAfterGrow).toBeGreaterThanOrEqual(pinsBefore);
  });

  it("pins to a height React commits after Virtuoso reports it, without waiting a frame", async () => {
    const { scroll } = renderStreamingChat();
    await scroll.growOnCommit(35);
    expect(scroll.distanceFromBottom()).toBe(0);

    // Same growth, but the reader has scrolled away: nothing moves.
    scroll.readerScrollsUp(120);
    const parked = scroll.scrollTop;
    await scroll.growOnCommit(35);
    expect(scroll.scrollTop).toBe(parked);
  });

  it("does not re-engage when content shrinks (e.g. ThinkingStream auto-collapse) while scrolled up", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.readerScrollsTo(200);
    gestureSettles();
    const pinsBefore = scroll.pinCalls().length;

    // ThinkingStream auto-collapses by 250px, clamping distance to 0 without downward input.
    scroll.shrinkContent(250);
    const parked = scroll.scrollTop;

    // Subsequent final-answer streaming must NOT yank the reader down.
    streamChunk(1);
    scroll.grow(300);

    expect(scroll.scrollTop).toBe(parked);
    expect(scroll.pinCalls().length).toBe(pinsBefore);
  });

  it("blocks unsolicited scrollEl.scrollTo retries (react-virtuoso scrollToIndex loop) once scrolled up", () => {
    const { scroll } = renderStreamingChat();
    const nativeScrollTo = vi.fn();
    // Re-render with a fresh container that already has a native scrollTo to verify the guard.
    scroll.el.scrollTo = nativeScrollTo;

    // Fresh render where scrollTo exists before useStickToBottom attaches.
    resetChatViewMemory();
    const qc = new QueryClient();
    qc.setQueryData(chatKeys.taskMessages(TASK_ID), [taskMsg(0, "Streaming...")]);
    const origProtoScrollTo = HTMLElement.prototype.scrollTo;
    const protoSpy = vi.fn();
    HTMLElement.prototype.scrollTo = protoSpy;
    try {
      const view2 = render(
        <I18nProvider locale="en" resources={TEST_RESOURCES}>
          <QueryClientProvider client={qc}>
            <ChatMessageList
              active
              revealKey="retry-guard"
              messages={[]}
              pendingTask={{ task_id: TASK_ID, status: "running" }}
              availability={undefined}
            />
          </QueryClientProvider>
        </I18nProvider>,
      );
      const el2 = view2.container.querySelector<HTMLElement>("[data-tab-scroll-root]")!;
      const sc2 = scroller(el2, 2000);

      // While following, Virtuoso's scrollTo is allowed.
      el2.scrollTo({ top: 1400, behavior: "auto" });
      expect(protoSpy).toHaveBeenCalledTimes(1);

      // Once user scrolls up, unsolicited scrollTo retries are blocked.
      sc2.readerScrollsUp(120);
      el2.scrollTo({ top: 1600, behavior: "auto" });
      expect(protoSpy).toHaveBeenCalledTimes(1);

      view2.unmount();
    } finally {
      HTMLElement.prototype.scrollTo = origProtoScrollTo;
    }
  });

  it("starts disengaged when returning to a saved scrolled-up session while streaming", () => {
    resetChatViewMemory();
    saveChatScroll("restored-sess", { atEnd: false, scrollTop: 400 });
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat({
      revealKey: "restored-sess",
    });

    expect(followsAtBottom()).toBe("false");
    const pinsBefore = scroll.pinCalls().length;
    const scrollToBefore = scrollToCalls.length;
    streamChunk(1);
    scroll.grow(240);

    expect(scroll.pinCalls().length).toBe(pinsBefore);
    expect(scrollToCalls.length).toBe(scrollToBefore);
    resetChatViewMemory();
  });

  it("re-engages auto-follow when keyboard End or PageDown returns to the bottom on a later animation frame", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

    // Scroll up 320px -> disengaged.
    scroll.readerScrollsTo(320);
    gestureSettles();
    expect(followsAtBottom()).toBe("false");

    // Focus a row button and press End; Chromium starts smooth-scrolling on frame N+1.
    const control = document.createElement("button");
    scroll.el.appendChild(control);
    act(() => {
      control.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true }));
    });
    act(() => renderFrame());
    scroll.browserScrollsListUp(-320); // scrolls DOWN 320px to bottom

    expect(followsAtBottom()).toBe("auto");
    streamChunk(1);
    scroll.grow(65);
    expect(scroll.distanceFromBottom()).toBe(0);

    // Repeat with PageDown landing 25px from bottom (inside REENGAGE_EDGE_PX).
    scroll.readerScrollsTo(320);
    gestureSettles();
    expect(followsAtBottom()).toBe("false");

    act(() => {
      control.dispatchEvent(new KeyboardEvent("keydown", { key: "PageDown", bubbles: true }));
    });
    act(() => renderFrame());
    scroll.browserScrollsListUp(-295); // scrolls DOWN 295px -> distance = 25px

    expect(followsAtBottom()).toBe("auto");
    streamChunk(2);
    scroll.grow(65);
    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("does not re-engage when a control consumes Space/End or content collapses after a keypress", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

    scroll.readerScrollsTo(200);
    gestureSettles();
    expect(followsAtBottom()).toBe("false");

    // Plain Space on a button activates the button rather than scrolling.
    const btn = document.createElement("button");
    scroll.el.appendChild(btn);
    act(() => {
      btn.dispatchEvent(new KeyboardEvent("keydown", { key: " ", bubbles: true }));
    });
    // Content shrinks (e.g. fold collapses) — must not re-engage.
    scroll.shrinkContent(250);
    expect(followsAtBottom()).toBe("false");

    // End inside an input moves caret rather than scrolling the list.
    const input = document.createElement("input");
    scroll.el.appendChild(input);
    act(() => {
      input.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true }));
    });
    const parked = scroll.scrollTop;
    streamChunk(1);
    scroll.grow(120);
    expect(followsAtBottom()).toBe("false");
    expect(scroll.scrollTop).toBe(parked);
  });

  it("persists actual follow state across unmount and remount after scrolling up 80px", () => {
    resetChatViewMemory();
    const first = renderStreamingChat({ revealKey: "roundtrip-80px" });

    // Scroll up 80px (disengaged > 24px, but still inside the old 120px isAtLiveEnd band).
    first.scroll.readerScrollsUp(80);
    const parkedScrollTop = first.scroll.scrollTop;
    expect(first.followsAtBottom()).toBe("false");
    // Flush the scroll-recorder animation frame before unmounting.
    act(() => renderFrame());

    first.view.unmount();
    expect(getSavedChatScroll("roundtrip-80px")).toEqual({
      atEnd: false,
      scrollTop: parkedScrollTop,
    });

    // Remounting the same session restores the saved offset and stays disengaged.
    scrollToCalls = [];
    const second = renderStreamingChat({ revealKey: "roundtrip-80px" });
    expect(second.followsAtBottom()).toBe("false");
    const pinsBefore = second.scroll.pinCalls().length;
    const scrollToBefore = scrollToCalls.length;

    second.streamChunk(1);
    second.scroll.grow(180);

    expect(second.scroll.pinCalls().length).toBe(pinsBefore);
    expect(scrollToCalls.length).toBe(scrollToBefore);
    second.view.unmount();

    // Closing while actively following (`active: true -> false`, e.g. Floating
    // Chat fade-out) still records `atEnd: true` so reopen follows.
    const activeBottom = renderStreamingChat({ revealKey: "roundtrip-bottom" });
    activeBottom.scroll.readerScrollsUp(2);
    activeBottom.setActive(false);
    act(() => renderFrame());
    activeBottom.view.unmount();
    expect(getSavedChatScroll("roundtrip-bottom")?.atEnd).toBe(true);
    resetChatViewMemory();
  });

  // Discrete mouse wheel at reading pace: one notch per event, spaced past
  // the intent window. Release must not require a single fast burst.
  it("releases for wheel notches spaced past the intent window", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.readerScrollsUp(15);
    gestureSettles();
    scroll.readerScrollsUp(15);
    gestureSettles();
    const parked = scroll.scrollTop;

    streamChunk(1);
    scroll.grow(180);

    expect(scroll.scrollTop).toBe(parked);
  });

  // A reply's final chunk always exists and has a whole intent window to land
  // in after any small nudge; no later event will re-evaluate a declined pin.
  it("pins a chunk that lands inside the reader's intent window", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.readerScrollsUp(2);
    streamChunk(1);
    scroll.grow(180);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("honors Shift+Space paging from a focused row control", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.shiftSpaceFromRowControl();
    scroll.browserScrollsListUp(VIEWPORT);
    const parked = scroll.scrollTop;
    gestureSettles();

    streamChunk(1);
    scroll.grow(180);

    expect(scroll.scrollTop).toBe(parked);
  });

  it("leaves the viewport alone once the reader scrolls up to read history", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.readerScrollsTo(900);
    gestureSettles();
    const parked = scroll.scrollTop;

    streamChunk(1);
    scroll.grow(500);
    scroll.shrinkViewport(72);

    expect(scroll.scrollTop).toBe(parked);
  });

  // mouse9527/multica fork (M-360): what a Super Agent chat goes through while
  // the reader is up in its history — run events streaming, rows arriving, the
  // list's box shrinking and growing back (a banner or the header changing
  // height). Row indices across refetches are covered in
  // chat-message-list.history-anchor.test.tsx.
  it("leaves a reader in history alone through run events, new rows and a resized list box", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

    scroll.readerScrollsTo(900);
    gestureSettles();
    const parked = scroll.scrollTop;

    for (let seq = 1; seq <= 5; seq++) {
      streamChunk(seq);
      scroll.grow(200);
    }
    scroll.shrinkViewport(48);
    scroll.growViewport(48);

    expect(followsAtBottom()).toBe("false");
    expect(scroll.pinCalls()).toHaveLength(0);
    expect(scroll.scrollTop).toBe(parked);
  });

  // Wheel over a capped code block scrolls the block; the event bubbles to
  // the list without moving it. Unconsumed input must not release the follow.
  it("keeps following through wheel input the list never consumed", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.wheelWithoutScroll(200);
    gestureSettles();

    streamChunk(1);
    scroll.grow(180);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("pins a system shift after nested scrolling left input unconsumed", () => {
    const { scroll } = renderStreamingChat();

    scroll.wheelWithoutScroll(300);
    renderFrame();
    scroll.browserScrollsListUp(200);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  it("keeps following after a flick on a conversation too short to scroll", () => {
    const { scroll, streamChunk } = renderStreamingChat({ contentHeight: 400 });

    scroll.wheelWithoutScroll(200);
    gestureSettles();

    for (let seq = 1; seq <= 8; seq++) {
      streamChunk(seq);
      scroll.grow(180);
    }

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  // Focus sits on a row control, the reader presses PageUp, and the browser
  // scrolls the list. The scroll confirms the staged key intent: the reader
  // is released, not pinned back over their own keypress.
  it("honors keyboard paging from a focused row control", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.pageUpFromRowControl();
    scroll.browserScrollsListUp(VIEWPORT);
    const parked = scroll.scrollTop;
    gestureSettles();

    streamChunk(1);
    scroll.grow(180);

    expect(scroll.scrollTop).toBe(parked);
  });

  it("re-engages when the reader scrolls back down to the live end", () => {
    const { scroll, streamChunk } = renderStreamingChat();

    scroll.readerScrollsTo(900);
    scroll.readerScrollsTo(0);
    gestureSettles();

    streamChunk(1);
    scroll.grow(500);

    expect(scroll.distanceFromBottom()).toBe(0);
  });

  // #13195: a wheel step that crosses into the 120px follow zone is the
  // reader's own movement; it must not be pinned to the bottom.
  it("does not snap to the bottom when a wheel step enters the follow zone", () => {
    const { scroll } = renderStreamingChat();

    scroll.readerScrollsTo(240);
    const pinsBefore = scroll.pinCalls().length;
    scroll.readerScrollsTo(121);
    scroll.readerScrollsTo(120);

    expect(scroll.distanceFromBottom()).toBe(120);
    expect(scroll.pinCalls().length).toBe(pinsBefore);
  });

  // `followOutput` is `atBottom && isFollowing()`: a released follow must turn
  // it off even while Virtuoso still reports the reader at the bottom.
  it("turns followOutput off while released, even when Virtuoso reports atBottom", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();

    expect(followsAtBottom()).toBe("auto");

    scroll.readerScrollsTo(900);
    streamChunk(1);

    expect(followsAtBottom()).toBe("false");
  });

  it("stops measuring once the list unmounts", () => {
    const { view } = renderStreamingChat();

    view.unmount();

    expect(observedTargets()).toHaveLength(0);
  });

  it("defers the directional enter transition until the list reaches its live end, and skips it under reduced motion", () => {
    const box = (el: Element, top: number, bottom: number) => {
      el.getBoundingClientRect = () => ({ top, bottom }) as DOMRect;
    };
    const settleFrames = (count: number) => {
      for (let i = 0; i < count; i++) act(() => renderFrame());
    };

    useAppearanceStore.setState({ reduceMotion: false });
    const first = renderStreamingChat({ revealKey: "enter-next", enterTransition: "next" });
    box(first.scroll.el, 0, VIEWPORT);
    const liveRow = first.view.container.querySelector("[data-chat-live-end]")!;
    box(liveRow, VIEWPORT - 120, VIEWPORT - 16);

    // Before landing, the list stays hidden and does not start its reveal animation prematurely.
    expect(first.scroll.el.className).toContain("invisible");
    expect(first.scroll.el.className).not.toContain("animate-chat-enter-next");

    settleFrames(12);
    expect(first.scroll.el.className).not.toContain("invisible");
    expect(first.scroll.el.className).toContain("animate-chat-enter-next");
    expect(first.scroll.el).toHaveAttribute("data-chat-enter-transition", "next");
    first.view.unmount();

    // Either reduced-motion source shows the landed list at once, without even a fade.
    const landsInstantly = (revealKey: string) => {
      const reduced = renderStreamingChat({ revealKey, enterTransition: "prev" });
      box(reduced.scroll.el, 0, VIEWPORT);
      box(reduced.view.container.querySelector("[data-chat-live-end]")!, VIEWPORT - 120, VIEWPORT - 16);
      settleFrames(12);
      expect(reduced.scroll.el.className).not.toContain("invisible");
      expect(reduced.scroll.el.className).not.toMatch(/animate-chat-enter/);
      expect(reduced.scroll.el).not.toHaveAttribute("data-chat-enter-transition");
      reduced.view.unmount();
    };

    useAppearanceStore.setState({ reduceMotion: true });
    try {
      landsInstantly("enter-reduced-switch");
    } finally {
      useAppearanceStore.setState({ reduceMotion: false });
    }

    vi.stubGlobal("matchMedia", vi.fn((query: string) => ({
      matches: query === "(prefers-reduced-motion: reduce)",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })));
    landsInstantly("enter-reduced-system");
  });

  // MUL-11937: quoting an assistant message while a new agent answer streams
  // or arrives must never yank the viewport to the bottom.
  it("pauses auto-follow during active quotation and stays parked if new output arrived", () => {
    const qc = new QueryClient();
    qc.setQueryData(chatKeys.taskMessages(TASK_ID), [taskMsg(0, "Streaming...")]);
    const renderWithQuoting = (isQuoting: boolean, sendScrollNonce = 0) => (
      <I18nProvider locale="en" resources={TEST_RESOURCES}>
        <QueryClientProvider client={qc}>
          <ChatMessageList
            active
            messages={[]}
            pendingTask={{ task_id: TASK_ID, status: "running" }}
            availability={undefined}
            sendScrollNonce={sendScrollNonce}
            annotations={{
              cardRef: vi.fn(),
              captureProps: {
                "data-annotation-thread": "chat:sess-1",
                onPointerDown: vi.fn(),
                onPointerUp: vi.fn(),
                onKeyUp: vi.fn(),
                onKeyDown: vi.fn(),
              },
              popup: <></>,
              revealSourceRef: { current: null },
              isQuoting,
            }}
          />
        </QueryClientProvider>
      </I18nProvider>
    );

    const view = render(renderWithQuoting(false));
    const el = view.container.querySelector<HTMLElement>("[data-tab-scroll-root]")!;
    const sc = scroller(el, 2000);
    const followsAtBottom = () =>
      view.container
        .querySelector("[data-follow-at-bottom]")
        ?.getAttribute("data-follow-at-bottom");

    expect(followsAtBottom()).toBe("auto");

    // User opens quotation ("Add to reply" or AnnotationComposer) while at bottom.
    view.rerender(renderWithQuoting(true));
    expect(followsAtBottom()).toBe("false");

    const parked = sc.scrollTop;
    const pinsBefore = sc.pinCalls().length;
    sc.grow(240);
    expect(sc.scrollTop).toBe(parked);
    expect(sc.pinCalls().length).toBe(pinsBefore);

    // After saving/closing quotation, viewport stays parked because new output
    // grew below the fold while quoting.
    view.rerender(renderWithQuoting(false));
    expect(followsAtBottom()).toBe("false");
    sc.grow(180);
    expect(sc.scrollTop).toBe(parked);
    expect(sc.pinCalls().length).toBe(pinsBefore);

    // Sending a reply directly re-engages and scrolls to the live end.
    view.rerender(renderWithQuoting(true, 1));
    expect(sc.distanceFromBottom()).toBe(0);
    view.rerender(renderWithQuoting(false, 1));
    expect(followsAtBottom()).toBe("auto");
  });

  it("keeps auto-follow engaged after quotation closes when no new output arrived", () => {
    const qc = new QueryClient();
    qc.setQueryData(chatKeys.taskMessages(TASK_ID), [taskMsg(0, "Streaming...")]);
    const renderWithQuoting = (isQuoting: boolean) => (
      <I18nProvider locale="en" resources={TEST_RESOURCES}>
        <QueryClientProvider client={qc}>
          <ChatMessageList
            active
            messages={[]}
            pendingTask={{ task_id: TASK_ID, status: "running" }}
            availability={undefined}
            annotations={{
              cardRef: vi.fn(),
              captureProps: {
                "data-annotation-thread": "chat:sess-1",
                onPointerDown: vi.fn(),
                onPointerUp: vi.fn(),
                onKeyUp: vi.fn(),
                onKeyDown: vi.fn(),
              },
              popup: <></>,
              revealSourceRef: { current: null },
              isQuoting,
            }}
          />
        </QueryClientProvider>
      </I18nProvider>
    );

    const view = render(renderWithQuoting(false));
    const el = view.container.querySelector<HTMLElement>("[data-tab-scroll-root]")!;
    const sc = scroller(el, 2000);

    view.rerender(renderWithQuoting(true));
    view.rerender(renderWithQuoting(false));
    sc.grow(180);
    expect(sc.distanceFromBottom()).toBe(0);
  });

  it("does not yank the viewport while a non-collapsed text selection is active inside the list", () => {
    const { scroll, streamChunk, followsAtBottom } = renderStreamingChat();
    const textNode = document.createTextNode("Quoted assistant sentence");
    const wrapper = document.createElement("p");
    wrapper.appendChild(textNode);
    scroll.el.appendChild(wrapper);

    const range = document.createRange();
    range.setStart(textNode, 0);
    range.setEnd(textNode, 16);
    const sel = window.getSelection()!;
    sel.removeAllRanges();
    sel.addRange(range);

    try {
      const parked = scroll.scrollTop;
      const pinsBefore = scroll.pinCalls().length;
      streamChunk(1);
      scroll.grow(240);

      expect(scroll.scrollTop).toBe(parked);
      expect(scroll.pinCalls().length).toBe(pinsBefore);
      expect(followsAtBottom()).toBe("false");
    } finally {
      sel.removeAllRanges();
    }
  });
});
