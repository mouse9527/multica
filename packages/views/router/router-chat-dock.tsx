// Added by the mouse9527/multica fork: one region above the input of a Super Agent chat (M-732), dragged between three heights (M-938), never sideways (M-946), by its top line with no handle or button in view (M-952), never put away by a pull in the list, back at half when a to-do comes (M-1094).
//
// Above a Super Agent chat's input sit the wakeup strip, the owner's to-do
// bar, the pending events and the queued messages. Upstream lays the strip
// and the queue out on their own (the queue tucked under the composer, inset
// from it), and the fork's bars had a third width. In a chat with the to-do
// book or a Super Agent, they go into one region instead: the input's column
// (CHAT_GUTTER + CHAT_COLUMN), so every bar has the input's left and right
// edges, stacked in that order, scrolling by itself rather than pushing the
// conversation out of view. The strip and the queue keep their own markup;
// the region only drops their own gutter and the queue's inset and tuck
// through their data-slot hooks, so no upstream component changes. Every
// other chat, and every chat while the fork's flags are off, gets the strip
// and the queue exactly as upstream.
//
// The region stops at one of three heights (router-chat-dock-snap): collapsed
// to one line, half (as tall as its content, at most half the conversation)
// or full, over the whole conversation. Its top line (DOCK_GRIP_PX, usually
// the to-do bar's summary row) drags it between them with a finger or a
// mouse, following the pointer and snapping on release; nothing marks it.
// Below that line the list scrolls under a finger at every height. In a Super
// Agent chat in a browser a finger changes the height only by the to-do bar's
// summary row, wherever it is, and no pull in the list does (M-1094);
// in the desktop app, and in a chat that has the book without being a Super
// Agent's, a finger pulling down from the top of the list brings the region
// down a step (dockDragStart). A press that does not move is a tap on what is
// under it; one that moves is not a tap. For the keyboard and screen readers a handle
// (a step with the arrow keys) and a full screen / restore button stay in the
// region, unseen until focused; Esc leaves full screen. The height is kept on
// this device. On a phone or a tablet, a Super Agent chat is collapsed on its
// own: the others are not, and a to-do that was not there then brings it back
// to half, at once or when it is next opened (useDockSnap); only the height
// changes, so what the owner is typing, the focus and the keyboard stay. The
// list never scrolls sideways: long words and hashes break to fit its width.
// With the soft keyboard up, the region keeps within what is visible: it is
// no taller than the visible space above its bottom edge, and when the
// keyboard covers that edge it is lifted onto the visible bottom. Nothing
// then goes full screen (a drag, the button, the keys), leaving the input in
// view; a region already full can still be restored.

import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
  type RefObject,
} from "react";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import {
  OWNER_TODO_FLAG,
  ROUTER_CHAT_FLAG,
  useOwnerTodoBook,
  type OwnerTodo,
} from "@multica/core/router";
import { Button } from "@multica/ui/components/ui/button";
import { isDesktopApp, useIsTouchWeb } from "@multica/ui/hooks/use-mobile";
import { Maximize2, Minimize2 } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CHAT_COLUMN, CHAT_GUTTER } from "../chat/components/chat-column";
import { useVisualViewportKeyboard, type VisualViewportKeyboard } from "../chat/components/use-visual-viewport-keyboard";
import { useT } from "../i18n";
import {
  DEFAULT_DOCK_SNAP,
  DOCK_COLLAPSED_PX,
  DOCK_SNAPS,
  DRAG_SLOP_PX,
  DockFullProvider,
  collapseDockChat,
  dockChatSnap,
  dockChatsRecord,
  dockDragStart,
  dockSnapHeights,
  followDockDevice,
  measureDockFullPx,
  parseDockChats,
  readDockSnap,
  reopenDockChat,
  snapAfterDrag,
  stepDockSnap,
  subscribeDockChats,
  writeDockSnap,
  type DockSnap,
} from "./router-chat-dock-snap";
import { RouterChatPendingBar } from "./router-chat-pending";
import { useIsRouterChat } from "./router-chat-marker";

/**
 * Inside the region the strip and the queue take the region's column: their
 * own gutter, the queue's inset (mx-3, pb-4) and its tuck under the composer
 * (-mb-3) go. A descendant selector outranks their single-class utilities,
 * the gutter's container-query steps included.
 */
const DOCKED_UPSTREAM =
  "[&_[data-slot=chat-wakeup-strip]]:px-0 [&_[data-slot=chat-wakeup-strip]]:mb-0 " +
  "[&_[data-slot=chat-queue-shell]]:px-0 [&_[data-slot=chat-queue-shell]]:mb-0 " +
  "[&_[data-slot=chat-queue]]:mx-0 [&_[data-slot=chat-queue]]:pb-0";

export type RouterChatDockProps = {
  sessionId: string | null | undefined;
  /** The chat's agent, named on decided to-dos. */
  agentName?: string | null;
  /** The upstream wakeup strip, in its slot. */
  wakeup: ReactNode;
  /** The upstream queued-message list. */
  queue: ReactNode;
};

export function RouterChatDock({ sessionId, agentName, wakeup, queue }: RouterChatDockProps) {
  const routerOn = useFeatureEnabled(ROUTER_CHAT_FLAG, false);
  const todoOn = useFeatureEnabled(OWNER_TODO_FLAG, false);
  if (!sessionId || (!routerOn && !todoOn)) {
    return (
      <>
        {wakeup}
        {queue}
      </>
    );
  }
  return (
    <Dock key={sessionId} chatId={sessionId} agentName={agentName} wakeup={wakeup} queue={queue} todoOn={todoOn} />
  );
}

function Dock({
  chatId,
  agentName,
  wakeup,
  queue,
  todoOn,
}: {
  chatId: string;
  agentName?: string | null;
  wakeup: ReactNode;
  queue: ReactNode;
  todoOn: boolean;
}) {
  const wsId = useWorkspaceId();
  const superAgent = useIsRouterChat(chatId);
  const { data: book } = useOwnerTodoBook(wsId, chatId, { enabled: todoOn });
  if (!superAgent && !(todoOn && book?.enabled)) {
    return (
      <>
        {wakeup}
        {queue}
      </>
    );
  }
  return (
    <DockRegion
      chatId={chatId}
      todos={book ? (book.enabled ? book.todos : NO_TODOS) : todoOn ? null : NO_TODOS}
      superAgent={superAgent}
    >
      {wakeup}
      <RouterChatPendingBar sessionId={chatId} agentName={agentName} />
      {queue}
    </DockRegion>
  );
}

const NO_TODOS: OwnerTodo[] = [];

/** The region's height at each stop; a drag sets its height directly. */
const SNAP_CLASS: Record<DockSnap, string> = {
  // DOCK_COLLAPSED_PX.
  collapsed: "max-h-14 shrink-0",
  half: "max-h-[50%] shrink-0",
  // Takes nearly all the space the conversation would grow into.
  full: "grow-[1000] basis-0",
};

type Drag = {
  pointerId: number;
  pointerType: string;
  /** The height it started from: a to-do may bring the region back to half meanwhile. */
  from: DockSnap;
  startY: number;
  startPx: number;
  fullPx: number;
  moved: boolean;
  /**
   * Only a pull down drags it (from the top of the list), one step at most:
   * its height stays between the next stop down and where it started.
   */
  downOnly: boolean;
  /** A pull down in a list that never moves the region: downOnly, and nothing follows it. */
  holds: boolean;
  minPx: number;
  maxPx: number;
};

/** Text fields keep their own touch: placing the caret, selecting, scrolling. */
const FIELD = "input, textarea, select, [contenteditable]:not([contenteditable='false'])";

/** The to-do bar's summary row ("3 to-dos"), in OwnerTodoBar. */
const TODO_ROW = "[data-owner-todo-summary]";

/**
 * Where the region stands, kept on this device, and where full screen goes
 * back to: the height it was entered from, half when it was kept full.
 *
 * In a Super Agent chat on a phone or a tablet, collapsing it is about that
 * chat alone (M-1094): the device's height is not collapsed, and the chat keeps
 * which to-dos it had. An open to-do that was not there then brings it back to
 * half, where it stays once that to-do is dealt with. Everywhere else the
 * device's height is all there is.
 *
 * On a phone or a tablet a chat cannot be collapsed, and goes no lower than
 * half, until it is known what that means: whether it is a Super Agent's
 * (superAgent undefined until then), or it would collapse every other chat
 * too; and, if it is, which to-dos it has.
 */
function useDockSnap(chatId: string, todos: OwnerTodo[] | null, superAgent: boolean | undefined) {
  const touchWeb = useIsTouchWeb();
  const canCollapse = !touchWeb || superAgent === false || (superAgent === true && todos !== null);
  const [device, setDevice] = useState<DockSnap>(readDockSnap);
  const record = useSyncExternalStore(
    subscribeDockChats,
    () => dockChatsRecord(),
    () => null,
  );
  const own = useMemo(() => parseDockChats(record), [record])[chatId];
  // Only a Super Agent chat has its own height kept, so one that has goes by
  // it, and comes back to half for good, before it is known to be one.
  const alone = touchWeb && (superAgent === true || (superAgent === undefined && own !== undefined));
  const snap = alone ? dockChatSnap(device, own, todos ?? NO_TODOS) : device;
  // Back at half for a to-do: kept, so that it stays there once none is open.
  const reopened = alone && snap === "half" && own !== "half" && (own !== undefined || device === "collapsed");
  // Before anything else can happen: a collapse right after starts afresh.
  useLayoutEffect(() => {
    if (reopened) reopenDockChat(chatId);
  }, [reopened, chatId]);
  const [restoreTo, setRestoreTo] = useState<DockSnap>(() => (snap === "full" ? DEFAULT_DOCK_SNAP : snap));
  const setSnap = useCallback(
    (to: DockSnap) => {
      const next = to === "collapsed" && !canCollapse ? "half" : to;
      if (next === snap) return;
      if (next === "full") setRestoreTo(snap);
      if (alone && next === "collapsed" && todos) {
        collapseDockChat(chatId, todos);
        // Full screen was left here: the other chats do not open over their
        // conversation. One left at full while this chat stood at its own
        // height keeps it.
        if (snap !== "full") return;
        setDevice("half");
        writeDockSnap("half");
        return;
      }
      if (next !== "collapsed") followDockDevice(chatId);
      setDevice(next);
      writeDockSnap(next);
    },
    [snap, alone, canCollapse, chatId, todos],
  );
  return { snap, setSnap, restoreTo };
}

/** How the region fits what is visible while the soft keyboard is up. */
type KeyboardFit = { lift: number; cap: number };

/**
 * With the soft keyboard up, where the region's bottom edge is against the
 * visible bottom: the keyboard narrows only the visual viewport, so the
 * region, laid out above the input at the bottom of the layout, can sit
 * partly or wholly behind it. lift moves it up onto the visible bottom; cap
 * is the visible height above that edge, never under collapsed. Measured
 * when the keyboard moves and whenever anything in the column the region
 * sits in (the region included) changes size or comes and goes: the input
 * under it grows with a multi-line draft on its own, moving the region's
 * bottom edge while the keyboard stays as it is. Nothing while the keyboard
 * is down.
 */
function useKeyboardFit(
  dockRef: RefObject<HTMLDivElement | null>,
  keyboard: VisualViewportKeyboard | null,
): KeyboardFit | null {
  const [fit, setFit] = useState<KeyboardFit | null>(null);
  const [layoutChanges, setLayoutChanges] = useState(0);
  const up = keyboard !== null;
  useEffect(() => {
    const column = dockRef.current?.parentElement;
    if (!up || !column || typeof ResizeObserver === "undefined") return;
    const remeasure = () => setLayoutChanges((n) => n + 1);
    const resizes = new ResizeObserver(remeasure);
    const watch = () => {
      resizes.disconnect();
      resizes.observe(column);
      for (const child of Array.from(column.children)) resizes.observe(child);
    };
    watch();
    // A part added to or taken from the column moves the region too.
    const children = new MutationObserver(() => {
      watch();
      remeasure();
    });
    children.observe(column, { childList: true });
    return () => {
      resizes.disconnect();
      children.disconnect();
    };
  }, [dockRef, up]);
  const appliedLift = fit?.lift ?? 0;
  useLayoutEffect(() => {
    const dock = dockRef.current;
    if (!keyboard || !dock) {
      setFit((prev) => (prev === null ? prev : null));
      return;
    }
    const visibleBottom = document.documentElement.clientHeight - keyboard.occludedBottom;
    const visibleTop = visibleBottom - keyboard.viewportHeight;
    // Where the bottom edge is laid out, before the lift now applied.
    const bottom = dock.getBoundingClientRect().bottom + appliedLift;
    const lift = Math.max(0, Math.round(bottom - visibleBottom));
    const cap = Math.max(DOCK_COLLAPSED_PX, Math.round(Math.min(bottom, visibleBottom) - visibleTop));
    setFit((prev) => (prev && prev.lift === lift && prev.cap === cap ? prev : { lift, cap }));
  }, [dockRef, keyboard, appliedLift, layoutChanges]);
  return keyboard ? fit : null;
}

function DockRegion({
  chatId,
  todos,
  superAgent,
  children,
}: {
  chatId: string;
  /** The chat's to-dos; none without the book, null while it is not read yet. */
  todos: OwnerTodo[] | null;
  /** Whether the chat is a Super Agent's; undefined while that is not known. */
  superAgent: boolean | undefined;
  children: ReactNode;
}) {
  const { t } = useT("router");
  const columnId = useId();
  const dockRef = useRef<HTMLDivElement>(null);
  const columnRef = useRef<HTMLDivElement>(null);
  const drag = useRef<Drag | null>(null);
  // The click that ends a drag is not a tap on what it started on.
  const swallowClick = useRef(false);
  const [dragPx, setDragPx] = useState<number | null>(null);
  const { snap, setSnap, restoreTo } = useDockSnap(chatId, todos, superAgent);
  const touchWeb = useIsTouchWeb();
  // Decided by the owner for Super Agent chats in a browser only (M-1094). On
  // a phone or a tablet the list keeps still too while that is not known, so
  // as not to collapse one that is; a computer's touch screen is as before.
  const listHolds = superAgent === undefined ? touchWeb : superAgent && !isDesktopApp();
  const keyboard = useVisualViewportKeyboard();
  const fit = useKeyboardFit(dockRef, keyboard);
  const full = snap === "full";
  // With the soft keyboard up nothing goes full screen, leaving the input in
  // view; a region already full stays so and can be restored.
  const highest: DockSnap = keyboard ? "half" : "full";
  const restore = useCallback(() => setSnap(restoreTo), [setSnap, restoreTo]);

  // Esc leaves full screen, unless something above the region (a dialog, a
  // menu) took it first, or the region is hidden (nothing in it), when the
  // owner cannot see what Esc would change.
  useEffect(() => {
    if (!full) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || e.isComposing) return;
      if (!columnRef.current?.hasChildNodes()) return;
      restore();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [full, restore]);

  const dragHeight = (d: Drag, clientY: number) => Math.min(d.maxPx, Math.max(d.minPx, d.startPx + d.startY - clientY));

  // The list under the top line scrolls, and a browser that scrolls (or
  // bounces) it under a finger cancels the pointer; Safari decides that by
  // what the finger landed on, which no class can mark for a line of the
  // list. So a move the region may take is kept from the browser: every move
  // of a press on the top line, and from the top of the list one going down
  // (or any once it is dragging); one going up there is left to scroll the
  // list. Where the list never moves the region, a pull down from its top is
  // kept all the same: a list too short to scroll would hand it to the page,
  // which some browsers reload. The start of a touch is left alone, keeping a
  // tap a tap. React listens to touchmove passively, hence a listener of its
  // own.
  useEffect(() => {
    const dock = dockRef.current;
    if (!dock) return;
    const onTouchMove = (e: TouchEvent) => {
      const d = drag.current;
      const y = e.touches[0]?.clientY;
      if (!d || y === undefined || !e.cancelable) return;
      if (!d.downOnly || d.moved || y >= d.startY) e.preventDefault();
    };
    dock.addEventListener("touchmove", onTouchMove, { passive: false });
    return () => dock.removeEventListener("touchmove", onTouchMove);
  }, []);

  // A drag follows the pointer wherever it goes, off the region too: a mouse
  // flung past the region's edge moves, and is let go, over the
  // conversation, before the region has the capture. So the moves and the
  // release of a press the region may take are watched on the window until
  // the press ends, through handlers that see this render's state.
  const handlers = useRef<Record<"move" | "up" | "cancel", (e: PointerEvent) => void> | null>(null);
  const unwatch = useRef<(() => void) | null>(null);
  const endDrag = () => {
    drag.current = null;
    setDragPx(null);
    unwatch.current?.();
  };
  const watch = () => {
    unwatch.current?.();
    const move = (e: PointerEvent) => handlers.current?.move(e);
    const up = (e: PointerEvent) => handlers.current?.up(e);
    const cancel = (e: PointerEvent) => handlers.current?.cancel(e);
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", cancel);
    unwatch.current = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", cancel);
      unwatch.current = null;
    };
  };
  useEffect(() => () => unwatch.current?.(), []);

  const onPointerDown = (e: ReactPointerEvent<HTMLDivElement>) => {
    swallowClick.current = false;
    const dock = dockRef.current;
    const target = e.target;
    // A menu or popover opened from inside renders elsewhere, its events
    // still bubbling here through React.
    if (!dock || !(target instanceof Element) || !dock.contains(target)) return;
    if (e.pointerType === "mouse" && e.button !== 0) return;
    const todoRow = dock.querySelector(TODO_ROW);
    const start = dockDragStart({
      pointerType: e.pointerType,
      fromTop: e.clientY - dock.getBoundingClientRect().top,
      onTodoRow: todoRow && todoRow.contains(target),
      onField: target.closest(FIELD) !== null,
      listScrollTop: columnRef.current?.scrollTop ?? 0,
      listHolds,
      collapsed: snap === "collapsed",
    });
    if (!start) return;
    // A mouse dragging the top line does not select its text; its click
    // still comes.
    if (e.pointerType === "mouse") e.preventDefault();
    const startPx = dock.offsetHeight;
    const fullPx = measureDockFullPx(dock);
    const downOnly = start !== "any";
    drag.current = {
      pointerId: e.pointerId,
      pointerType: e.pointerType,
      from: snap,
      startY: e.clientY,
      startPx,
      fullPx,
      moved: false,
      downOnly,
      holds: start === "hold",
      minPx: downOnly ? Math.min(startPx, dockSnapHeights(fullPx)[stepDockSnap(snap, -1)]) : DOCK_COLLAPSED_PX,
      maxPx: downOnly ? startPx : fullPx,
    };
    watch();
  };
  const onPointerMove = (e: PointerEvent) => {
    const d = drag.current;
    if (!d || d.pointerId !== e.pointerId) return;
    // A mouse whose button is up let go where nothing told the region.
    if (d.pointerType === "mouse" && (e.buttons & 1) === 0) {
      endDrag();
      return;
    }
    if (!d.moved) {
      const down = e.clientY - d.startY;
      if (Math.abs(down) < DRAG_SLOP_PX) return;
      // Going up from the top of the list scrolls the list.
      if (d.downOnly && down < 0) {
        endDrag();
        return;
      }
      d.moved = true;
      if (d.holds) return;
      // Captured only now, so a press that does not move stays a tap on
      // what is under it.
      try {
        dockRef.current?.setPointerCapture(e.pointerId);
      } catch {
        // No capture (an old browser, or the pointer is gone): the window still sees the moves.
      }
    }
    if (!d.holds) setDragPx(dragHeight(d, e.clientY));
  };
  const onPointerUp = (e: PointerEvent) => {
    const d = drag.current;
    if (!d || d.pointerId !== e.pointerId) return;
    endDrag();
    if (!d.moved) return;
    swallowClick.current = true;
    if (d.holds) return;
    const landed = snapAfterDrag({
      from: d.from,
      movedPx: d.startY - e.clientY,
      endPx: dragHeight(d, e.clientY),
      fullPx: d.fullPx,
      highest,
      oneStepDown: d.downOnly,
    });
    if (landed !== d.from) setSnap(landed);
  };
  const onPointerCancel = (e: { pointerId: number }) => {
    if (drag.current?.pointerId !== e.pointerId) return;
    endDrag();
  };
  useLayoutEffect(() => {
    handlers.current = { move: onPointerMove, up: onPointerUp, cancel: onPointerCancel };
  });
  // A finger's press is captured by what it pressed; the region taking the
  // capture once the press moves makes that part lose it, and its event
  // bubbles here. Only the region losing its own capture ends the drag.
  const onLostPointerCapture = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget) return;
    onPointerCancel(e);
  };
  const onClickCapture = (e: ReactMouseEvent<HTMLDivElement>) => {
    // detail is 0 for a click from the keyboard, which no drag ends.
    if (!swallowClick.current || e.detail === 0) return;
    swallowClick.current = false;
    e.preventDefault();
    e.stopPropagation();
  };
  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    const next =
      e.key === "ArrowUp"
        ? stepDockSnap(snap, 1)
        : e.key === "ArrowDown"
          ? stepDockSnap(snap, -1)
          : e.key === "Home"
            ? "collapsed"
            : e.key === "End"
              ? "full"
              : null;
    if (!next) return;
    e.preventDefault();
    const capped =
      DOCK_SNAPS.indexOf(next) > DOCK_SNAPS.indexOf(highest) && DOCK_SNAPS.indexOf(next) > DOCK_SNAPS.indexOf(snap)
        ? highest
        : next;
    if (capped !== snap) setSnap(capped);
  };

  const style: CSSProperties & Record<`--${string}`, string> = {};
  if (dragPx !== null) style.height = dragPx;
  // With the soft keyboard up, the region stays in view: no taller than the
  // visible space above it (collapsed is one line already), and lifted onto
  // the visible bottom, over what it covers, when the keyboard hides it.
  const capped = fit !== null && (dragPx !== null || snap !== "collapsed");
  if (capped) style["--dock-keyboard-cap"] = `${fit.cap}px`;
  const lifted = fit !== null && fit.lift > 0;
  if (lifted) style["--dock-keyboard-lift"] = `${fit.lift}px`;
  const snapLabel = {
    collapsed: t(($) => $.dock.snap_collapsed),
    half: t(($) => $.dock.snap_half),
    full: t(($) => $.dock.snap_full),
  }[snap];

  return (
    <div
      ref={dockRef}
      data-slot="router-chat-dock"
      data-dock-snap={snap}
      data-dock-dragging={dragPx !== null || undefined}
      style={style}
      onPointerDown={onPointerDown}
      onLostPointerCapture={onLostPointerCapture}
      onClickCapture={onClickCapture}
      className={cn(
        CHAT_GUTTER,
        "flex min-h-0 min-w-0 flex-col has-[[data-dock-column]:empty]:hidden",
        dragPx !== null ? "shrink-0 cursor-row-resize select-none" : SNAP_CLASS[snap],
        capped && (dragPx === null && snap === "half" ? "max-h-[min(50%,var(--dock-keyboard-cap))]" : "max-h-(--dock-keyboard-cap)"),
        lifted && "relative z-sticky -translate-y-(--dock-keyboard-lift) bg-background",
      )}
    >
      {/* For the keyboard and screen readers only: unseen until focused. */}
      <div data-dock-keys className="sr-only shrink-0 has-[:focus-visible]:not-sr-only">
        <div className={cn(CHAT_COLUMN, "flex items-center justify-end gap-1 pt-1.5")}>
          <div
            role="separator"
            tabIndex={0}
            aria-orientation="horizontal"
            aria-label={t(($) => $.dock.handle)}
            aria-controls={columnId}
            aria-valuemin={0}
            aria-valuemax={DOCK_SNAPS.length - 1}
            aria-valuenow={DOCK_SNAPS.indexOf(snap)}
            aria-valuetext={snapLabel}
            data-dock-handle
            onKeyDown={onKeyDown}
            className="rounded-sm px-2 text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring"
          >
            <span aria-hidden>{snapLabel}</span>
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="shrink-0 text-muted-foreground"
            aria-label={full ? t(($) => $.dock.restore) : t(($) => $.dock.full)}
            aria-keyshortcuts={full ? "Escape" : undefined}
            aria-controls={columnId}
            disabled={!full && highest !== "full"}
            data-dock-full-toggle
            onClick={() => (full ? restore() : setSnap("full"))}
          >
            {full ? <Minimize2 aria-hidden /> : <Maximize2 aria-hidden />}
          </Button>
        </div>
      </div>
      <div
        id={columnId}
        ref={columnRef}
        data-dock-column
        className={cn(
          CHAT_COLUMN,
          DOCKED_UPSTREAM,
          "flex min-h-0 flex-auto flex-col gap-1.5 overflow-x-hidden overflow-y-auto overscroll-contain py-1.5 wrap-anywhere empty:hidden",
        )}
      >
        <DockFullProvider value={full}>{children}</DockFullProvider>
      </div>
    </div>
  );
}
