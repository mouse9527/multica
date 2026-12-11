// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription (M-802).
//
// An exclusion takes an issue and its sub-issues out of one subscription's
// scope (`/api/router/subscriptions/:id/exclusions`). The Super Agent
// settings add one by issue key to each of the chat's subscriptions that
// covers the issue, list them, and take them back.

import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import { z } from "zod";
import { api, parseWithFallback } from "../api";
import { useWorkspaceId } from "../hooks";
import { routerKeys } from "./queries";
import { RouterCoveringListSchema } from "./schemas";

function scoped(wsId: string, init: RequestInit = {}): RequestInit {
  return { ...init, headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId } };
}

export const RouterExclusionSchema = z.object({
  subscription_id: z.string(),
  issue_id: z.string(),
  /** The tree root's key; empty when the reader cannot see it or it is gone. */
  identifier: z.string().default(""),
  title: z.string().default(""),
  reason: z.string().default(""),
  created_by_type: z.string().default(""),
  created_by_id: z.string().nullable().optional().transform((v) => v ?? null),
  created_at: z.string().default(""),
});

export type RouterExclusion = z.infer<typeof RouterExclusionSchema>;

const RouterExclusionListSchema = z.object({
  exclusions: z
    .array(RouterExclusionSchema)
    .nullable()
    .transform((v) => v ?? []),
});

export async function listRouterExclusions(wsId: string, subscriptionId: string): Promise<RouterExclusion[]> {
  const raw = await api.request(
    `/api/router/subscriptions/${encodeURIComponent(subscriptionId)}/exclusions`,
    scoped(wsId),
  );
  return parseWithFallback(raw, RouterExclusionListSchema, { exclusions: [] as RouterExclusion[] }, {
    endpoint: "GET /api/router/subscriptions/:id/exclusions",
  }).exclusions;
}

export function routerExclusionsOptions(wsId: string, subscriptionId: string) {
  return queryOptions({
    queryKey: [...routerKeys.all(wsId), "exclusions", subscriptionId] as const,
    queryFn: () => listRouterExclusions(wsId, subscriptionId),
    staleTime: 0,
  });
}

/** No subscription of the chat covers the issue, or each already excludes it. */
export class RouterExcludeNotInScopeError extends Error {
  constructor(readonly issue: string) {
    super(`${issue} is not in this Super Agent's scope`);
    this.name = "RouterExcludeNotInScopeError";
  }
}

/**
 * Excludes the tree rooted at `issue` (a key or id) from each of
 * `subscriptionIds` whose scope holds it and does not exclude it already.
 * Returns the subscriptions it was excluded from.
 */
export async function excludeRouterIssue(
  wsId: string,
  input: { subscriptionIds: string[]; issue: string; reason?: string },
): Promise<string[]> {
  const issue = input.issue.trim();
  const raw = await api.request(`/api/router/issues/${encodeURIComponent(issue)}/covering`, scoped(wsId));
  const parsed = RouterCoveringListSchema.safeParse(raw);
  if (!parsed.success || !parsed.data.issue_id) throw new Error("GET /api/router/issues/:id/covering: unexpected response");
  const issueId = parsed.data.issue_id;
  const targets = parsed.data.covering
    .filter((c) => input.subscriptionIds.includes(c.subscription_id) && !c.excluded_issue_id)
    .map((c) => c.subscription_id);
  if (targets.length === 0) throw new RouterExcludeNotInScopeError(issue);
  for (const id of targets) {
    await api.request(
      `/api/router/subscriptions/${encodeURIComponent(id)}/exclusions`,
      scoped(wsId, { method: "POST", body: JSON.stringify({ issue: issueId, reason: input.reason ?? "" }) }),
    );
  }
  return targets;
}

/** Takes an excluded tree back into the subscription's scope. */
export async function removeRouterExclusion(wsId: string, input: { subscriptionId: string; issueId: string }): Promise<void> {
  await api.request(
    `/api/router/subscriptions/${encodeURIComponent(input.subscriptionId)}/exclusions/${encodeURIComponent(input.issueId)}`,
    scoped(wsId, { method: "DELETE" }),
  );
}

function useExclusionMutation<TInput, TResult>(fn: (wsId: string, input: TInput) => Promise<TResult>) {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: (input: TInput) => fn(wsId, input),
    onSettled: () => qc.invalidateQueries({ queryKey: routerKeys.all(wsId) }),
  });
}

export function useExcludeRouterIssue() {
  return useExclusionMutation(excludeRouterIssue);
}

export function useRemoveRouterExclusion() {
  return useExclusionMutation(removeRouterExclusion);
}
