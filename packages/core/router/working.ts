// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).
// Modified for the mouse9527/multica fork: the chat list's working indicator (M-363, M-366).
//
// The panel lists the issues of a chat's scopes that an agent is working on.
// It reads the list once and then follows the workspace WebSocket: run events
// on an issue of the scopes read the list again, a run ending or an issue
// changing patches it in place, and a reconnect reads everything again to
// recover events missed while the socket was down. It never polls. The chat
// list follows all the member's Super Agent chats the same way, with one read
// for all of them (useRouterChatsWorking).

import { useCallback, useEffect, useMemo, useRef } from "react";
import { useQuery, useQueryClient, type QueryKey } from "@tanstack/react-query";
import { useWS } from "../realtime/provider";
import type { WSEventType } from "../types";
import {
  routerChatScopeIssuesOptions,
  routerChatWorkingOptions,
  routerChatsScopeIssuesOptions,
  routerChatsWorkingOptions,
  routerKeys,
} from "./queries";
import type { RouterChatWorking, RouterWorkingIssue } from "./types";

/** The events the panel follows. */
export const ROUTER_WORKING_EVENTS = [
  "task:dispatch",
  "task:running",
  "task:waiting_local_directory",
  "task:completed",
  "task:failed",
  "task:cancelled",
  "issue:created",
  "issue:updated",
  "issue:deleted",
] as const satisfies readonly WSEventType[];

export type RouterWorkingEvent = (typeof ROUTER_WORKING_EVENTS)[number];

/**
 * Run events arriving together (a claim followed by its start) are answered
 * with one read, this long after the first.
 */
export const ROUTER_WORKING_COALESCE_MS = 150;

/** What the panel knows when an event arrives. */
export interface RouterWorkingContext {
  /** Every issue of the chat's scopes, as last read. */
  scopeIssueIds: ReadonlySet<string>;
  /** The projects among the chat's scopes, so a new issue in one is noticed. */
  projectIds: ReadonlySet<string>;
  /** The issues the panel lists now. */
  workingIssueIds: ReadonlySet<string>;
  /** Whether scopeIssueIds has been read; until then any issue may be in the scopes. */
  scopeLoaded: boolean;
}

export type RouterWorkingAction =
  | { kind: "ignore" }
  /** A run started in the scopes: read the list for its agent and start time. */
  | { kind: "refetch" }
  /** The scopes may have gained or lost issues: read them, then the list. */
  | { kind: "refetch-scope" }
  /** A run left the working states. A no-op on the list when it is not listed. */
  | { kind: "remove-run"; taskId: string }
  | { kind: "remove-issue"; issueId: string }
  /** An issue changed; a no-op on the list when it is not listed. */
  | { kind: "patch-issue"; issueId: string; patch: Partial<Pick<RouterWorkingIssue, "identifier" | "title" | "status">> };

const IGNORE: RouterWorkingAction = { kind: "ignore" };

function str(v: unknown): string {
  return typeof v === "string" ? v : "";
}

function record(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" ? (v as Record<string, unknown>) : {};
}

/** Decides how one WebSocket event changes the panel. Events outside the chat's scopes are ignored. */
export function routerWorkingAction(
  type: RouterWorkingEvent,
  payload: unknown,
  ctx: RouterWorkingContext,
): RouterWorkingAction {
  const p = record(payload);
  switch (type) {
    case "task:dispatch":
    case "task:running": {
      const issueId = str(p.issue_id);
      return issueId && ctx.scopeIssueIds.has(issueId) ? { kind: "refetch" } : IGNORE;
    }
    case "task:waiting_local_directory":
    case "task:completed":
    case "task:failed":
    case "task:cancelled": {
      // Also for an issue of the scopes that is not listed yet: a read in
      // flight may be about to list the run (see useRouterChatWorking).
      const issueId = str(p.issue_id);
      const taskId = str(p.task_id);
      const concerns =
        ctx.workingIssueIds.has(issueId) || (issueId !== "" && (!ctx.scopeLoaded || ctx.scopeIssueIds.has(issueId)));
      return taskId && concerns ? { kind: "remove-run", taskId } : IGNORE;
    }
    case "issue:created": {
      const issue = record(p.issue);
      const parent = str(issue.parent_issue_id);
      const project = str(issue.project_id);
      return (parent && ctx.scopeIssueIds.has(parent)) || (project && ctx.projectIds.has(project))
        ? { kind: "refetch-scope" }
        : IGNORE;
    }
    case "issue:updated": {
      const issue = record(p.issue);
      const issueId = str(issue.id);
      if (!issueId) return IGNORE;
      if (p.parent_changed === true || p.project_changed === true) {
        const parent = str(issue.parent_issue_id);
        const project = str(issue.project_id);
        const touches =
          ctx.scopeIssueIds.has(issueId) ||
          (parent && ctx.scopeIssueIds.has(parent)) ||
          (project && ctx.projectIds.has(project));
        if (touches) return { kind: "refetch-scope" };
      }
      // An issue of the scopes not listed yet is patched too (a no-op on the
      // list), so a read in flight cannot bring back its old column.
      if (!ctx.workingIssueIds.has(issueId) && !ctx.scopeIssueIds.has(issueId)) return IGNORE;
      const patch: Extract<RouterWorkingAction, { kind: "patch-issue" }>["patch"] = {};
      for (const key of ["identifier", "title", "status"] as const) {
        if (typeof issue[key] === "string") patch[key] = issue[key] as string;
      }
      return { kind: "patch-issue", issueId, patch };
    }
    case "issue:deleted": {
      const issueId = str(p.issue_id);
      return ctx.workingIssueIds.has(issueId) || ctx.scopeIssueIds.has(issueId)
        ? { kind: "remove-issue", issueId }
        : IGNORE;
    }
  }
}

/**
 * Applies a local action to the list; an issue whose last run ended leaves it.
 * What the action does not change keeps its reference, and a list the action
 * does not change at all is returned as it is, so rows reading it do not
 * render again.
 */
export function applyRouterWorkingAction(
  issues: RouterWorkingIssue[],
  action: RouterWorkingAction,
): RouterWorkingIssue[] {
  let changed = false;
  let next: RouterWorkingIssue[];
  switch (action.kind) {
    case "remove-run":
      next = issues.flatMap((issue) => {
        if (!issue.runs.some((r) => r.task_id === action.taskId)) return [issue];
        changed = true;
        const runs = issue.runs.filter((r) => r.task_id !== action.taskId);
        return runs.length > 0 ? [{ ...issue, runs }] : [];
      });
      break;
    case "remove-issue":
      next = issues.filter((issue) => issue.issue_id !== action.issueId);
      changed = next.length !== issues.length;
      break;
    case "patch-issue":
      next = issues.map((issue) => {
        if (issue.issue_id !== action.issueId) return issue;
        const keys = Object.keys(action.patch) as (keyof typeof action.patch)[];
        if (keys.every((key) => issue[key] === action.patch[key])) return issue;
        changed = true;
        return { ...issue, ...action.patch };
      });
      break;
    default:
      return issues;
  }
  return changed ? next : issues;
}

/**
 * Applies a local action to every chat's list; a chat left with nothing being
 * worked on leaves it. A chat the action does not change keeps its reference,
 * and so does the whole list when no chat changes.
 */
export function applyRouterChatsWorkingAction(
  chats: RouterChatWorking[],
  action: RouterWorkingAction,
): RouterChatWorking[] {
  let changed = false;
  const next = chats.flatMap((chat) => {
    const issues = applyRouterWorkingAction(chat.issues, action);
    if (issues === chat.issues) return [chat];
    changed = true;
    return issues.length > 0 ? [{ ...chat, issues }] : [];
  });
  return changed ? next : chats;
}

/**
 * Follows the WebSocket for a working list cached under workingKey, the
 * issue ids of its scopes being cached under scopeKey: run events on an
 * issue of the scopes read the list again, local actions patch it through
 * apply, and a reconnect reads both again.
 */
function useFollowRouterWorking<T>({
  enabled,
  workingKey,
  scopeKey,
  scopeData,
  ctx,
  apply,
}: {
  enabled: boolean;
  workingKey: QueryKey;
  scopeKey: QueryKey;
  scopeData: string[] | undefined;
  ctx: RouterWorkingContext;
  apply: (old: T, action: RouterWorkingAction) => T;
}) {
  const qc = useQueryClient();
  const { subscribe, onReconnect } = useWS();
  const ctxRef = useRef(ctx);
  const applyRef = useRef(apply);
  useEffect(() => {
    ctxRef.current = ctx;
    applyRef.current = apply;
  }, [ctx, apply]);

  // The keys are rebuilt every render; their content is what matters.
  const keys = JSON.stringify([workingKey, scopeKey]);
  useEffect(() => {
    if (!enabled) return;
    const [workingQueryKey, scopeQueryKey] = JSON.parse(keys) as [QueryKey, QueryKey];
    let workingTimer: ReturnType<typeof setTimeout> | undefined;
    let scopeTimer: ReturnType<typeof setTimeout> | undefined;
    const refetchWorking = () => {
      if (workingTimer) return;
      workingTimer = setTimeout(() => {
        workingTimer = undefined;
        void qc.invalidateQueries({ queryKey: workingQueryKey });
      }, ROUTER_WORKING_COALESCE_MS);
    };
    const refetchScope = () => {
      if (scopeTimer) return;
      scopeTimer = setTimeout(() => {
        scopeTimer = undefined;
        void qc.invalidateQueries({ queryKey: scopeQueryKey });
      }, ROUTER_WORKING_COALESCE_MS);
    };
    const unsubs = ROUTER_WORKING_EVENTS.map((type) =>
      subscribe(type, (payload) => {
        const action = routerWorkingAction(type, payload, ctxRef.current);
        switch (action.kind) {
          case "ignore":
            return;
          case "refetch":
            refetchWorking();
            return;
          case "refetch-scope":
            refetchScope();
            return;
          default: {
            // A read in flight may have been answered before this event and
            // would put the old state back when it lands: drop it, patch
            // what is cached, and read again.
            const inFlight = qc.isFetching({ queryKey: workingQueryKey }) > 0;
            const patch = () =>
              qc.setQueryData<T>(workingQueryKey, (old) => (old ? applyRef.current(old, action) : old));
            if (!inFlight) {
              patch();
              return;
            }
            void qc.cancelQueries({ queryKey: workingQueryKey }).then(() => {
              patch();
              void qc.invalidateQueries({ queryKey: workingQueryKey });
            });
          }
        }
      }),
    );
    unsubs.push(
      onReconnect(() => {
        void qc.invalidateQueries({ queryKey: scopeQueryKey });
        void qc.invalidateQueries({ queryKey: workingQueryKey });
      }),
    );
    return () => {
      unsubs.forEach((unsub) => unsub());
      clearTimeout(workingTimer);
      clearTimeout(scopeTimer);
    };
  }, [enabled, keys, qc, subscribe, onReconnect]);

  // The scopes changed (an issue joined or left them): a run may have
  // started on a newly joined issue before its id was known here.
  const seenScope = useRef<string[] | undefined>(undefined);
  useEffect(() => {
    const prev = seenScope.current;
    seenScope.current = scopeData;
    if (prev && scopeData && prev !== scopeData) {
      const [workingQueryKey] = JSON.parse(keys) as [QueryKey];
      void qc.invalidateQueries({ queryKey: workingQueryKey });
    }
  }, [scopeData, qc, keys]);
}

function useWorkingContext(
  scopeData: string[] | undefined,
  workingIssueIds: readonly string[],
  projectIds: readonly string[],
): RouterWorkingContext {
  const projectKey = projectIds.join(",");
  const workingKey = workingIssueIds.join(",");
  return useMemo<RouterWorkingContext>(
    () => ({
      scopeIssueIds: new Set(scopeData ?? []),
      projectIds: new Set(projectKey ? projectKey.split(",") : []),
      workingIssueIds: new Set(workingKey ? workingKey.split(",") : []),
      scopeLoaded: scopeData !== undefined,
    }),
    [scopeData, workingKey, projectKey],
  );
}

/**
 * The issues of a Super Agent chat's scopes an agent is working on, kept
 * current by the WebSocket. `projectIds` are the chat's project scopes.
 */
export function useRouterChatWorking(
  wsId: string,
  chatId: string,
  { enabled, projectIds }: { enabled: boolean; projectIds: readonly string[] },
) {
  const on = enabled && Boolean(chatId);
  const working = useQuery({ ...routerChatWorkingOptions(wsId, chatId), enabled: on });
  const scope = useQuery({ ...routerChatScopeIssuesOptions(wsId, chatId), enabled: on });
  const workingIssueIds = useMemo(() => (working.data ?? []).map((i) => i.issue_id), [working.data]);
  const ctx = useWorkingContext(scope.data, workingIssueIds, projectIds);
  useFollowRouterWorking<RouterWorkingIssue[]>({
    enabled: on,
    workingKey: routerKeys.working(wsId, chatId),
    scopeKey: routerKeys.scopeIssues(wsId, chatId),
    scopeData: scope.data,
    ctx,
    apply: applyRouterWorkingAction,
  });
  return { issues: working.data ?? [], isLoading: working.isLoading, isFetching: working.isFetching };
}

/**
 * The working lists of all the member's Super Agent chats, in one read, kept
 * current by the WebSocket as useRouterChatWorking keeps one chat's. Mount it
 * once per list; rows read their chat with useRouterChatWorkingInList.
 * `projectIds` are the project scopes of all those chats.
 */
export function useRouterChatsWorking(
  wsId: string,
  { enabled, projectIds }: { enabled: boolean; projectIds: readonly string[] },
) {
  const working = useQuery({ ...routerChatsWorkingOptions(wsId), enabled });
  const scope = useQuery({ ...routerChatsScopeIssuesOptions(wsId), enabled });
  const workingIssueIds = useMemo(
    () => (working.data ?? []).flatMap((c) => c.issues.map((i) => i.issue_id)),
    [working.data],
  );
  const ctx = useWorkingContext(scope.data, workingIssueIds, projectIds);
  useFollowRouterWorking<RouterChatWorking[]>({
    enabled,
    workingKey: routerKeys.chatsWorking(wsId),
    scopeKey: routerKeys.chatsScopeIssues(wsId),
    scopeData: scope.data,
    ctx,
    apply: applyRouterChatsWorkingAction,
  });
}

const NO_ISSUES: RouterWorkingIssue[] = [];

/**
 * One chat's issues being worked on, as useRouterChatsWorking keeps them.
 * It only reads the cache: nothing is fetched for a row, so a long list makes
 * one request however many Super Agent chats it shows.
 */
export function useRouterChatWorkingInList(wsId: string, chatId: string): RouterWorkingIssue[] {
  // Stable while the chat is, so the cache is not searched again on every
  // render of the row.
  const select = useCallback(
    (chats: RouterChatWorking[]) => chats.find((c) => c.chat_session_id === chatId)?.issues,
    [chatId],
  );
  const { data } = useQuery({ ...routerChatsWorkingOptions(wsId), enabled: false, select });
  return data ?? NO_ISSUES;
}

const isRead = () => true;

/**
 * Whether useRouterChatsWorking has read the list yet. Rows use it to show
 * the first read's state as it is and animate only what changes after it.
 * It only reads the cache.
 */
export function useRouterChatsWorkingRead(wsId: string): boolean {
  const { data } = useQuery({ ...routerChatsWorkingOptions(wsId), enabled: false, select: isRead });
  return data === true;
}
