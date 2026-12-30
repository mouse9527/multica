// @vitest-environment node
// Added by the mouse9527/multica fork (M-360).
import { describe, expect, it } from "vitest";
import { PrependAnchor, type PrependGeometry } from "./chat-prepend-anchor";

const INSET = 16;

function geometry(rows: Array<[key: string, size: number]>): PrependGeometry {
  let start = INSET;
  const measurementsCache = rows.map(([, size]) => {
    const row = { start };
    start += size;
    return row;
  });
  return {
    options: { count: rows.length, getItemKey: (index) => rows[index]![0] },
    measurementsCache,
    getTotalSize: () => start,
  };
}

describe("PrependAnchor", () => {
  it("uses the measured height of the rows inserted above, not the estimate", () => {
    const anchor = new PrependAnchor();
    anchor.remember(geometry([["opener", 8000], ["next", 60]]), "opener", 0);
    const after = geometry([["older-1", 69], ["older-2", 55], ["opener", 8000], ["next", 60]]);
    // At the very top the opener sits INSET px down; it must stay there.
    expect(anchor.offset(after, "older-1", 0, 235)).toBe(124);
    expect(anchor.offset(after, "older-1", 200, 435)).toBe(324);
  });

  it("counts from the first message when a header comes before it", () => {
    const anchor = new PrependAnchor();
    anchor.remember(geometry([["header", 80], ["opener", 500]]), "opener", 1);
    expect(anchor.offset(geometry([["older", 100], ["opener", 500]]), "older", 10, 999)).toBe(30);
  });

  it("follows a header that changed size without a commit", () => {
    const anchor = new PrependAnchor();
    anchor.remember(geometry([["header", 80], ["opener", 500]]), "opener", 1);
    anchor.refresh(geometry([["header", 30], ["opener", 500]]), "opener", 1);
    // The opener started at 46, not 96, when the older row took the header's place.
    expect(anchor.offset(geometry([["older", 100], ["opener", 500]]), "older", 10, 999)).toBe(80);
  });

  it("keeps what it remembers while inserted rows are being measured", () => {
    const anchor = new PrependAnchor();
    anchor.remember(geometry([["opener", 500]]), "opener", 0);
    const after = geometry([["older", 100], ["opener", 500]]);
    anchor.refresh(after, "older", 0);
    expect(anchor.offset(after, "older", 10, 999)).toBe(110);
  });

  it("leaves the offset alone when nothing was inserted before the first row", () => {
    const anchor = new PrependAnchor();
    const list = geometry([["opener", 500]]);
    expect(anchor.offset(list, "opener", 0, 42)).toBe(42);
    anchor.remember(list, "opener", 0);
    expect(anchor.offset(geometry([["opener", 500], ["reply", 90]]), "opener", 0, 42)).toBe(42);
  });

  it("leaves the offset alone when the first row is gone", () => {
    const anchor = new PrependAnchor();
    anchor.remember(geometry([["opener", 500]]), "opener", 0);
    expect(anchor.offset(geometry([["other", 500]]), "other", 5, 42)).toBe(42);
  });
});
