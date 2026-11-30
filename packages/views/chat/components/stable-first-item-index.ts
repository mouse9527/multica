"use client";

// mouse9527/multica fork (M-360): keeps every chat row at the same Virtuoso
// index while the list above and below it changes.
//
// Virtuoso keeps a reader's viewport across a data change only when each row
// keeps its absolute index (`firstItemIndex + position`). It reads a lower
// `firstItemIndex` as rows prepended above, a higher one as rows removed from
// the top, and an unchanged one as rows changing in place. Callers derive
// `firstItemIndex` from the raw sizes of the paged history, which is not what
// the list renders:
//
// - Refetching the paged history (every chat event invalidates it) asks for
//   the newest N pages again. New messages at the bottom push the same number
//   of the oldest rows out of the top while the page sizes stay the same, so
//   each row moves to a lower index with `firstItemIndex` unchanged.
// - Rows the list hides (silent Router turns, the onboarding kickoff) count in
//   a page's size but never render, so loading an older page lowers
//   `firstItemIndex` by more rows than it prepends.
//
// Either way Virtuoso keeps the scroll offset while different rows move into
// it, and a reader who scrolled up to read history is carried away from it.
// Deriving the index from the rendered rows' own keys keeps each row where
// Virtuoso last saw it.

import { useLayoutEffect, useMemo, useRef } from "react";

export interface FirstItemIndexAnchor {
  keys: readonly string[];
  firstIndex: number;
}

/**
 * The `firstItemIndex` that keeps every row shared with `prev` at the index it
 * had there. The first row of `keys` that `prev` also rendered decides it.
 * Without a previous list `initial` applies; with no row in common nothing
 * can be kept, so the index stays where it was.
 */
export function stableFirstItemIndex(
  prev: FirstItemIndexAnchor | null,
  keys: readonly string[],
  initial: number,
): number {
  if (prev === null || prev.keys.length === 0) return initial;
  const prevPosition = new Map<string, number>();
  prev.keys.forEach((key, position) => {
    if (!prevPosition.has(key)) prevPosition.set(key, position);
  });
  for (let position = 0; position < keys.length; position++) {
    const key = keys[position];
    const was = key === undefined ? undefined : prevPosition.get(key);
    if (was !== undefined) return prev.firstIndex + was - position;
  }
  return prev.firstIndex;
}

/**
 * `stableFirstItemIndex` against the rows Virtuoso last committed. `initial`
 * only applies while the list has no rows, and to the first rows it gets.
 */
export function useStableFirstItemIndex(keys: readonly string[], initial: number): number {
  const anchorRef = useRef<FirstItemIndexAnchor | null>(null);
  // The anchor is read, not tracked: it only changes after these keys commit,
  // and against its own keys it yields the index it was stored with.
  const firstIndex = useMemo(
    () => (keys.length === 0 ? initial : stableFirstItemIndex(anchorRef.current, keys, initial)),
    [keys, initial],
  );
  useLayoutEffect(() => {
    anchorRef.current = keys.length === 0 ? null : { keys, firstIndex };
  }, [keys, firstIndex]);
  return firstIndex;
}
