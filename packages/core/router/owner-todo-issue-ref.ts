// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue, in whichever of the owner's workspaces it lives (M-764).
//
// A card's text names issues by key (B-406, M-700). The key's prefix says
// which workspace it belongs to; the bar's chat may live in another one. So a
// key is looked up in every workspace of the owner's whose issue prefix it
// carries, with the same exact point read the comment autolink uses
// (GET /api/issues/<key>), scoped to that workspace.
//
// Prefixes are not unique across workspaces, and the key carries nothing else
// to tell them apart. So a key opens an issue only once every such workspace
// has answered and exactly one has it; until then, or when two or more do, it
// stays text. A key no such workspace has, or one the owner may not see,
// stays text too.

import { queryOptions, useQueries, useQuery } from "@tanstack/react-query";
import { z } from "zod";
import { api, ApiError } from "../api";
import { workspaceListOptions } from "../workspace/queries";
import type { Workspace } from "../types";

/** An issue a key on the bar opens: its id and key, and the slug of its workspace. */
export type OwnerTodoIssueRef = { id: string; identifier: string; slug: string };

const IssueRefSchema = z.object({ id: z.string().min(1), identifier: z.string().min(1) });

/** The workspaces a key may belong to: those whose issue prefix it carries (case-insensitively). */
export function ownerTodoIssueWorkspaces<W extends Pick<Workspace, "issue_prefix">>(
  identifier: string,
  workspaces: readonly W[],
): W[] {
  const dash = identifier.lastIndexOf("-");
  if (dash <= 0) return [];
  const prefix = identifier.slice(0, dash).toUpperCase();
  return workspaces.filter((w) => (w.issue_prefix ?? "").toUpperCase() === prefix);
}

/**
 * The issue a key opens, from each candidate workspace's answer (undefined:
 * not answered yet): the one issue found once all have answered, else null.
 */
export function pickOwnerTodoIssueRef(
  answers: readonly (OwnerTodoIssueRef | null | undefined)[],
): OwnerTodoIssueRef | null {
  if (answers.some((a) => a === undefined)) return null;
  const found = answers.filter((a): a is OwnerTodoIssueRef => a != null);
  return found.length === 1 ? (found[0] ?? null) : null;
}

/**
 * The issue a key names in one workspace, or null when that workspace has no
 * such issue or the owner may not see it. Other failures propagate, so the
 * query retries instead of remembering a miss.
 */
export async function getOwnerTodoIssueRef(
  workspace: Pick<Workspace, "id" | "slug">,
  identifier: string,
): Promise<OwnerTodoIssueRef | null> {
  try {
    const raw = await api.request(`/api/issues/${encodeURIComponent(identifier)}`, {
      headers: { "X-Workspace-Slug": "", "X-Workspace-ID": workspace.id },
    });
    const parsed = IssueRefSchema.safeParse(raw);
    return parsed.success ? { ...parsed.data, slug: workspace.slug } : null;
  } catch (e) {
    if (e instanceof ApiError && (e.status === 404 || e.status === 403)) return null;
    throw e;
  }
}

export function ownerTodoIssueRefOptions(workspace: Pick<Workspace, "id" | "slug">, identifier: string) {
  return queryOptions({
    queryKey: ["router", workspace.id, "owner-todo-issue", identifier] as const,
    queryFn: () => getOwnerTodoIssueRef(workspace, identifier),
    // A key names the same issue for good; many cards and renders share one read.
    staleTime: 5 * 60_000,
  });
}

/** The issue a key on the bar opens, or null while unknown, when there is none, or when it is ambiguous. */
export function useOwnerTodoIssueRef(identifier: string): OwnerTodoIssueRef | null {
  const { data: workspaces } = useQuery(workspaceListOptions());
  const candidates = ownerTodoIssueWorkspaces(identifier, workspaces ?? []);
  const results = useQueries({
    queries: candidates.map((w) => ownerTodoIssueRefOptions(w, identifier)),
  });
  return pickOwnerTodoIssueRef(results.map((r) => r.data));
}
