// mouse9527/multica fork file (M-555): judges a touch gesture on the chat
// list for the bottom-stick (stick-to-bottom.ts).
//
// The live-end latch judges reader motion from the change in distance to the
// bottom, matched against per-frame input claims. Touch defeats both:
//
// - Touch scrolling runs off the main thread (on iOS in another process), so
//   the scroll a touchmove causes can land a frame or more after its claim
//   was dropped, and a quick flick's scrolls can all land after touchend.
// - The distance also moves when the newest row grows, and when a row above
//   is measured and the list compensates for it; scroll events and height
//   callbacks arrive in either order, so no reading of the scroll geometry
//   can separate those from the reader's own movement.
//
// So for the length of a gesture (finger down, then until its scrolls and
// momentum stop landing) the latch is left out. The reader's movement is
// measured from the rows on screen instead: they move only when the list
// itself scrolls, since growth at the end happens below them and the list
// holds them in place when a row above is measured. Once the gesture
// settles, whatever the distance changed beyond the reader's movement is the
// system's, and only that is pinned back.
//
// When in doubt, movement is the reader's: over-crediting can at worst
// release the follow early, while under-crediting pulls the reader back.

import type { ChatBottomFollow } from "./stick-to-bottom";

/**
 * How long after its last movement a gesture still owns the list. Momentum
 * scrolls land every frame; this only has to outlast the gap between a
 * touchmove and the scroll it causes.
 */
export const TOUCH_SETTLE_MS = 300;

/** The latch's own distances, so a gesture is judged like any other input. */
export interface TouchFollowThresholds {
  /** Travel away from the live end that releases the follow. */
  disengagePx: number;
  /** Distance from the live end at which moving back down re-engages it. */
  reengagePx: number;
}

// Scroll offsets snap to device pixels; a shift under this is rounding.
const SHIFT_SLACK_PX = 1;

const ROW_SELECTOR = '[data-mc="chat-message"]';

export interface TouchFollow {
  /** A gesture owns the list: keep its scrolls and resizes from the latch. */
  inFlight(): boolean;
  touchStart(): void;
  touchMove(): void;
  touchEnd(): void;
  /** The list scrolled or resized while the gesture owns it. */
  observe(): void;
  /** Ms until the gesture can settle; null when none is pending or a finger is down. */
  settleIn(): number | null;
  /**
   * Settles a gesture that no longer owns the list: null when there is none
   * to settle yet, otherwise whether to pin back to the live end.
   */
  settle(): boolean | null;
  reset(): void;
}

interface Sample {
  // Every rendered row's top, rows on screen first, then the rest in order.
  rows: Map<Element, number>;
  scrollTop: number;
  distance: number;
}

export function createTouchFollow(
  scrollEl: HTMLElement,
  follow: ChatBottomFollow,
  { disengagePx, reengagePx }: TouchFollowThresholds,
  now: () => number = () => Date.now(),
): TouchFollow {
  let pending = false;
  let held = false;
  let fingerMoved = false;
  let lastActivityAt = -TOUCH_SETTLE_MS;
  let startDistance = 0;
  // Added to `readerMoved` for how far the reader has gone from the live end.
  let awayBase = 0;
  let readerMoved = 0;
  let last: Sample | null = null;

  const distance = () =>
    Math.max(0, scrollEl.scrollHeight - scrollEl.scrollTop - scrollEl.clientHeight);

  const takeSample = (): Sample => {
    const viewportTop = scrollEl.getBoundingClientRect().top;
    const onScreen: [Element, number][] = [];
    const offScreen: [Element, number][] = [];
    for (const row of Array.from(scrollEl.querySelectorAll(ROW_SELECTOR))) {
      const rect = row.getBoundingClientRect();
      (rect.bottom > viewportTop ? onScreen : offScreen).push([row, rect.top]);
    }
    return {
      rows: new Map([...onScreen, ...offScreen]),
      scrollTop: scrollEl.scrollTop,
      distance: distance(),
    };
  };

  // How far the rows moved since the last sample; positive = down, which is
  // the list scrolling away from the live end.
  //
  // Measured on a row rendered in both samples, preferring the topmost one on
  // screen: the list holds those in place when a row above is measured, while
  // a row in the overscan above the viewport can move with its own size. A
  // fast flick can carry every row out of the rendered window between two
  // samples; then the movement is estimated from the scroll geometry, taking
  // whichever reading credits the reader more.
  const sample = (): number => {
    const prev = last;
    const next = takeSample();
    last = next;
    if (!prev) return 0;
    for (const [row, top] of next.rows) {
      const before = prev.rows.get(row);
      if (before !== undefined) return top - before;
    }
    return Math.max(prev.scrollTop - next.scrollTop, next.distance - prev.distance);
  };

  const inFlight = () => pending && (held || now() - lastActivityAt < TOUCH_SETTLE_MS);

  const observe = () => {
    if (!pending) return;
    const moved = sample();
    if (moved !== 0) {
      readerMoved += moved;
      lastActivityAt = now();
    }
    if (follow.isFollowing()) {
      if (readerMoved > 0 && awayBase + readerMoved > disengagePx) follow.disengage();
    } else if (moved < 0 && distance() <= reengagePx) {
      // The reader brought the list back to the live end.
      follow.reset();
      if (held) follow.touchStart();
      awayBase = -readerMoved;
    }
  };

  return {
    inFlight,
    touchStart() {
      if (pending) {
        // A new finger lands on a gesture still coasting: one gesture.
        observe();
      } else {
        pending = true;
        startDistance = distance();
        awayBase = startDistance;
        readerMoved = 0;
        last = takeSample();
      }
      held = true;
      fingerMoved = false;
      follow.touchStart();
    },
    touchMove() {
      if (!held) return;
      fingerMoved = true;
      lastActivityAt = now();
    },
    touchEnd() {
      // The drag's scrolls may still be on their way.
      if (held && fingerMoved) lastActivityAt = now();
      held = false;
      follow.touchEnd();
    },
    observe,
    settleIn() {
      if (!pending || held) return null;
      return Math.max(0, lastActivityAt + TOUCH_SETTLE_MS - now());
    },
    settle() {
      if (!pending || inFlight()) return null;
      observe();
      pending = false;
      last = null;
      const settled = distance();
      const pinBack =
        follow.isFollowing() && settled - startDistance - readerMoved > SHIFT_SLACK_PX;
      follow.resync(scrollEl);
      return pinBack;
    },
    reset() {
      pending = false;
      held = false;
      fingerMoved = false;
      last = null;
    },
  };
}
