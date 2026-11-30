// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).
//
// Beside the Super Agent marker in the chat header: the agents at work in
// the chat's scopes and on how many issues, and a panel listing those issues
// with each agent and how long it has been at it. The list follows run and
// issue events (useRouterChatWorking); the elapsed time is counted here, so
// no request is made to keep it current. Nothing while `router_chat_working` is
// off.

import { useEffect, useState } from "react";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import { issueRouteRef, useWorkspacePaths } from "@multica/core/paths";
import {
  ROUTER_CHAT_WORKING_FLAG,
  useRouterChatWorking,
  type RouterChatSummary,
  type RouterWorkingIssue,
} from "@multica/core/router";
import { useIssueStatuses } from "@multica/core/issue-statuses/hooks";
import { Popover, PopoverContent, PopoverTrigger } from "@multica/ui/components/ui/popover";
import { Activity } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { useT } from "../i18n";
import { StatusIcon } from "../issues/components/status-icon";
import { useStatusLabel } from "../issues/utils/status-label";
import { AppLink } from "../navigation";
import { AgentAvatarStack } from "../agents/components/agent-avatar-stack";
import { ActorAvatar } from "../common/actor-avatar";

const PANEL_CLASS = "max-h-[min(28rem,var(--available-height))] w-80 gap-0 overflow-y-auto p-1";

/** "45s", "12m 5s", "2h 3m": how long a run has been going. */
export function formatRunElapsed(ms: number): string {
  const secs = Math.max(0, Math.floor(ms / 1000));
  if (secs < 60) return `${secs}s`;
  const mins = Math.floor(secs / 60);
  if (mins < 60) return secs % 60 ? `${mins}m ${secs % 60}s` : `${mins}m`;
  const hours = Math.floor(mins / 60);
  return mins % 60 ? `${hours}h ${mins % 60}m` : `${hours}h`;
}

/** The agents at work across the list, once each, in list order. */
export function workingAgents(issues: RouterWorkingIssue[]): { id: string; name: string }[] {
  const seen = new Map<string, { id: string; name: string }>();
  for (const issue of issues) {
    for (const run of issue.runs) {
      const key = run.agent_id || run.agent_name;
      if (key && !seen.has(key)) seen.set(key, { id: run.agent_id, name: run.agent_name });
    }
  }
  return [...seen.values()];
}

/** Ticks every intervalMs while mounted; the panel mounts only while open. */
function useNow(intervalMs: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), intervalMs);
    return () => clearInterval(id);
  }, [intervalMs]);
  return now;
}

/** The header entry; nothing while the flag is off. */
export function RouterChatWorkingButton({ summary }: { summary: RouterChatSummary }) {
  const enabled = useFeatureEnabled(ROUTER_CHAT_WORKING_FLAG, false);
  if (!enabled) return null;
  return <WorkingButton summary={summary} />;
}

function WorkingButton({ summary }: { summary: RouterChatSummary }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const [open, setOpen] = useState(false);
  const projectIds = summary.scopes.filter((s) => s.scope_type === "project").map((s) => s.scope_id);
  const { issues, isLoading } = useRouterChatWorking(wsId, summary.chat_session_id, { enabled: true, projectIds });
  const count = issues.length;
  const agents = workingAgents(issues);
  const unknown = t(($) => $.scopes.unknown);
  const label =
    count > 0
      ? t(($) => $.working.button, { agents: agents.map((a) => a.name || unknown).join(", "), n: count })
      : t(($) => $.working.button_none);
  const stackIds = agents.map((a) => a.id).filter(Boolean);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        aria-label={label}
        title={label}
        data-router-working={count}
        className="flex h-6 shrink-0 items-center gap-1 rounded-sm px-1 text-caption text-muted-foreground outline-none transition-colors hover:bg-accent data-[popup-open]:bg-accent focus-visible:ring-1 focus-visible:ring-ring"
      >
        <Activity aria-hidden className={cn("size-3.5", count > 0 && "text-brand")} />
        {stackIds.length > 0 && <AgentAvatarStack agentIds={stackIds} size="xs" max={3} />}
        {count > 0 && <span className="tabular-nums">{count}</span>}
      </PopoverTrigger>
      <PopoverContent align="start" side="bottom" sideOffset={6} aria-label={t(($) => $.working.title)} className={PANEL_CLASS}>
        <WorkingPanel issues={issues} loading={isLoading} />
      </PopoverContent>
    </Popover>
  );
}

function WorkingPanel({ issues, loading }: { issues: RouterWorkingIssue[]; loading: boolean }) {
  const { t } = useT("router");
  const now = useNow(1_000);
  return (
    <>
      <div className="shrink-0 px-2 py-1.5 text-caption font-medium text-muted-foreground">
        {t(($) => $.working.title)}
      </div>
      {issues.length === 0 ? (
        <p className="px-2 pb-2 text-caption text-muted-foreground">
          {loading ? t(($) => $.working.loading) : t(($) => $.working.empty)}
        </p>
      ) : (
        <ul className="flex flex-col">
          {issues.map((issue) => (
            <WorkingRow key={issue.issue_id} issue={issue} now={now} />
          ))}
        </ul>
      )}
    </>
  );
}

function WorkingRow({ issue, now }: { issue: RouterWorkingIssue; now: number }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const paths = useWorkspacePaths();
  const { categoryOf, colorOf, iconOf } = useIssueStatuses(wsId);
  const statusLabel = useStatusLabel(wsId);
  return (
    <li>
      <AppLink
        href={paths.issueDetail(issueRouteRef({ id: issue.issue_id, identifier: issue.identifier }))}
        className="flex min-w-0 flex-col gap-0.5 rounded-sm px-2 py-1.5 outline-none hover:bg-accent focus-visible:bg-accent"
      >
        <span className="flex min-w-0 items-center gap-1.5">
          <StatusIcon
            status={issue.status}
            category={categoryOf(issue.status)}
            color={colorOf(issue.status)}
            icon={iconOf(issue.status)}
            className="size-3.5 shrink-0"
          />
          <span className="shrink-0 text-caption text-muted-foreground">{issue.identifier}</span>
          <span className="min-w-0 truncate">{issue.title}</span>
        </span>
        <span className="truncate pl-5 text-caption text-muted-foreground">{statusLabel(issue.status)}</span>
        {issue.runs.map((run) => {
          const started = Date.parse(run.started_at);
          const elapsed = Number.isNaN(started) ? "" : formatRunElapsed(now - started);
          const name = run.agent_name || t(($) => $.scopes.unknown);
          return (
            <span
              key={run.task_id}
              className="flex min-w-0 items-center gap-1.5 pl-5"
              data-run-status={run.status}
              data-run-agent={run.agent_id}
            >
              <ActorAvatar actorType="agent" actorId={run.agent_id} name={name} size="xs" profileLink={false} />
              <span className="min-w-0 break-words text-label font-medium text-foreground">{name}</span>
              {elapsed && <span className="ml-auto shrink-0 text-caption tabular-nums text-muted-foreground">{elapsed}</span>}
            </span>
          );
        })}
      </AppLink>
    </li>
  );
}
