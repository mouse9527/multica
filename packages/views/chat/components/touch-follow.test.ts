// mouse9527/multica fork file (M-555): the gesture rules of touch-follow.ts,
// against a fake latch. Wiring to the chat list is covered in
// chat-message-list.autoscroll.test.tsx.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { distanceFromBottom, type ChatBottomFollow, type ScrollMetrics } from "./stick-to-bottom";
import { createTouchFollow, TOUCH_SETTLE_MS } from "./touch-follow";

const VIEWPORT = 600;
const ROW_HEIGHT = 200;

let clock = 0;
let state = { scrollTop: 0, contentHeight: 0 };
let scrollEl: HTMLElement;

function makeFollow() {
  let following = true;
  const resynced: number[] = [];
  const follow = {
    isFollowing: () => following,
    disengage: () => {
      following = false;
    },
    reset: () => {
      following = true;
    },
    touchStart: () => {},
    touchEnd: () => {},
    resync: (metrics: ScrollMetrics) => {
      resynced.push(distanceFromBottom(metrics));
    },
  } as unknown as ChatBottomFollow;
  return { follow, resynced, isFollowing: () => following };
}

/** A 200px row `contentTop` px into the content, as Virtuoso mounts it. */
function mountRow(contentTop: number): HTMLElement {
  const row = document.createElement("div");
  row.setAttribute("data-mc", "chat-message");
  row.dataset.contentTop = String(contentTop);
  scrollEl.appendChild(row);
  return row;
}

function scrollUp(px: number) {
  state.scrollTop -= px;
}

function distance() {
  return Math.max(0, state.contentHeight - state.scrollTop - VIEWPORT);
}

beforeEach(() => {
  clock = 0;
  state = { scrollTop: 3400, contentHeight: 4000 };
  scrollEl = document.createElement("div");
  document.body.appendChild(scrollEl);
  Object.defineProperties(scrollEl, {
    scrollTop: { configurable: true, get: () => state.scrollTop },
    scrollHeight: { configurable: true, get: () => state.contentHeight },
    clientHeight: { configurable: true, get: () => VIEWPORT },
  });
  const originalRect = Element.prototype.getBoundingClientRect;
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (
    this: Element,
  ) {
    if (this === scrollEl) return { top: 0, bottom: VIEWPORT } as DOMRect;
    const contentTop = (this as HTMLElement).dataset?.contentTop;
    if (contentTop === undefined) return originalRect.call(this);
    const top = Number(contentTop) - state.scrollTop;
    return { top, bottom: top + ROW_HEIGHT } as DOMRect;
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  scrollEl.remove();
});

function setup() {
  const latch = makeFollow();
  const touch = createTouchFollow(
    scrollEl,
    latch.follow,
    { disengagePx: 120, reengagePx: 48 },
    () => clock,
  );
  return { ...latch, touch };
}

describe("createTouchFollow", () => {
  it("owns the list from touchstart until its movement stops landing", () => {
    const { touch } = setup();
    mountRow(3500);

    touch.touchStart();
    expect(touch.inFlight()).toBe(true);
    touch.touchMove();
    touch.touchEnd();
    expect(touch.inFlight()).toBe(true);
    expect(touch.settleIn()).toBe(TOUCH_SETTLE_MS);

    clock += TOUCH_SETTLE_MS;
    expect(touch.inFlight()).toBe(false);
    expect(touch.settleIn()).toBe(0);
  });

  it("releases the follow once the reader's movement passes the release threshold", () => {
    const { touch, isFollowing } = setup();
    mountRow(3500);

    touch.touchStart();
    touch.touchMove();
    touch.touchEnd();
    scrollUp(30);
    touch.observe();
    scrollUp(60);
    touch.observe();
    expect(isFollowing()).toBe(true);
    scrollUp(60);
    touch.observe();

    expect(isFollowing()).toBe(false);
  });

  it("bridges a sample through a row rendered in both when the measured one unmounts", () => {
    const { touch, isFollowing } = setup();
    const first = mountRow(3500);
    mountRow(3700);

    touch.touchStart();
    scrollUp(20);
    touch.observe();
    first.remove();
    mountRow(3200);
    scrollUp(110);
    touch.observe();

    expect(isFollowing()).toBe(false); // 130px
  });

  it("estimates from the scroll geometry when every row is swapped out, crediting the reader", () => {
    const { touch, isFollowing } = setup();
    const rows = [mountRow(3500), mountRow(3700)];

    touch.touchStart();
    scrollUp(20);
    touch.observe();
    for (const row of rows) row.remove();
    mountRow(3100);
    mountRow(3300);
    scrollUp(110);
    touch.observe();

    expect(isFollowing()).toBe(false); // 130px
  });

  it("pins back only the distance the reader did not move", () => {
    const { touch, resynced } = setup();
    mountRow(3500);

    touch.touchStart();
    scrollUp(20);
    touch.observe();
    touch.touchEnd();
    state.contentHeight += 150; // the reply grew below
    touch.observe();
    clock += TOUCH_SETTLE_MS;

    expect(touch.settle()).toBe(true);
    expect(resynced).toEqual([170]); // the list has not been pinned yet
  });

  it("leaves the list where the reader put it when nothing else moved", () => {
    const { touch, resynced } = setup();
    mountRow(3500);

    touch.touchStart();
    scrollUp(60);
    touch.observe();
    touch.touchEnd();
    clock += TOUCH_SETTLE_MS;

    expect(touch.settle()).toBe(false);
    expect(resynced).toEqual([distance()]);
    expect(touch.settle()).toBeNull(); // nothing pending any more
  });

  it("re-engages a released follow when the reader drags back to the live end", () => {
    const { touch, isFollowing } = setup();
    mountRow(3300);

    touch.touchStart();
    scrollUp(150);
    touch.observe();
    expect(isFollowing()).toBe(false);
    scrollUp(-90); // 60px from the end: not there yet
    touch.observe();
    expect(isFollowing()).toBe(false);
    scrollUp(-20);
    touch.observe();
    expect(isFollowing()).toBe(true);
    // Resting inside the edge is the reader's, so a small move up stays there.
    scrollUp(5);
    touch.observe();
    expect(isFollowing()).toBe(true);
  });

  it("does not release the follow when a tap moves nothing", () => {
    const { touch, isFollowing } = setup();
    mountRow(3500);
    state.contentHeight += 200; // grew, not pinned yet

    touch.touchStart();
    touch.observe();
    touch.touchEnd();

    expect(isFollowing()).toBe(true);
  });

  it("does not settle while a finger is down", () => {
    const { touch } = setup();
    mountRow(3500);

    touch.touchStart();
    clock += 10 * TOUCH_SETTLE_MS;

    expect(touch.settleIn()).toBeNull();
    expect(touch.settle()).toBeNull();
  });
});
