// Added by the mouse9527/multica fork: Router page settings (M-105), the
// chat list's Router marker (M-108), live Super Agent settings (M-147),
// issue coverage (M-194), and the Super Agent chat's working panel (M-356).
// Modified for the mouse9527/multica fork: the chat list's working indicator (M-363), and a chat's pending events (M-659).

import { queryOptions, useQueries } from "@tanstack/react-query";
import {
  getRouterChatPending,
  listRouterChatScopeIssues,
  listRouterChatWorking,
  listRouterChatsScopeIssues,
  listRouterChatsWorking,
  listRouterChats,
  listRouterDispatches,
  listRouterIssueCovering,
  listRouterSubscriptionChanges,
  listRouterSubscriptions,
} from "./api";
import { latestDispatch } from "./group";
import type { RouterDispatch, RouterSubscription } from "./types";

/**
 * Subscription writes through the API announce themselves
 * (router:subscription_changed, handled by the realtime sync), but dispatch
 * progress and automatic pauses do not, so open views also poll.
 */
export const ROUTER_POLL_MS = 30_000;

export const routerKeys = {
  all: (wsId: string) => ["router", wsId] as const,
  subscriptions: (wsId: string) => [...routerKeys.all(wsId), "subscriptions"] as const,
  chats: (wsId: string) => [...routerKeys.all(wsId), "chats"] as const,
  dispatches: (wsId: string) => [...routerKeys.all(wsId), "dispatches"] as const,
  lastDispatch: (wsId: string, subscriptionId: string) =>
    [...routerKeys.all(wsId), "dispatches", "last", subscriptionId] as const,
  changes: (wsId: string, subscriptionId: string) =>
    [...routerKeys.all(wsId), "changes", subscriptionId] as const,
  covering: (wsId: string, issueId: string) => [...routerKeys.all(wsId), "covering", issueId] as const,
  working: (wsId: string, chatId: string) => [...routerKeys.all(wsId), "working", chatId] as const,
  scopeIssues: (wsId: string, chatId: string) => [...routerKeys.all(wsId), "scope-issues", chatId] as const,
  chatsWorking: (wsId: string) => [...routerKeys.all(wsId), "chats-working"] as const,
  chatsScopeIssues: (wsId: string) => [...routerKeys.all(wsId), "chats-scope-issues"] as const,
  pending: (wsId: string, chatId: string) => [...routerKeys.all(wsId), "pending", chatId] as const,
};

/**
 * Always stale, so a settings view that opens reads the list again rather
 * than the copy an earlier view left in the cache, which may predate a change
 * made while the socket was down.
 */
export function routerSubscriptionsOptions(wsId: string) {
  return queryOptions({
    queryKey: routerKeys.subscriptions(wsId),
    queryFn: () => listRouterSubscriptions(wsId),
    staleTime: 0,
    refetchInterval: ROUTER_POLL_MS,
  });
}

/** The Routers among the member's chats, one request for the whole chat list. */
export function routerChatsOptions(wsId: string) {
  return queryOptions({
    queryKey: routerKeys.chats(wsId),
    queryFn: () => listRouterChats(wsId),
    refetchInterval: ROUTER_POLL_MS,
  });
}

/** A subscription's newest dispatch, read on its own so busy Routers elsewhere cannot crowd it out. */
export function routerLastDispatchOptions(wsId: string, subscriptionId: string) {
  return queryOptions({
    queryKey: routerKeys.lastDispatch(wsId, subscriptionId),
    queryFn: () => listRouterDispatches(wsId, { subscriptionId, limit: 1 }),
    refetchInterval: ROUTER_POLL_MS,
  });
}

/** The newest dispatch among a Router's subscriptions. */
export function useLastRouterDispatch(wsId: string, subs: RouterSubscription[]): RouterDispatch | null {
  const results = useQueries({ queries: subs.map((s) => routerLastDispatchOptions(wsId, s.id)) });
  return latestDispatch(
    results.flatMap((r) => r.data ?? []),
    subs,
  );
}

export function routerChangesOptions(wsId: string, subscriptionId: string) {
  return queryOptions({
    queryKey: routerKeys.changes(wsId, subscriptionId),
    queryFn: () => listRouterSubscriptionChanges(wsId, subscriptionId),
    enabled: Boolean(subscriptionId),
  });
}

/**
 * The Super Agents whose scope contains an issue. Subscription writes
 * invalidate every router query; an issue moving between scopes does not, so
 * it is read again when the issue page opens.
 */
export function routerIssueCoveringOptions(wsId: string, issueId: string) {
  return queryOptions({
    queryKey: routerKeys.covering(wsId, issueId),
    queryFn: () => listRouterIssueCovering(wsId, issueId),
    staleTime: 0,
    enabled: Boolean(issueId),
  });
}

/**
 * The working panel's list. While the panel is mounted, run and issue events
 * keep it current (useRouterChatWorking) and a reconnect reads it again, so
 * it never polls. Nothing listens while it is unmounted, so every mount reads
 * it again rather than trusting the cached copy.
 */
export function routerChatWorkingOptions(wsId: string, chatId: string) {
  return queryOptions({
    queryKey: routerKeys.working(wsId, chatId),
    queryFn: () => listRouterChatWorking(wsId, chatId),
    staleTime: Infinity,
    refetchOnMount: "always",
    enabled: Boolean(chatId),
  });
}

/**
 * The issue ids of the chat's scopes, which pick the run events that concern
 * the panel. Read again on every mount, as the list is.
 */
export function routerChatScopeIssuesOptions(wsId: string, chatId: string) {
  return queryOptions({
    queryKey: routerKeys.scopeIssues(wsId, chatId),
    queryFn: () => listRouterChatScopeIssues(wsId, chatId),
    staleTime: Infinity,
    refetchOnMount: "always",
    enabled: Boolean(chatId),
  });
}

/**
 * The working panels of all the member's Super Agent chats, for the chat
 * list. Kept current as the panel's list is (useRouterChatsWorking), so it
 * never polls, and read again on every mount.
 */
export function routerChatsWorkingOptions(wsId: string) {
  return queryOptions({
    queryKey: routerKeys.chatsWorking(wsId),
    queryFn: () => listRouterChatsWorking(wsId),
    staleTime: Infinity,
    refetchOnMount: "always",
  });
}

/** The issue ids of all the member's Super Agent chats' scopes, read again on every mount. */
export function routerChatsScopeIssuesOptions(wsId: string) {
  return queryOptions({
    queryKey: routerKeys.chatsScopeIssues(wsId),
    queryFn: () => listRouterChatsScopeIssues(wsId),
    staleTime: Infinity,
    refetchOnMount: "always",
  });
}

/**
 * A Super Agent chat's pending events. chat:router_pending and a reconnect
 * read it again (useRouterChatPending), so it never polls; every mount reads
 * it again rather than trusting the cached copy.
 */
export function routerChatPendingOptions(wsId: string, chatId: string) {
  return queryOptions({
    queryKey: routerKeys.pending(wsId, chatId),
    queryFn: () => getRouterChatPending(wsId, chatId),
    staleTime: Infinity,
    refetchOnMount: "always",
    enabled: Boolean(chatId),
  });
}
