/**
 * Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
 *
 * Mirror of `packages/core/router/pending.ts`. The list is read once per
 * chat and then follows the WebSocket: `chat:router_pending` (sent only to
 * the chat's creator) and a reconnect read it again. It never polls; the one
 * timer re-reads once after the estimated send time, in case the
 * announcement of that send was lost. A chat that is not a Super Agent chat
 * reads as nothing pending, as does a server without Super Agent chats
 * (404), so the bar stays hidden.
 */
import { useEffect } from "react";
import {
  type QueryClient,
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type { RouterChatPendingSendResult } from "@multica/core/router";
import { isRouterPendingFor, routerPendingRecheckDelay } from "@multica/core/router/pending-helpers";
import { api } from "@/data/api";
import { useWSSubscriptions } from "@/lib/use-ws-subscriptions";

export const routerPendingKeys = {
  chat: (sessionId: string) => ["router-pending", sessionId] as const,
};

export const routerChatPendingOptions = (sessionId: string | null) =>
  queryOptions({
    queryKey: routerPendingKeys.chat(sessionId ?? ""),
    queryFn: ({ signal }) => api.getRouterChatPending(sessionId!, { signal }),
    enabled: !!sessionId,
    staleTime: Infinity,
    refetchOnMount: "always",
  });

/**
 * Reads the chat's pending events again. Invalidation alone reuses a first
 * read still in flight, which may have started before the change it is told
 * about: cancel that read first, so the list read afterwards has the change.
 */
export async function refreshRouterChatPending(qc: QueryClient, sessionId: string) {
  const queryKey = routerPendingKeys.chat(sessionId);
  await qc.cancelQueries({ queryKey }, { revert: false, silent: true });
  await qc.invalidateQueries({ queryKey });
}

export function useRouterChatPending(sessionId: string | null) {
  const qc = useQueryClient();
  const query = useQuery(routerChatPendingOptions(sessionId));

  useWSSubscriptions(
    (ws) => {
      if (!sessionId) return;
      return [
        ws.on("chat:router_pending", (payload) => {
          if (isRouterPendingFor(payload, sessionId)) void refreshRouterChatPending(qc, sessionId);
        }),
        ws.onReconnect(() => {
          void refreshRouterChatPending(qc, sessionId);
        }),
      ];
    },
    [sessionId, qc],
  );

  // Keyed on the estimate, so reading the same estimate again sets no new timer.
  const estimatedAt = query.data && query.data.count > 0 ? query.data.estimated_at : null;
  useEffect(() => {
    if (!sessionId || !estimatedAt) return;
    const delay = routerPendingRecheckDelay(query.data, Date.now());
    if (delay === null) return;
    const timer = setTimeout(() => void refreshRouterChatPending(qc, sessionId), delay);
    return () => clearTimeout(timer);
    // query.data is read for the delay only; estimatedAt says when it matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionId, estimatedAt, qc]);

  return query;
}

/** Sends the chat's pending batch now; the answer replaces the cached list. */
export function useSendRouterChatPending(sessionId: string | null) {
  const qc = useQueryClient();
  return useMutation<RouterChatPendingSendResult, Error, void>({
    mutationFn: () => api.sendRouterChatPending(sessionId!),
    onSuccess: (res) => {
      if (sessionId) qc.setQueryData(routerPendingKeys.chat(sessionId), res.pending);
    },
    onSettled: () => {
      if (sessionId) void qc.invalidateQueries({ queryKey: routerPendingKeys.chat(sessionId) });
    },
  });
}
