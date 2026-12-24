// Added by the mouse9527/multica fork: the three heights of the region above a Super Agent chat's input (M-938), dragged by its top line (M-946, M-952), never put away by a pull in the list, back at half when a to-do comes (M-1094).
//
// The region (RouterChatDock) stops at one of three heights: collapsed (one
// line), half (at most half the conversation, as tall as its content) and
// full (over the whole conversation). The owner drags it between them by its
// top line, or uses Esc, the arrow keys or the restore control kept for the
// keyboard and screen readers; a drag snaps to the nearest height on release,
// and a deliberate drag of SNAP_FLING_PX goes at least one step its way. The
// last height is kept on this device, for every chat. On a phone or a tablet,
// a Super Agent chat in a browser that gets an open to-do after the region was
// collapsed shows it at half again (DockCollapse, M-1094); the other chats
// stay collapsed.
//
// Who takes a press (dockDragStart): its top DOCK_GRIP_PX (the first line,
// usually the to-do bar's summary row) moves the region, for any pointer and
// at any height. Below it the list scrolls under a finger at every height; a
// mouse there selects text. In a Super Agent chat in a browser a finger in the
// list never changes the height (M-1094), and the top line is the line itself:
// once it is scrolled away, what took its place is the list. The desktop app,
// and a chat that has the to-do book without being a Super Agent's, keep the
// earlier rule: a finger pulling down from the top of the list moves the
// region down one step at most (snapAfterDrag's oneStepDown).
//
// The pure parts live here so they can be tested without a layout; the
// region renders them.

import { createContext, useContext } from "react";
import { defaultStorage } from "@multica/core/platform";
import type { OwnerTodo } from "@multica/core/router";
import type { StorageAdapter } from "@multica/core/types";

export const DOCK_SNAPS = ["collapsed", "half", "full"] as const;
export type DockSnap = (typeof DOCK_SNAPS)[number];

/** The height the region takes when nothing is kept yet. */
export const DEFAULT_DOCK_SNAP: DockSnap = "half";

/**
 * Collapsed: one 44px line of the column, with the column's padding above
 * and below it (pt-1.5, pb-1.5).
 */
export const DOCK_COLLAPSED_PX = 56;

/**
 * The region's top this many pixels takes a drag, whatever is under it: the
 * first line, a 44px row under the column's top padding. A press there that
 * does not move is still a tap on what is under it.
 */
export const DOCK_GRIP_PX = 48;

/** A drag at least this long goes at least one step in its direction. */
export const SNAP_FLING_PX = 56;

/** A press that moves less than this is not a drag: the height stays. */
export const DRAG_SLOP_PX = 4;

export const DOCK_SNAP_STORAGE_KEY = "multica:router-chat-dock:snap";

export function isDockSnap(value: unknown): value is DockSnap {
  return typeof value === "string" && (DOCK_SNAPS as readonly string[]).includes(value);
}

/** The kept height, or the default when none is kept or storage is out of reach. */
export function readDockSnap(storage: StorageAdapter = defaultStorage): DockSnap {
  try {
    const value = storage.getItem(DOCK_SNAP_STORAGE_KEY);
    return isDockSnap(value) ? value : DEFAULT_DOCK_SNAP;
  } catch {
    return DEFAULT_DOCK_SNAP;
  }
}

export function writeDockSnap(snap: DockSnap, storage: StorageAdapter = defaultStorage): void {
  try {
    storage.setItem(DOCK_SNAP_STORAGE_KEY, snap);
  } catch {
    // Storage full or disabled: the height holds for this page only.
  }
}

export const DOCK_COLLAPSE_STORAGE_KEY = "multica:router-chat-dock:collapse";

/**
 * When the region was last collapsed on this device, so that a to-do that
 * comes later can be told from the ones the owner put away, also when it came
 * while the page was closed or another chat was open.
 */
export type DockCollapse = {
  /** This device's clock, in milliseconds. */
  at: number;
  /** The chat it was collapsed in; null when that is not known. */
  chatId: string | null;
  /** That chat's to-dos not yet closed at that moment. */
  known: string[];
  /** The chats back at half since then, for a to-do that came later. */
  reopened: string[];
};

type DockTodo = Pick<OwnerTodo, "id" | "status" | "created_at">;

/** The region collapsed now, in chatId with these to-dos. */
export function dockCollapsedNow(chatId: string | null, todos: readonly DockTodo[] | null): DockCollapse {
  const known = (todos ?? []).filter((t) => t.status === "open" || t.status === "decided").map((t) => t.id);
  return { at: Date.now(), chatId: todos ? chatId : null, known, reopened: [] };
}

/**
 * Whether the chat has an open to-do that came after the region was
 * collapsed. In the chat it was collapsed in, one that was not there then,
 * whatever the clocks say; in any other chat, one written later. A to-do that
 * was there and is open again after an undo is not a new one.
 */
export function hasTodoSinceCollapse(collapse: DockCollapse, chatId: string, todos: readonly DockTodo[]): boolean {
  return todos.some(
    (t) =>
      t.status === "open" &&
      (collapse.chatId === chatId ? !collapse.known.includes(t.id) : Date.parse(t.created_at) > collapse.at),
  );
}

const isStrings = (value: unknown): value is string[] => Array.isArray(value) && value.every((v) => typeof v === "string");

/**
 * The kept collapse. A region kept collapsed without one (collapsed before
 * M-1094, or an unreadable value) counts as collapsed now: what is there
 * stays put away, and the next to-do brings it back.
 */
export function readDockCollapse(storage: StorageAdapter = defaultStorage): DockCollapse | null {
  try {
    const value = JSON.parse(storage.getItem(DOCK_COLLAPSE_STORAGE_KEY) ?? "null") as Partial<DockCollapse> | null;
    if (
      value &&
      typeof value.at === "number" &&
      (value.chatId === null || typeof value.chatId === "string") &&
      isStrings(value.known) &&
      isStrings(value.reopened)
    ) {
      return { at: value.at, chatId: value.chatId, known: value.known, reopened: value.reopened };
    }
  } catch {
    // Unreadable, or storage out of reach.
  }
  return readDockSnap(storage) === "collapsed" ? dockCollapsedNow(null, null) : null;
}

export function writeDockCollapse(collapse: DockCollapse, storage: StorageAdapter = defaultStorage): void {
  try {
    storage.setItem(DOCK_COLLAPSE_STORAGE_KEY, JSON.stringify(collapse));
  } catch {
    // Storage full or disabled: it holds for this page only.
  }
}

/** One step up (+1) or down (-1), stopping at the ends. */
export function stepDockSnap(snap: DockSnap, step: 1 | -1): DockSnap {
  const i = DOCK_SNAPS.indexOf(snap) + step;
  return DOCK_SNAPS[Math.min(DOCK_SNAPS.length - 1, Math.max(0, i))]!;
}

/** The pixel height of each stop, for a region that can grow to fullPx. */
export function dockSnapHeights(fullPx: number): Record<DockSnap, number> {
  const full = Math.max(DOCK_COLLAPSED_PX, fullPx);
  return {
    collapsed: DOCK_COLLAPSED_PX,
    half: Math.max(DOCK_COLLAPSED_PX, Math.round(full / 2)),
    full,
  };
}

/**
 * Where a drag lands on release: the stop nearest the height it was let go
 * at, but a drag of SNAP_FLING_PX or more always moves at least one step its
 * way from where it started, so a short deliberate pull is enough on a phone.
 *
 * movedPx is how far the pointer went (up is positive), not how much the
 * height changed: the height stops at collapsed and full, so a region whose
 * half is as short as collapsed changes no height when pulled down, and the
 * pull still has to land it collapsed.
 */
export function snapAfterDrag({
  from,
  movedPx,
  endPx,
  fullPx,
  highest = "full",
  oneStepDown = false,
}: {
  from: DockSnap;
  movedPx: number;
  endPx: number;
  fullPx: number;
  /**
   * The highest stop a drag may land on unless it started there: half while
   * the soft keyboard is up, so a drag never covers the conversation and the
   * input the owner is typing in.
   */
  highest?: DockSnap;
  /**
   * A pull from the top of the list: it only comes down, and at most one
   * step, however far it went; it never goes up, even back above its start.
   */
  oneStepDown?: boolean;
}): DockSnap {
  if (oneStepDown) {
    const landed = landAfterDrag(from, Math.min(0, movedPx), endPx, fullPx);
    const lowest = stepDockSnap(from, -1);
    if (DOCK_SNAPS.indexOf(landed) > DOCK_SNAPS.indexOf(from)) return from;
    return DOCK_SNAPS.indexOf(landed) < DOCK_SNAPS.indexOf(lowest) ? lowest : landed;
  }
  const landed = landAfterDrag(from, movedPx, endPx, fullPx);
  return landed !== from && DOCK_SNAPS.indexOf(landed) > DOCK_SNAPS.indexOf(highest) ? highest : landed;
}

function landAfterDrag(from: DockSnap, movedPx: number, endPx: number, fullPx: number): DockSnap {
  const moved = movedPx;
  if (Math.abs(moved) < DRAG_SLOP_PX) return from;
  const heights = dockSnapHeights(fullPx);
  let nearest: DockSnap = from;
  let best = Number.POSITIVE_INFINITY;
  for (const snap of DOCK_SNAPS) {
    const d = Math.abs(heights[snap] - endPx);
    if (d < best) {
      best = d;
      nearest = snap;
    }
  }
  const at = DOCK_SNAPS.indexOf(from);
  const to = DOCK_SNAPS.indexOf(nearest);
  if (Math.abs(moved) < SNAP_FLING_PX) {
    // A short pull never lands the other way (a half shorter than halfway,
    // pulled up a little, is still nearer collapsed).
    if ((moved > 0 && to < at) || (moved < 0 && to > at)) return from;
    return nearest;
  }
  if (moved > 0 && to <= at) return stepDockSnap(from, 1);
  if (moved < 0 && to >= at) return stepDockSnap(from, -1);
  return nearest;
}

/**
 * The height the region can take at most: the column it sits in, less every
 * other part of it that does not give way (the header, banners, the input).
 * The conversation, which grows into the space left, gives way.
 */
export function measureDockFullPx(dock: HTMLElement): number {
  const column = dock.parentElement;
  if (!column) return dock.offsetHeight;
  let fixed = 0;
  for (const child of Array.from(column.children)) {
    if (child === dock || !(child instanceof HTMLElement)) continue;
    const grow = Number.parseFloat(getComputedStyle(child).flexGrow || "0");
    if (grow > 0) continue;
    fixed += child.offsetHeight;
  }
  return Math.max(DOCK_COLLAPSED_PX, column.clientHeight - fixed);
}

/**
 * How a press on the region may drag it: "any" follows the pointer both
 * ways; "down" only once it has gone down (a finger at the top of the list:
 * going up scrolls the list instead); "hold" is the same press where the list
 * never moves the region: a pull down moves nothing, the page behind it
 * included; null leaves the press to what is under it.
 */
export type DockDragStart = "any" | "down" | "hold" | null;

export function dockDragStart({
  pointerType,
  fromTop,
  onField,
  listScrollTop,
  listHolds,
  collapsed,
}: {
  /** The PointerEvent's pointerType: "mouse", "touch" or "pen". */
  pointerType: string;
  /** How far below the region's top edge it was pressed. */
  fromTop: number;
  /** Pressed on a text field, which keeps its own touch and selection. */
  onField: boolean;
  /** How far the list is scrolled down; below 0 while it bounces at the top. */
  listScrollTop: number;
  /** A finger in the list never changes the height (a Super Agent chat in a browser, M-1094). */
  listHolds: boolean;
  /** The region is one line tall: all of that line opens it, whatever it shows. */
  collapsed: boolean;
}): DockDragStart {
  if (onField) return null;
  const finger = pointerType !== "mouse";
  // Where a finger in the list never moves the region, the top line scrolls
  // away with the list.
  const lineScrolled = listHolds && finger && !collapsed ? Math.max(0, listScrollTop) : 0;
  if (fromTop + lineScrolled < DOCK_GRIP_PX) return "any";
  // A mouse selects text in the list and scrolls it with the wheel.
  if (!finger) return null;
  // Decided once, as the press starts: a list scrolled away from its top
  // keeps the whole gesture, so nothing is handed over mid-way.
  if (listScrollTop > 0) return null;
  return listHolds ? "hold" : "down";
}

/** Whether the region the content sits in is at full height. */
const DockFullContext = createContext(false);
export const DockFullProvider = DockFullContext.Provider;

/**
 * True inside a region at full height. The to-do bar then shows every open
 * card whole, as there is room for all of them.
 */
export function useDockFull(): boolean {
  return useContext(DockFullContext);
}
