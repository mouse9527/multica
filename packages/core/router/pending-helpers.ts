// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
//
// Pure helpers shared by web/desktop (pending.ts) and mobile, which imports
// them through the `@multica/core/router/pending-helpers` subpath.

import type { RouterChatPending } from "./types";

/** How long after the estimated send time the list is read once more. */
export const ROUTER_PENDING_RECHECK_MS = 5_000;

/** Nothing pending, for a chat that is not a Super Agent chat or a response that did not parse. */
export function emptyRouterChatPending(chatId: string): RouterChatPending {
  return {
    chat_session_id: chatId,
    count: 0,
    events: [],
    due_at: null,
    estimated_at: null,
    blocked: false,
    dispatch_interval_seconds: 15,
  };
}

/** Whether a chat:router_pending payload concerns chatId. */
export function isRouterPendingFor(payload: unknown, chatId: string): boolean {
  return (
    !!payload &&
    typeof payload === "object" &&
    (payload as { chat_session_id?: unknown }).chat_session_id === chatId
  );
}

/** Seconds until the batch is estimated to go out; 0 once that time has passed, null without an estimate. */
export function routerPendingSecondsLeft(pending: RouterChatPending, now: number): number | null {
  if (!pending.estimated_at) return null;
  const at = Date.parse(pending.estimated_at);
  if (Number.isNaN(at)) return null;
  return Math.max(0, Math.ceil((at - now) / 1000));
}

/** Milliseconds from now until the one re-read after the estimate; null without an estimate or with nothing pending. */
export function routerPendingRecheckDelay(pending: RouterChatPending | undefined, now: number): number | null {
  if (!pending || pending.count === 0 || !pending.estimated_at) return null;
  const at = Date.parse(pending.estimated_at);
  if (Number.isNaN(at)) return null;
  return Math.max(0, at - now) + ROUTER_PENDING_RECHECK_MS;
}
