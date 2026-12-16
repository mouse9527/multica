// @vitest-environment node
// Added by the mouse9527/multica fork: the three heights of the region above a Super Agent chat's input (M-938).
import { describe, expect, it } from "vitest";
import type { StorageAdapter } from "@multica/core/types";
import {
  DEFAULT_DOCK_SNAP,
  DOCK_COLLAPSED_PX,
  DOCK_SNAP_STORAGE_KEY,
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
    expect(snapAfterDrag({ from: "half", startPx: 400, endPx: 150, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "collapsed", startPx: 84, endPx: 380, fullPx: FULL })).toBe("half");
    expect(snapAfterDrag({ from: "half", startPx: 400, endPx: 700, fullPx: FULL })).toBe("full");
    expect(snapAfterDrag({ from: "full", startPx: 800, endPx: 100, fullPx: FULL })).toBe("collapsed");
  });

  it("goes a step its way after a deliberate pull that stays nearer where it started", () => {
    // 60px up from half is still nearest half, but it was meant to go up.
    expect(snapAfterDrag({ from: "half", startPx: 400, endPx: 460, fullPx: FULL })).toBe("full");
    expect(snapAfterDrag({ from: "half", startPx: 400, endPx: 340, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "full", startPx: 800, endPx: 740, fullPx: FULL })).toBe("half");
  });

  it("stays after a short nudge or a press that did not move", () => {
    expect(snapAfterDrag({ from: "half", startPx: 400, endPx: 430, fullPx: FULL })).toBe("half");
    expect(snapAfterDrag({ from: "collapsed", startPx: 84, endPx: 86, fullPx: FULL })).toBe("collapsed");
    expect(snapAfterDrag({ from: "full", startPx: 800, endPx: 800, fullPx: FULL })).toBe("full");
  });

  it("lands from a half that was shorter than halfway by where it is let go", () => {
    // Half with little content is 120px tall: pulled up past halfway it is full.
    expect(snapAfterDrag({ from: "half", startPx: 120, endPx: 650, fullPx: FULL })).toBe("full");
    // Pulled 50px up it stays.
    expect(snapAfterDrag({ from: "half", startPx: 120, endPx: 170, fullPx: FULL })).toBe("half");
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
