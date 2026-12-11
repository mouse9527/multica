// Added by the mouse9527/multica fork: Router page settings (M-105), the
// chat list's Router marker (M-108), and the Super Agent chat's working panel
// (M-356).
// Modified for the mouse9527/multica fork: excluded trees and overlaps in issue coverage (M-802).
//
// A Router is a chat session plus the subscriptions bound to it
// (`anchor_chat_session_id`); its agent is the chat's agent. The server only
// knows subscriptions, so the client groups them by chat.

export type RouterScopeType = "issue_tree" | "project";

export const ROUTER_EVENT_TYPES = [
  "issue_created",
  "status_changed",
  "assignee_changed",
  "comment_created",
  "task_failed",
] as const;

export type RouterEventType = (typeof ROUTER_EVENT_TYPES)[number];

/** Server defaults and limits (server/internal/agentrouter/agentrouter.go). */
export const ROUTER_BATCHING = {
  defaultDebounceSeconds: 10,
  defaultMaxWaitSeconds: 600,
  defaultMaxRunsPerHour: 20,
  minSeconds: 10,
  maxSeconds: 86400,
  maxRunsPerHourLimit: 60,
} as const;

export interface RouterSubscription {
  id: string;
  workspace_id: string;
  agent_id: string;
  owner_user_id: string | null;
  scope_type: string;
  scope_id: string;
  anchor_issue_id: string | null;
  anchor_chat_session_id: string | null;
  event_types: string[];
  /** False: paused by hand, capture stopped. */
  enabled: boolean;
  /** "manual" with enabled false; "rate" or "agent_unavailable" with enabled
   *  true (dispatch stopped, capture goes on). */
  paused_reason: string | null;
  debounce_seconds: number;
  max_wait_seconds: number;
  max_runs_per_hour: number;
  reconciled_through: string | null;
  created_by_type: string;
  created_by_id: string;
  created_at: string;
  event_count: number;
  capture_miss: number;
}

export interface RouterDispatch {
  id: string;
  subscription_id: string;
  agent_id: string;
  anchor_issue_id: string;
  task_id: string;
  task_status: string | null;
  event_count: number;
  outcome: string | null;
  settled_at: string | null;
  created_at: string;
}

export interface RouterSubscriptionChange {
  id: string;
  subscription_id: string;
  action: string;
  actor_type: string;
  detail: Record<string, unknown>;
  created_at: string;
}

export interface RouterSettingsInput {
  event_types: string[];
  debounce_seconds: number;
  max_wait_seconds: number;
  max_runs_per_hour: number;
}

export interface RouterScopeInput {
  scope_type: RouterScopeType;
  /** Issue id (issue_tree) or project id. */
  scope_id: string;
}

/** One Router: a chat and the subscriptions bound to it. */
export interface RouterInstance {
  chat_session_id: string;
  agent_id: string;
  subscriptions: RouterSubscription[];
}

export type RouterStatus =
  | { kind: "running" }
  | { kind: "paused"; reasons: string[] };

/** One scope of a Router as the chat list shows it (`GET /api/router/chats`). */
export interface RouterChatScope {
  subscription_id: string;
  scope_type: string;
  scope_id: string;
  /** Project title or root issue title; empty when not `visible`. */
  name: string;
  /** Root issue identifier of an issue tree; empty for a project. */
  identifier: string;
  /** False when the scope is gone or in a project the member cannot see. */
  visible: boolean;
  /** "manual", "rate" or "agent_unavailable"; null while it runs. */
  paused_reason: string | null;
}

/** A Router among the member's chats, for the chat list and header marker. */
export interface RouterChatSummary {
  chat_session_id: string;
  /** Distinct reasons of its paused scopes; empty while all run. */
  paused_reasons: string[];
  scopes: RouterChatScope[];
}

/**
 * A subscription whose scope contains an issue
 * (`GET /api/router/issues/:id/covering`, M-194). An agent receives an
 * issue's events from its narrowest subscription only; different agents each
 * receive them.
 */
export interface RouterCovering {
  subscription_id: string;
  agent_id: string;
  agent_name: string;
  owner_user_id: string | null;
  scope_type: string;
  scope_id: string;
  /** Project title or tree root identifier; empty when the reader cannot see it. */
  scope_name: string;
  /** Whether the subscription is bound to a chat (a Super Agent). */
  chat_bound: boolean;
  /** The bound chat, named only to the member who started it. */
  chat_session_id: string | null;
  chat_title: string | null;
  enabled: boolean;
  paused_reason: string | null;
  /** Whether this subscription delivers the issue's events to its agent. */
  effective: boolean;
  /** The agent's narrower subscription that delivers them instead. */
  superseded_by: string | null;
  /** The root of the tree this subscription excludes the issue with (M-802), and its key. */
  excluded_issue_id: string | null;
  excluded_issue: string | null;
  /** Delivering, while another agent's Super Agent also receives the issue (M-802). */
  overlap: boolean;
}

/** Another agent's subscription that already receives events from a scope being added. */
export interface RouterOverlap {
  subscription_id: string;
  agent_id: string;
  agent_name: string;
  scope_type: string;
  scope_id: string;
  scope_name: string;
  issue_count: number;
  /** Identifiers of up to ten of those issues the member can see, open ones first. */
  issues: string[];
}

/** A run an agent is on: claimed by a daemon (dispatched) or running. */
export interface RouterWorkingRun {
  task_id: string;
  agent_id: string;
  agent_name: string;
  status: string;
  /** When the daemon started the run, or claimed it while it has not started. */
  started_at: string;
}

/** An issue in a Super Agent chat's scopes with at least one agent on it. */
export interface RouterWorkingIssue {
  issue_id: string;
  identifier: string;
  title: string;
  /** The issue's status key (its board column). */
  status: string;
  runs: RouterWorkingRun[];
}

/** One Super Agent chat and the issues of its scopes an agent is working on (M-363). */
export interface RouterChatWorking {
  chat_session_id: string;
  issues: RouterWorkingIssue[];
}

/** One event a Super Agent chat will be sent in its next batch (M-659). */
export interface RouterChatPendingEvent {
  id: string;
  subscription_id: string;
  /** issue_created, status_changed, assignee_changed, comment_created or task_failed. */
  kind: string;
  issue_id: string;
  issue_identifier: string;
  issue_title: string;
  actor_type: string | null;
  actor_id: string | null;
  actor_name: string;
  /** Status keys, for status_changed. */
  from_status: string;
  to_status: string;
  /** Whom the issue went to, for assignee_changed; empty when unassigned. */
  to_assignee_type: string;
  to_assignee_id: string;
  to_assignee_name: string;
  occurred_at: string;
}

/** What a Super Agent chat has waiting to be sent, and when (M-659). */
export interface RouterChatPending {
  chat_session_id: string;
  /** Every pending event; `events` lists the oldest ones only. */
  count: number;
  events: RouterChatPendingEvent[];
  /** When the first batch becomes due; null with nothing pending. */
  due_at: string | null;
  /** due_at plus one dispatch interval: the latest the batch is picked up. */
  estimated_at: string | null;
  /** The chat's previous batch turn is still running; the next batch waits for it. */
  blocked: boolean;
  dispatch_interval_seconds: number;
}

/** What "send now" did, and what is pending afterwards. */
export interface RouterChatPendingSendResult {
  dispatched: number;
  pending: RouterChatPending;
}
