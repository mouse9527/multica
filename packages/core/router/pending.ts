// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
//
// A Super Agent chat gets its scopes' events in batches, sent some seconds
// after the last event. The chat shows what is waiting and when it goes out,
// and can send it right away. The list is read once and then follows the
// WebSocket: the server announces chat:router_pending to the chat's creator
// whenever an event is captured for the chat, a batch is sent or a batch turn
// ends, and a reconnect reads it again. It never polls; the one timer re-reads
// once when the estimated send time has passed, in case the announcement of
// that send was lost.

import { useEffect } from "react";
import { type QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useWS } from "../realtime/provider";
import { sendRouterChatPending } from "./api";
import { isRouterPendingFor, routerPendingRecheckDelay } from "./pending-helpers";
import { routerChatPendingOptions, routerKeys } from "./queries";
import type { RouterChatPendingSendResult } from "./types";

export {
  emptyRouterChatPending,
  isRouterPendingFor,
  ROUTER_PENDING_RECHECK_MS,
  routerPendingRecheckDelay,
  routerPendingSecondsLeft,
} from "./pending-helpers";

/**
 * Reads the chat's pending events again. Invalidation alone reuses a first
 * read still in flight, which may have started before the change it is told
 * about: cancel that read first, so the list read afterwards has the change.
 */
export async function refreshRouterChatPending(qc: QueryClient, wsId: string, chatId: string) {
  const queryKey = routerKeys.pending(wsId, chatId);
  await qc.cancelQueries({ queryKey }, { revert: false, silent: true });
  await qc.invalidateQueries({ queryKey });
}

export function useRouterChatPending(wsId: string, chatId: string, { enabled }: { enabled: boolean }) {
  const qc = useQueryClient();
  const { subscribe, onReconnect } = useWS();
  const on = enabled && Boolean(chatId);
  const query = useQuery({ ...routerChatPendingOptions(wsId, chatId), enabled: on });

  useEffect(() => {
    if (!on) return;
    const unsubs = [
      subscribe("chat:router_pending", (payload) => {
        if (isRouterPendingFor(payload, chatId)) void refreshRouterChatPending(qc, wsId, chatId);
      }),
      onReconnect(() => {
        void refreshRouterChatPending(qc, wsId, chatId);
      }),
    ];
    return () => unsubs.forEach((unsub) => unsub());
  }, [on, wsId, chatId, qc, subscribe, onReconnect]);

  // Keyed on the estimate, so reading the same estimate again sets no new timer.
  const estimatedAt = query.data && query.data.count > 0 ? query.data.estimated_at : null;
  useEffect(() => {
    if (!on || !estimatedAt) return;
    const delay = routerPendingRecheckDelay(query.data, Date.now());
    if (delay === null) return;
    const timer = setTimeout(() => void refreshRouterChatPending(qc, wsId, chatId), delay);
    return () => clearTimeout(timer);
    // query.data is read for the delay only; estimatedAt says when it matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [on, estimatedAt, wsId, chatId, qc]);

  return query;
}

/**
 * Sends the chat's pending batch now. The answer carries what is pending
 * afterwards, which replaces the cached list; callers attach their feedback
 * to the returned promise.
 */
export function useSendRouterChatPending(wsId: string, chatId: string) {
  const qc = useQueryClient();
  return useMutation<RouterChatPendingSendResult, Error, void>({
    mutationFn: () => sendRouterChatPending(wsId, chatId),
    onSuccess: (res) => {
      qc.setQueryData(routerKeys.pending(wsId, chatId), res.pending);
    },
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: routerKeys.pending(wsId, chatId) });
    },
  });
}
