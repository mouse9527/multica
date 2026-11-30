// @vitest-environment node
import { describe, expect, it } from "vitest";
import { stableFirstItemIndex } from "./stable-first-item-index";

const BASE = 1_000_000;

describe("stableFirstItemIndex", () => {
  it("uses the initial index for a list it has not seen before", () => {
    expect(stableFirstItemIndex(null, ["a", "b"], BASE)).toBe(BASE);
    expect(stableFirstItemIndex({ keys: [], firstIndex: 7 }, ["a"], BASE)).toBe(BASE);
  });

  it("keeps the index when rows are only appended", () => {
    const prev = { keys: ["a", "b", "c"], firstIndex: BASE };
    expect(stableFirstItemIndex(prev, ["a", "b", "c", "d", "e"], BASE)).toBe(BASE);
  });

  it("raises the index by the rows a refetch pushed out of the top", () => {
    const prev = { keys: ["a", "b", "c", "d"], firstIndex: BASE };
    // Same page size: two new rows at the bottom, the two oldest gone.
    expect(stableFirstItemIndex(prev, ["c", "d", "e", "f"], BASE)).toBe(BASE + 2);
  });

  it("lowers the index by the rows actually prepended, not the raw page size", () => {
    const prev = { keys: ["c", "d"], firstIndex: BASE };
    // A 5-message older page of which 2 rows are hidden: the caller lowers its
    // initial by 5, but only 3 rows land above "c".
    expect(stableFirstItemIndex(prev, ["x", "y", "z", "c", "d"], BASE - 5)).toBe(BASE - 3);
  });

  it("anchors on the first shared row when the top both lost and gained rows", () => {
    const prev = { keys: ["a", "b", "c", "d"], firstIndex: BASE };
    // "a" dropped, "n" (a row that was hidden) appears above "b".
    expect(stableFirstItemIndex(prev, ["n", "b", "c", "d"], BASE)).toBe(BASE);
    // "a" and "b" dropped, "c" now first.
    expect(stableFirstItemIndex(prev, ["c", "d"], BASE)).toBe(BASE + 2);
  });

  it("keeps the previous index when no row is shared", () => {
    const prev = { keys: ["a", "b"], firstIndex: BASE + 4 };
    expect(stableFirstItemIndex(prev, ["x", "y"], BASE)).toBe(BASE + 4);
  });

  it("anchors on the first occurrence of a repeated key", () => {
    const prev = { keys: ["a", "b", "b"], firstIndex: BASE };
    expect(stableFirstItemIndex(prev, ["b", "c"], BASE)).toBe(BASE + 1);
  });
});
