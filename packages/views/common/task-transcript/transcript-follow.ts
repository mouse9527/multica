// Live-end follow latch, shared by the newest-first transcript (#5921) and the
// bottom-anchored chat list (chat/components/stick-to-bottom.ts).
//
// Both surfaces have the same problem: the system moves the viewport on its
// own (prepend anchoring in the transcript; streaming growth, composer
// resizes and the resulting scroll clamps in the chat list), so "am I at the
// live end right now" cannot distinguish a reader who scrolled away from a
// viewport the system displaced. This latch keeps that distinction:
//
// - Input alone never releases. It opens a claim for the current rendering
//   frame, and only the surface's own scroll can confirm reader-driven motion.
//   The wiring discards unused claims after that frame, so a later system shift
//   cannot inherit input consumed by a nested scroller.
// - Confirmed motion uses the surface's displacement, not raw input magnitude.
//   Continued same-direction movement inside the settle window remains reader
//   motion, including touch momentum and fractional drag frames.
// - Attributed displacement ACCUMULATES until the reader returns to the live
//   end; it does not expire with the gesture and pins do not erase it. A
//   trackpad flick and five discrete wheel notches at reading pace both cross
//   the same threshold, and repeated sub-threshold attempts against a fast
//   stream eventually win instead of being re-pinned forever.
// - While following, displacement not attributed to the reader is pinned
//   straight back to the live end (`onScroll` / `onResize` return the
//   verdict) — immediately, with no intent-window timer for a final event to
//   hide behind — but never during an active touch, while a touch's scrolls or
//   momentum are still landing, or while the mouse is held down (text
//   selection autoscroll must not be fought).
// - Touch is the exception to the per-frame claim: a moving finger claims the
//   surface's movement until shortly after it lifts (see `touchClaim`).
// - Arriving back within the edge zone re-engages a released follow. While
//   still following, that arrival is usually our own pin and erases nothing.
//
// The state machine is direction-agnostic: callers feed it away-positive
// input deltas and the current distance from THEIR live end (`scrollTop` for
// the newest-first transcript, distance-from-bottom for the chat list).
//
// Pure state machine so the decision table is unit-testable; each surface
// owns wiring it to DOM events.

// Forgiving "at the live end" zone: within this distance of the live edge the
// reader counts as following. The chat list also passes this to Virtuoso as
// `atBottomThreshold`, so both judges of "at the bottom" agree.
export const FOLLOW_EDGE_THRESHOLD = 120;

// Maximum gap between an input and its confirming scroll, or between scrolls
// in confirmed motion. DOM wiring normally clears unconfirmed input sooner,
// after the next animation frame.
const MOTION_SETTLE_WINDOW_MS = 300;

// The surface snaps scroll offsets to device pixels, so its displacement can
// differ from the input behind it by up to a pixel: fractional trackpad deltas,
// or a list resting half a pixel short of its end. A system shift is pixels.
// The slack is bounded by the claim it rounds: once the reader's input is
// spent, even a 1px shift is the system's.
const SCROLL_ROUNDING_PX = 1;
const roundingSlack = (claim: number) => Math.min(SCROLL_ROUNDING_PX, claim);

// WheelEvent.deltaMode 1 (lines) / 2 (pages) conversion.
export const LINE_SCROLL_PX = 40;

export interface LiveEndFollow {
  /** Whether the surface is live; everything is inert while inactive. */
  setActive(active: boolean): void;
  /** New list instance (task/sort/filter change): back to following. */
  reset(): void;
  isFollowing(): boolean;
  /** Explicit navigation away from the live end (e.g. segment click). */
  disengage(): void;
  /**
   * User scroll input in px; positive = away from the live end. Opens a
   * budget the surface's own scroll can attribute displacement against.
   */
  input(delta: number): void;
  /** Discards input the surface did not consume during its rendering frame. */
  endInputFrame(): void;
  /** An active touch prevents pinning while drag displacement is confirmed. */
  touchStart(): void;
  /** Ends the held state; confirmed momentum may continue within the settle window. */
  touchEnd(): void;
  /** Mousedown inside the scroller; `onScroller` = on the element itself (scrollbar). */
  pointerDown(onScroller: boolean): void;
  pointerUp(): void;
  onAtEdgeChange(atEdge: boolean): void;
  /**
   * The surface itself scrolled. Confirms staged input or continues recent
   * reader motion; returns whether to pin the viewport back to the live end.
   */
  onScroll(distance: number): boolean;
  /**
   * The live end moved without a scroll (content grew, viewport resized).
   * Never attributes displacement to the reader; returns whether to pin back.
   * Growth that lands while a touch holds the pin off is remembered: see
   * `deferredPinIn` / `settleDeferredPin`.
   */
  onResize(distance: number): boolean;
  /**
   * Milliseconds until a pin that touch deferred can be decided, or null when
   * nothing is deferred or a finger is still down (decide after `touchEnd`).
   */
  deferredPinIn(): number | null;
  /**
   * Decides a deferred pin once touch has settled; returns whether to pin
   * back. Keeps it deferred while touch is still in flight.
   */
  settleDeferredPin(distance: number): boolean;
}

export function createLiveEndFollow(now: () => number = () => Date.now()): LiveEndFollow {
  let active = false;
  let following = true;
  // Unspent input claims for the current frame, split by direction. A claim
  // becomes reader motion only when the surface confirms matching movement.
  let awayBudget = 0;
  let towardBudget = 0;
  let lastInputAt = -MOTION_SETTLE_WINDOW_MS;
  // Displacement the reader actually took, confirmed scroll by scroll. Does
  // not expire and survives pins: repeated sub-threshold attempts against a
  // fast stream accumulate into a release instead of losing every round.
  let awayTaken = 0;
  let lastDistance = 0;
  let mouseHeld = false;
  let scrollbarDrag = false;
  let touchHeld = false;
  // Whether the current (or just-lifted) touch has moved, and when it last
  // moved or lifted. See `touchClaim`.
  let touchMoved = false;
  let lastTouchAt = -MOTION_SETTLE_WINDOW_MS;
  let motionDirection: -1 | 0 | 1 = 0;
  let lastMotionAt = -MOTION_SETTLE_WINDOW_MS;
  // What set the current motion running, and how much of the claim behind it
  // the surface has not spent yet. Touch coasts past its claim (momentum is
  // not proportional to finger travel); everything else may only continue
  // for what the reader actually asked for, so a system shift arriving inside
  // the window has nothing to draw on.
  let motionSource: "touch" | "input" | null = null;
  let motionCarry = 0;
  // The live end moved away while touch held the pin off. Nothing else would
  // re-evaluate that pin once the touch settles, so the newest output would
  // stay below the fold until the next resize (a reply's final chunk has no
  // next resize).
  let deferredPin = false;

  const inputFresh = () => now() - lastInputAt < MOTION_SETTLE_WINDOW_MS;
  const motionFresh = () => now() - lastMotionAt < MOTION_SETTLE_WINDOW_MS;

  const withinCarry = (amount: number) => amount <= motionCarry + roundingSlack(motionCarry);

  // A moving finger claims whatever the surface does, not just the movement
  // that lands in the same rendering frame as its touchmove. Touch scrolling
  // runs off the main thread (on iOS in another process), so the scroll a
  // touchmove causes can be dispatched a frame or more after the wiring has
  // dropped that frame's claim, and a quick flick's scrolls can all arrive
  // after touchend. Requiring the per-frame claim there left every drag
  // unattributed, and the first momentum scroll was pinned back (M-555).
  // The surface must still move for this to count: a touch on a nested
  // scroller never scrolls the list.
  const touchClaim = () => touchMoved && now() - lastTouchAt < MOTION_SETTLE_WINDOW_MS;
  // Momentum a touch set going. Content resizes keep landing while it coasts
  // (rows above mount and are measured), and pinning on them stopped the
  // reader's flick dead.
  const touchMotion = () => motionSource === "touch" && motionFresh();

  const touchInFlight = () => touchHeld || touchClaim() || touchMotion();
  const touchSettlesAt = () =>
    Math.max(
      touchMoved ? lastTouchAt : -MOTION_SETTLE_WINDOW_MS,
      motionSource === "touch" ? lastMotionAt : -MOTION_SETTLE_WINDOW_MS,
    ) + MOTION_SETTLE_WINDOW_MS;

  const pinVerdict = (distance: number): boolean =>
    following && !mouseHeld && !scrollbarDrag && !touchInFlight() && distance > 0;

  return {
    setActive(a: boolean) {
      active = a;
    },
    reset() {
      following = true;
      awayBudget = 0;
      towardBudget = 0;
      awayTaken = 0;
      lastDistance = 0;
      mouseHeld = false;
      scrollbarDrag = false;
      touchHeld = false;
      touchMoved = false;
      lastTouchAt = -MOTION_SETTLE_WINDOW_MS;
      deferredPin = false;
      motionDirection = 0;
      motionSource = null;
      motionCarry = 0;
      lastMotionAt = -MOTION_SETTLE_WINDOW_MS;
    },
    isFollowing: () => active && following,
    disengage() {
      if (active) following = false;
    },
    input(delta: number) {
      if (!active) return;
      // A fresh gesture opens fresh budgets: a claim the surface never
      // honored must not linger into a later gesture.
      if (!inputFresh()) {
        awayBudget = 0;
        towardBudget = 0;
      }
      lastInputAt = now();
      if (touchHeld && delta !== 0) {
        touchMoved = true;
        lastTouchAt = lastInputAt;
      }
      if (delta > 0) awayBudget += delta;
      else towardBudget -= delta;
    },
    endInputFrame() {
      awayBudget = 0;
      towardBudget = 0;
    },
    touchStart() {
      if (!active) return;
      touchHeld = true;
      touchMoved = false;
    },
    touchEnd() {
      // Scrolls already caused by the drag may still be on their way.
      if (touchHeld && touchMoved) lastTouchAt = now();
      touchHeld = false;
    },
    pointerDown(onScroller: boolean) {
      if (!active) return;
      mouseHeld = true;
      if (onScroller) scrollbarDrag = true;
    },
    pointerUp() {
      mouseHeld = false;
      scrollbarDrag = false;
    },
    onAtEdgeChange(atEdge: boolean) {
      // Arriving while still following is the pin bringing the reader back,
      // not the reader returning: keep what they have taken (see header).
      if (!active || !atEdge || following) return;
      following = true;
      awayBudget = 0;
      towardBudget = 0;
      awayTaken = 0;
      motionDirection = 0;
      motionSource = null;
      motionCarry = 0;
    },
    onScroll(distance: number): boolean {
      if (!active) return false;
      const moved = distance - lastDistance;
      lastDistance = distance;
      // A scrollbar drag is fully user-controlled: absolute position is the
      // user's displacement, so the plain threshold applies.
      if (scrollbarDrag) {
        if (distance > FOLLOW_EDGE_THRESHOLD) following = false;
        return false;
      }
      // Motion already confirmed in this direction continues without a new
      // claim. Touch coasts freely — momentum is not proportional to finger
      // travel. Every other source is capped by the claim the surface has not
      // spent yet, so a system shift landing inside the window (a transcript
      // prepend) finds nothing to draw on and falls through to the pin.
      if (moved > 0 && motionDirection === 1 && (touchHeld || motionFresh())) {
        // A notch arriving mid-animation is confirmed by this same-direction
        // scroll, so fold it in: the frame that ends the claim would otherwise
        // discard it and pin the rest of the reader's own scroll back.
        if (inputFresh() && awayBudget > 0) {
          motionCarry += awayBudget;
          awayBudget = 0;
        }
        if (motionSource === "touch" || withinCarry(moved)) {
          if (motionSource !== "touch") motionCarry = Math.max(0, motionCarry - moved);
          awayTaken += moved;
          lastMotionAt = now();
          if (following && awayTaken > FOLLOW_EDGE_THRESHOLD) following = false;
          return false;
        }
      } else if (moved < 0 && motionDirection === -1 && (touchHeld || motionFresh())) {
        if (inputFresh() && towardBudget > 0) {
          motionCarry += towardBudget;
          towardBudget = 0;
        }
        if (motionSource === "touch" || withinCarry(-moved)) {
          if (motionSource !== "touch") motionCarry = Math.max(0, motionCarry + moved);
          awayTaken = Math.max(0, awayTaken + moved);
          lastMotionAt = now();
          if (distance === 0) {
            following = true;
            awayBudget = 0;
            towardBudget = 0;
            awayTaken = 0;
            motionDirection = 0;
            motionSource = null;
            motionCarry = 0;
          }
          return false;
        }
      }
      if (moved !== 0 && touchClaim()) {
        awayBudget = 0;
        towardBudget = 0;
        motionSource = "touch";
        motionCarry = 0;
        lastMotionAt = now();
        if (moved > 0) {
          awayTaken += moved;
          motionDirection = 1;
          if (following && awayTaken > FOLLOW_EDGE_THRESHOLD) following = false;
        } else {
          awayTaken = Math.max(0, awayTaken + moved);
          motionDirection = -1;
          if (distance === 0) {
            following = true;
            awayTaken = 0;
            motionDirection = 0;
            motionSource = null;
          }
        }
        return false;
      }
      if (moved > 0 && inputFresh() && awayBudget > 0) {
        const attributed = Math.min(awayBudget, moved);
        awayBudget -= attributed;
        // Touch displacement need not match finger travel pixel-for-pixel.
        if (touchHeld || moved - attributed <= roundingSlack(attributed)) {
          awayTaken += moved;
          motionDirection = 1;
          motionSource = touchHeld ? "touch" : "input";
          // One notch can animate across several frames; the wiring drops the
          // claim after the first, so carry its remainder into the motion.
          motionCarry = awayBudget;
          lastMotionAt = now();
          if (following && awayTaken > FOLLOW_EDGE_THRESHOLD) following = false;
          return false;
        }
      } else if (moved < 0 && inputFresh() && towardBudget > 0) {
        const attributed = Math.min(towardBudget, -moved);
        towardBudget -= attributed;
        if (touchHeld || -moved - attributed <= roundingSlack(attributed)) {
          awayTaken = Math.max(0, awayTaken + moved);
          motionDirection = -1;
          motionSource = touchHeld ? "touch" : "input";
          motionCarry = towardBudget;
          lastMotionAt = now();
          if (distance === 0) {
            following = true;
            awayBudget = 0;
            towardBudget = 0;
            awayTaken = 0;
            motionDirection = 0;
          }
          return false;
        }
      }
      return pinVerdict(distance);
    },
    onResize(distance: number): boolean {
      if (!active) return false;
      if (pinVerdict(distance)) {
        // The caller pins to the live end; record the destination so the
        // pin's own scroll (or its absence under test) reads as no movement.
        lastDistance = 0;
        deferredPin = false;
        return true;
      }
      // Only the live end moving away is deferred. A row above being measured
      // leaves the distance as it was, and pinning on it later would pull a
      // reader back from where their own swipe left them.
      if (
        distance > lastDistance &&
        following &&
        !mouseHeld &&
        !scrollbarDrag &&
        touchInFlight()
      ) {
        deferredPin = true;
      }
      lastDistance = distance;
      return false;
    },
    deferredPinIn() {
      if (!active || !deferredPin || touchHeld) return null;
      return Math.max(0, touchSettlesAt() - now());
    },
    settleDeferredPin(distance: number): boolean {
      if (!active || !deferredPin || touchInFlight()) return false;
      deferredPin = false;
      if (!pinVerdict(distance)) return false;
      lastDistance = 0;
      return true;
    },
  };
}
