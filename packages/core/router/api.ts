// Added by the mouse9527/multica fork: Router page settings (M-105), the
// chat list's Router marker (M-108), issue coverage and overlaps (M-194), and
// the Super Agent chat's working panel (M-356).
// Modified for the mouse9527/multica fork: the chat list's working indicator (M-363), and a chat's pending events (M-659).
//
// Router endpoints (`/api/router/*`, see docs/router.md). They answer 404
// while `router_v1` is off; the UI only calls them when `router_chat` is on.

import { api, ApiError, parseWithFallback } from "../api";
import { emptyRouterChatPending } from "./pending-helpers";
import {
  RouterChatPendingSchema,
  RouterChatPendingSendSchema,
  RouterChatScopeIssuesSchema,
  RouterChatSummaryListSchema,
  RouterChatWorkingSchema,
  RouterChatsWorkingSchema,
  RouterCoveringListSchema,
  RouterDispatchListSchema,
  RouterOverlapRefusalSchema,
  RouterSubscriptionChangeListSchema,
  RouterSubscriptionListSchema,
  RouterSubscriptionSchema,
} from "./schemas";
import type {
  RouterChatPending,
  RouterChatPendingSendResult,
  RouterChatSummary,
  RouterChatWorking,
  RouterCovering,
  RouterDispatch,
  RouterOverlap,
  RouterScopeInput,
  RouterSettingsInput,
  RouterSubscription,
  RouterSubscriptionChange,
  RouterWorkingIssue,
} from "./types";

function scoped(wsId: string, init: RequestInit = {}): RequestInit {
  return { ...init, headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId } };
}

/** A write's body must be a subscription; anything else fails the mutation. */
function parseWrite(raw: unknown, endpoint: string): RouterSubscription {
  const parsed = RouterSubscriptionSchema.safeParse(raw);
  if (!parsed.success) throw new Error(`${endpoint}: unexpected response`);
  return parsed.data;
}

export async function listRouterSubscriptions(wsId: string): Promise<RouterSubscription[]> {
  const raw = await api.request("/api/router/subscriptions", scoped(wsId));
  return parseWithFallback(raw, RouterSubscriptionListSchema, { subscriptions: [] as RouterSubscription[] }, {
    endpoint: "GET /api/router/subscriptions",
  }).subscriptions;
}

/** The Routers among the member's own chats, with scope names; needs router_chat. */
export async function listRouterChats(wsId: string): Promise<RouterChatSummary[]> {
  const raw = await api.request("/api/router/chats", scoped(wsId));
  return parseWithFallback(raw, RouterChatSummaryListSchema, { chats: [] as RouterChatSummary[] }, {
    endpoint: "GET /api/router/chats",
  }).chats;
}

export async function listRouterDispatches(
  wsId: string,
  { subscriptionId, limit = 200 }: { subscriptionId?: string; limit?: number } = {},
): Promise<RouterDispatch[]> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (subscriptionId) params.set("subscription_id", subscriptionId);
  const raw = await api.request(`/api/router/dispatches?${params}`, scoped(wsId));
  return parseWithFallback(raw, RouterDispatchListSchema, { dispatches: [] as RouterDispatch[] }, {
    endpoint: "GET /api/router/dispatches",
  }).dispatches;
}

export async function listRouterSubscriptionChanges(
  wsId: string,
  subscriptionId: string,
): Promise<RouterSubscriptionChange[]> {
  const raw = await api.request(
    `/api/router/subscriptions/${encodeURIComponent(subscriptionId)}/changes`,
    scoped(wsId),
  );
  return parseWithFallback(raw, RouterSubscriptionChangeListSchema, { changes: [] as RouterSubscriptionChange[] }, {
    endpoint: "GET /api/router/subscriptions/:id/changes",
  }).changes;
}

/** The subscriptions whose scope contains an issue, the ones delivering its events first. */
export async function listRouterIssueCovering(wsId: string, issueId: string): Promise<RouterCovering[]> {
  const raw = await api.request(`/api/router/issues/${encodeURIComponent(issueId)}/covering`, scoped(wsId));
  return parseWithFallback(raw, RouterCoveringListSchema, { covering: [] as RouterCovering[] }, {
    endpoint: "GET /api/router/issues/:id/covering",
  }).covering;
}

/** The issues of a Super Agent chat's scopes an agent is working on; needs router_chat_working. */
export async function listRouterChatWorking(wsId: string, chatId: string): Promise<RouterWorkingIssue[]> {
  const raw = await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/working`, scoped(wsId));
  return parseWithFallback(raw, RouterChatWorkingSchema, { issues: [] as RouterWorkingIssue[] }, {
    endpoint: "GET /api/router/chats/:id/working",
  }).issues;
}

/** The ids of every issue in a Super Agent chat's scopes; needs router_chat_working. */
export async function listRouterChatScopeIssues(wsId: string, chatId: string): Promise<string[]> {
  const raw = await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/scope-issues`, scoped(wsId));
  return parseWithFallback(raw, RouterChatScopeIssuesSchema, { issue_ids: [] as string[] }, {
    endpoint: "GET /api/router/chats/:id/scope-issues",
  }).issue_ids;
}

/** listRouterChatWorking for every Super Agent chat of the member, in one request; chats with nothing being worked on are left out. */
export async function listRouterChatsWorking(wsId: string): Promise<RouterChatWorking[]> {
  const raw = await api.request("/api/router/chats/working", scoped(wsId));
  return parseWithFallback(raw, RouterChatsWorkingSchema, { chats: [] as RouterChatWorking[] }, {
    endpoint: "GET /api/router/chats/working",
  }).chats;
}

/** The ids of every issue in the scopes of any of the member's Super Agent chats, once each. */
export async function listRouterChatsScopeIssues(wsId: string): Promise<string[]> {
  const raw = await api.request("/api/router/chats/scope-issues", scoped(wsId));
  return parseWithFallback(raw, RouterChatScopeIssuesSchema, { issue_ids: [] as string[] }, {
    endpoint: "GET /api/router/chats/scope-issues",
  }).issue_ids;
}

/** A subscribe refused because other agents already receive events from the scope. */
export class RouterScopeOverlapError extends Error {
  constructor(readonly overlaps: RouterOverlap[]) {
    super("other Super Agents already receive events from this scope");
    this.name = "RouterScopeOverlapError";
  }
}

export async function createRouterSubscription(
  wsId: string,
  input: RouterScopeInput &
    RouterSettingsInput & {
      agent_id: string;
      anchor_chat_session_id: string;
      anchor_issue_id?: string;
      allow_overlap?: boolean;
    },
): Promise<RouterSubscription> {
  let raw: unknown;
  try {
    raw = await api.request(
      "/api/router/subscriptions",
      scoped(wsId, { method: "POST", body: JSON.stringify(input) }),
    );
  } catch (error) {
    if (error instanceof ApiError && error.status === 409) {
      const refusal = RouterOverlapRefusalSchema.safeParse(error.body);
      if (refusal.success) throw new RouterScopeOverlapError(refusal.data.overlaps);
    }
    throw error;
  }
  return parseWrite(raw, "POST /api/router/subscriptions");
}

export async function updateRouterSubscription(
  wsId: string,
  id: string,
  patch: Partial<RouterSettingsInput> & { anchor_chat_session_id?: string },
): Promise<RouterSubscription> {
  const raw = await api.request(
    `/api/router/subscriptions/${encodeURIComponent(id)}`,
    scoped(wsId, { method: "PATCH", body: JSON.stringify(patch) }),
  );
  return parseWrite(raw, "PATCH /api/router/subscriptions/:id");
}

export async function setRouterSubscriptionPaused(
  wsId: string,
  id: string,
  paused: boolean,
): Promise<RouterSubscription> {
  const action = paused ? "pause" : "resume";
  const raw = await api.request(
    `/api/router/subscriptions/${encodeURIComponent(id)}/${action}`,
    scoped(wsId, { method: "POST" }),
  );
  return parseWrite(raw, `POST /api/router/subscriptions/:id/${action}`);
}

export async function deleteRouterSubscription(wsId: string, id: string): Promise<void> {
  await api.request(
    `/api/router/subscriptions/${encodeURIComponent(id)}`,
    scoped(wsId, { method: "DELETE" }),
  );
}


/** What a Super Agent chat will be sent in its next batch, and when; needs router_chat. */
export async function getRouterChatPending(wsId: string, chatId: string): Promise<RouterChatPending> {
  const raw = await api.request(`/api/router/chats/${encodeURIComponent(chatId)}/pending`, scoped(wsId));
  return parseWithFallback(raw, RouterChatPendingSchema, emptyRouterChatPending(chatId), {
    endpoint: "GET /api/router/chats/:id/pending",
  });
}

/** Sends a Super Agent chat's pending batch now, as an ordinary batch. */
export async function sendRouterChatPending(wsId: string, chatId: string): Promise<RouterChatPendingSendResult> {
  const raw = await api.request(
    `/api/router/chats/${encodeURIComponent(chatId)}/pending/send`,
    scoped(wsId, { method: "POST" }),
  );
  const parsed = RouterChatPendingSendSchema.safeParse(raw);
  if (!parsed.success) throw new Error("POST /api/router/chats/:id/pending/send: unexpected response");
  return parsed.data;
}
