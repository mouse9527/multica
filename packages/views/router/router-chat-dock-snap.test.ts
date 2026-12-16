// @vitest-environment node
// Added by the mouse9527/multica fork: the three heights of the region above a Super Agent chat's input (M-938), dragged anywhere on it (M-946).
import { describe, expect, it } from "vitest";
import type { StorageAdapter } from "@multica/core/types";
import {
  DEFAULT_DOCK_SNAP,
  DOCK_COLLAPSED_PX,
  DOCK_SNAP_STORAGE_KEY,
  dockDragStart,
  dockSnapHeights,
  readDockSnap,
  snapAfterDrag,
  stepDockSnap,
  writeDockSnap,
} from "./router-chat-dock-snap";

function memory(initial: Record<string, string> = {}): StorageAdapter & { values: Map<string, string> } {
  const values = new Map(Object.entries(initial));
  return {
    values,
    getItem: (k) => values.get(k) ?? null,
    setItem: (k, v) => void values.set(k, v),
    removeItem: (k) => void values.delete(k),
  };
}

const FULL = 800; // half is 400, collapsed 84

describe("the region's three heights", () => {
  it("puts half halfway and never below collapsed", () => {
    expect(dockSnapHeights(FULL)).toEqual({ collapsed: DOCK_COLLAPSED_PX, half: 400, full: 800 });
    expect(dockSnapHeights(50)).toEqual({ collapsed: DOCK_COLLAPSED_PX, half: DOCK_COLLAPSED_PX, full: DOCK_COLLAPSED_PX });
  });

  it("steps up and down, stopping at the ends", () => {
    expect(stepDockSnap("collapsed", 1)).toBe("half");
    expect(stepDockSnap("half", 1)).toBe("full");
    expect(stepDockSnap("full", 1)).toBe("full");
    expect(stepDockSnap("full", -1)).toBe("half");
    expect(stepDockSnap("collapsed", -1)).toBe("collapsed");
  });
});

describe("where a drag lands", () => {
  it("lands on the nearest height", () => {
    // Slow, long drags from half: let go nearer collapsed, half or full.
    expect(snapAfterDrag({ from: "half", movedPx: -250, endPx: 150, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "collapsed", movedPx: 296, endPx: 380, fullPx: FULL })).toBe("half");
    expect(snapAfterDrag({ from: "half", movedPx: 300, endPx: 700, fullPx: FULL })).toBe("full");
    expect(snapAfterDrag({ from: "full", movedPx: -700, endPx: 100, fullPx: FULL })).toBe("collapsed");
  });

  it("goes a step its way after a deliberate pull that stays nearer where it started", () => {
    // 60px up from half is still nearest half, but it was meant to go up.
    expect(snapAfterDrag({ from: "half", movedPx: 60, endPx: 460, fullPx: FULL })).toBe("full");
    expect(snapAfterDrag({ from: "half", movedPx: -60, endPx: 340, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "full", movedPx: -60, endPx: 740, fullPx: FULL })).toBe("half");
  });

  it("stays after a short nudge or a press that did not move", () => {
    expect(snapAfterDrag({ from: "half", movedPx: 30, endPx: 430, fullPx: FULL })).toBe("half");
    expect(snapAfterDrag({ from: "collapsed", movedPx: 2, endPx: 86, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "full", movedPx: 0, endPx: 800, fullPx: FULL })).toBe("full");
  });

  it("lands a pull by how far the pointer went when the height could not follow", () => {
    // Half with only a folded bar is as short as collapsed: pulled down, the
    // height stays at collapsed, yet the pull lands it collapsed.
    expect(snapAfterDrag({ from: "half", movedPx: -200, endPx: DOCK_COLLAPSED_PX, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "half", movedPx: -10, endPx: DOCK_COLLAPSED_PX, fullPx: FULL })).toBe("collapsed");
    // Full pulled further up stays full; collapsed pulled further down stays collapsed.
    expect(snapAfterDrag({ from: "full", movedPx: 300, endPx: FULL, fullPx: FULL })).toBe("full");
    expect(snapAfterDrag({ from: "collapsed", movedPx: -300, endPx: DOCK_COLLAPSED_PX, fullPx: FULL })).toBe("collapsed");
  });

  it("lands from a half that was shorter than halfway by where it is let go", () => {
    // Half with little content is 120px tall: pulled up past halfway it is full.
    expect(snapAfterDrag({ from: "half", movedPx: 530, endPx: 650, fullPx: FULL })).toBe("full");
    // Pulled 50px up it stays.
    expect(snapAfterDrag({ from: "half", movedPx: 50, endPx: 170, fullPx: FULL })).toBe("half");
  });
});

describe("a drag with the soft keyboard up", () => {
  it("lands no higher than half, so the input stays in view", () => {
    expect(snapAfterDrag({ from: "half", movedPx: 300, endPx: 700, fullPx: FULL, highest: "half" })).toBe("half");
    expect(snapAfterDrag({ from: "collapsed", movedPx: 700, endPx: 784, fullPx: FULL, highest: "half" })).toBe("half");
    expect(snapAfterDrag({ from: "collapsed", movedPx: 60, endPx: 144, fullPx: FULL, highest: "half" })).toBe("half");
  });

  it("still comes down, and stays full when it was full and did not move", () => {
    expect(snapAfterDrag({ from: "full", movedPx: -60, endPx: 740, fullPx: FULL, highest: "half" })).toBe("half");
    expect(snapAfterDrag({ from: "full", movedPx: -700, endPx: 100, fullPx: FULL, highest: "half" })).toBe("collapsed");
    expect(snapAfterDrag({ from: "full", movedPx: 30, endPx: FULL, fullPx: FULL, highest: "half" })).toBe("full");
    expect(snapAfterDrag({ from: "half", movedPx: -200, endPx: 200, fullPx: FULL, highest: "half" })).toBe("collapsed");
  });
});

describe("who takes a press on the region", () => {
  const press = { pointerType: "touch", onTopRow: false, onField: false, full: false, listScrollTop: 0 };

  it("lets a finger drag it from anywhere below full, however far the list is scrolled", () => {
    expect(dockDragStart(press)).toBe("any");
    expect(dockDragStart({ ...press, listScrollTop: 200 })).toBe("any");
    expect(dockDragStart({ ...press, pointerType: "pen" })).toBe("any");
  });

  it("leaves the full screen list to scroll, but takes a pull down from its top", () => {
    expect(dockDragStart({ ...press, full: true })).toBe("down");
    expect(dockDragStart({ ...press, full: true, listScrollTop: 1 })).toBeNull();
  });

  it("takes the top row from any pointer, full or not", () => {
    expect(dockDragStart({ ...press, onTopRow: true, full: true, listScrollTop: 300 })).toBe("any");
    expect(dockDragStart({ ...press, onTopRow: true, pointerType: "mouse" })).toBe("any");
  });

  it("leaves a mouse in the list to select text, and text fields their own touch", () => {
    expect(dockDragStart({ ...press, pointerType: "mouse" })).toBeNull();
    expect(dockDragStart({ ...press, pointerType: "mouse", full: true })).toBeNull();
    expect(dockDragStart({ ...press, onField: true })).toBeNull();
    expect(dockDragStart({ ...press, onField: true, full: true })).toBeNull();
  });
});

describe("the kept height", () => {
  it("defaults to half and reads back what was written", () => {
    const storage = memory();
    expect(readDockSnap(storage)).toBe(DEFAULT_DOCK_SNAP);
    writeDockSnap("full", storage);
    expect(storage.values.get(DOCK_SNAP_STORAGE_KEY)).toBe("full");
    expect(readDockSnap(storage)).toBe("full");
  });

  it("ignores a value it does not know and storage that throws", () => {
    expect(readDockSnap(memory({ [DOCK_SNAP_STORAGE_KEY]: "huge" }))).toBe(DEFAULT_DOCK_SNAP);
    const broken: StorageAdapter = {
      getItem: () => {
        throw new Error("denied");
      },
      setItem: () => {
        throw new Error("full");
      },
      removeItem: () => {},
    };
    expect(readDockSnap(broken)).toBe(DEFAULT_DOCK_SNAP);
    expect(() => writeDockSnap("collapsed", broken)).not.toThrow();
  });
});
