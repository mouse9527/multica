// Added by the mouse9527/multica fork: loading older messages must not move the
// row being read (M-360).
//
// When rows are inserted above, the virtualizer works out the new scroll
// offset from estimated heights, mounts the rows and measures them, and then
// writes the estimated offset to the page. What the measurements changed is
// lost, and the row being read jumps by the difference. This works the offset
// out again at that point, from where the previously first row has ended up.

/** The part of a virtualizer this reads. */
export interface PrependGeometry {
  options: { count: number; getItemKey: (index: number) => number | string | bigint };
  measurementsCache: ArrayLike<{ start: number } | undefined>;
  getTotalSize(): number;
}

export class PrependAnchor {
  private key: string | undefined;
  private start = 0;

  /** Call after every commit: the first message row and where it starts. */
  remember(list: PrependGeometry, key: string | undefined, index: number) {
    list.getTotalSize(); // Brings measurementsCache up to date.
    const row = list.measurementsCache[index];
    this.key = row ? key : undefined;
    this.start = row?.start ?? 0;
  }

  /**
   * Call when the list changed without a commit: rows that only change size are
   * moved in the DOM directly. Does nothing between inserting rows above and
   * the write that follows, when `key` is already the new first row and what is
   * remembered is still needed.
   */
  refresh(list: PrependGeometry, key: string | undefined, index: number) {
    if (this.key !== undefined && this.key === key) this.remember(list, key, index);
  }

  /**
   * The offset that keeps the page as it was at scrollTop, now that rows were
   * inserted before the remembered first row; `estimated` when none were.
   */
  offset(list: PrependGeometry, firstKey: string | undefined, scrollTop: number, estimated: number): number {
    if (this.key === undefined || this.key === firstKey) return estimated;
    const { count, getItemKey } = list.options;
    list.getTotalSize();
    for (let i = 0; i < count; i++) {
      if (getItemKey(i) !== this.key) continue;
      const row = list.measurementsCache[i];
      return row ? scrollTop + row.start - this.start : estimated;
    }
    return estimated;
  }
}
