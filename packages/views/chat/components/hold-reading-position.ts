"use client";

// mouse9527/multica fork (M-360): keeps the row a reader is looking at in place
// while the list changes size on its own.
//
// Virtuoso keeps the viewport across a size change only in two cases: rows
// prepended through `firstItemIndex`, and rows measured while the reader is
// scrolling up (its "upward scrolling compensation", which runs within 50ms of
// an upward scroll and never while the rendered range starts at the first
// row). Any other change moves the content under a reader who has stopped:
// rows loaded with an estimated height and measured a moment later (an older
// page loaded at the very top settles about 120ms after it lands), a block
// above the viewport mounting at its real height, an image decoding.
//
// While the reader is away from the live end, this hook treats the first row
// on screen as the anchor. After a size change that no reader input or
// navigation caused, it scrolls by however far that row moved, as the
// browser's own scroll anchoring would (Virtuoso turns that off on its rows).
// The reader's own scrolling, programmatic navigation and following the live
// end (stick-to-bottom.ts) are left alone.
//
// The correction writes `scrollTop` relative to where it is, by a distance
// measured on a rendered row. stick-to-bottom.ts must not write `scrollTop`
// because the bottom it would aim at is an estimate over unrendered rows; a
// rendered row's position is not.

import { useCallback, useEffect, useMemo, useRef } from "react";

/** Marks a chat row with its key so the anchor can be found again after a render. */
export const CHAT_ROW_KEY_ATTR = "data-chat-row-key";

// How long after the last reader input (or a scroll continuing it, such as
// touch momentum) movement still counts as the reader's.
const INPUT_SETTLE_MS = 100;
// How long after a programmatic navigation (jump to latest, reveal a source
// message) movement counts as that navigation's.
const NAVIGATION_SETTLE_MS = 500;
// A size change can take a few frames to reach the layout (Virtuoso measures,
// then React renders the new offsets). Keep checking until the anchor has held
// still for this many frames, up to the cap.
const STABLE_FRAMES = 4;
const MAX_CHECK_FRAMES = 30;
// A size change during reader input or a navigation is checked once that ends,
// against where its last scroll left the row; this caps how long it waits.
const MAX_WAIT_FRAMES = 240;

export interface ReadingAnchor {
  key: string;
  /** Distance from the scroller's top edge to the row's top edge. */
  offset: number;
}

function chatRows(scrollEl: HTMLElement): HTMLElement[] {
  return Array.from(scrollEl.querySelectorAll<HTMLElement>(`[${CHAT_ROW_KEY_ATTR}]`));
}

/** The first row whose bottom is below the scroller's top edge. */
export function readReadingAnchor(scrollEl: HTMLElement): ReadingAnchor | null {
  const top = scrollEl.getBoundingClientRect().top;
  for (const row of chatRows(scrollEl)) {
    const rect = row.getBoundingClientRect();
    if (rect.bottom <= top + 1) continue;
    const key = row.getAttribute(CHAT_ROW_KEY_ATTR);
    if (key) return { key, offset: rect.top - top };
  }
  return null;
}

/** How far the anchor row moved since it was read; null when it is not rendered. */
export function readingAnchorDrift(scrollEl: HTMLElement, anchor: ReadingAnchor): number | null {
  const row = chatRows(scrollEl).find((el) => el.getAttribute(CHAT_ROW_KEY_ATTR) === anchor.key);
  if (!row) return null;
  return row.getBoundingClientRect().top - scrollEl.getBoundingClientRect().top - anchor.offset;
}

export interface HoldReadingPosition {
  /** Wire next to the bottom-stick's content-height signal. */
  onContentChanged(): void;
  /** Call before scrolling on the reader's behalf. */
  navigated(): void;
}

interface HoldState {
  anchor: ReadingAnchor | null;
  /** Movement before this time is the reader's or a navigation's. */
  intendedUntil: number;
  /** A mouse button or finger is down on the list (scrollbar drag, text selection, touch). */
  held: boolean;
  /** Pending check of a size change. */
  frame: number | null;
}

function intended(state: HoldState): boolean {
  return state.held || Date.now() < state.intendedUntil;
}

function extendIntent(state: HoldState, ms: number): void {
  state.intendedUntil = Math.max(state.intendedUntil, Date.now() + ms);
}

export function useHoldReadingPosition(
  scrollEl: HTMLElement | null,
  { active, isFollowing }: { active: boolean; isFollowing: () => boolean },
): HoldReadingPosition {
  const activeRef = useRef(active);
  activeRef.current = active;
  const isFollowingRef = useRef(isFollowing);
  isFollowingRef.current = isFollowing;
  const stateRef = useRef<HoldState>({ anchor: null, intendedUntil: 0, held: false, frame: null });

  const save = useCallback(() => {
    stateRef.current.anchor =
      scrollEl && !isFollowingRef.current() ? readReadingAnchor(scrollEl) : null;
  }, [scrollEl]);

  const onContentChanged = useCallback(() => {
    const state = stateRef.current;
    if (!activeRef.current || !scrollEl || state.frame !== null) return;
    let frames = 0;
    let stable = 0;
    let waited = 0;
    const check = () => {
      state.frame = null;
      if (!activeRef.current) return;
      if (intended(state) && !isFollowingRef.current()) {
        // The reader (or a navigation) is moving the list; its scrolls keep
        // the anchor current. Check what changed after they stop.
        if (++waited >= MAX_WAIT_FRAMES) {
          save();
          return;
        }
        state.frame = requestAnimationFrame(check);
        return;
      }
      const anchor = state.anchor;
      if (isFollowingRef.current() || !anchor) {
        save();
        return;
      }
      const drift = readingAnchorDrift(scrollEl, anchor);
      if (drift === null) {
        save();
        return;
      }
      if (Math.abs(drift) >= 1) {
        scrollEl.scrollTop += drift;
        stable = 0;
      } else {
        stable++;
      }
      if (++frames >= MAX_CHECK_FRAMES || stable >= STABLE_FRAMES) {
        save();
        return;
      }
      state.frame = requestAnimationFrame(check);
    };
    state.frame = requestAnimationFrame(check);
  }, [scrollEl, save]);

  const navigated = useCallback(() => {
    extendIntent(stateRef.current, NAVIGATION_SETTLE_MS);
  }, []);

  useEffect(() => {
    if (!active || !scrollEl) return;
    const state = stateRef.current;
    const onInput = () => extendIntent(state, INPUT_SETTLE_MS);
    const onHoldStart = () => {
      state.held = true;
    };
    const onHoldEnd = () => {
      if (!state.held) return;
      state.held = false;
      extendIntent(state, INPUT_SETTLE_MS);
    };
    const onScroll = () => {
      if (intended(state)) {
        // Momentum and smooth scrolling keep moving after the last input. The
        // anchor follows the reader, also while a size change waits to be checked.
        extendIntent(state, INPUT_SETTLE_MS);
        save();
      } else if (state.frame === null) {
        // Nothing is being corrected: a scroll from elsewhere (find in page,
        // a clamp) is where the reader now is.
        save();
      }
      // Otherwise a size change is being checked, and this scroll is the list
      // answering it; the check decides against the anchor it started from.
    };
    save();
    scrollEl.addEventListener("scroll", onScroll, { passive: true });
    scrollEl.addEventListener("wheel", onInput, { passive: true });
    scrollEl.addEventListener("keydown", onInput);
    scrollEl.addEventListener("touchstart", onHoldStart, { passive: true });
    scrollEl.addEventListener("touchmove", onInput, { passive: true });
    scrollEl.addEventListener("touchend", onHoldEnd, { passive: true });
    scrollEl.addEventListener("touchcancel", onHoldEnd, { passive: true });
    scrollEl.addEventListener("mousedown", onHoldStart);
    window.addEventListener("mouseup", onHoldEnd, { capture: true });
    return () => {
      if (state.frame !== null) cancelAnimationFrame(state.frame);
      state.frame = null;
      state.held = false;
      scrollEl.removeEventListener("scroll", onScroll);
      scrollEl.removeEventListener("wheel", onInput);
      scrollEl.removeEventListener("keydown", onInput);
      scrollEl.removeEventListener("touchstart", onHoldStart);
      scrollEl.removeEventListener("touchmove", onInput);
      scrollEl.removeEventListener("touchend", onHoldEnd);
      scrollEl.removeEventListener("touchcancel", onHoldEnd);
      scrollEl.removeEventListener("mousedown", onHoldStart);
      window.removeEventListener("mouseup", onHoldEnd, { capture: true });
    };
  }, [active, scrollEl, save]);

  return useMemo(() => ({ onContentChanged, navigated }), [onContentChanged, navigated]);
}
