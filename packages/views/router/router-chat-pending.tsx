// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659), the owner's to-do bar above them (M-700), in the input's column (M-732).
//
// Above a Super Agent chat's input: how many events are waiting to be sent to
// the Super Agent and when they go out, a list of them on demand, and a button
// that sends them now. Nothing while nothing is pending, for chats that are not
// the member's Super Agent chats, or while `router_chat` is off.

import { useEffect, useState } from "react";
import { toast } from "sonner";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import { issueRouteRef, useWorkspacePaths } from "@multica/core/paths";
import {
  ROUTER_CHAT_FLAG,
  routerPendingSecondsLeft,
  useRouterChatPending,
  useSendRouterChatPending,
  type RouterChatPending,
  type RouterChatPendingEvent,
} from "@multica/core/router";
import { Button } from "@multica/ui/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@multica/ui/components/ui/collapsible";
import { ChevronRight, Hourglass } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CollapsibleSlot } from "../chat/components/collapsible-slot";
import { useT } from "../i18n";
import { useStatusLabel } from "../issues/utils/status-label";
import { AppLink } from "../navigation";
import { OwnerTodoBar } from "./owner-todo-bar";
import { useRouterChatSummary } from "./router-chat-marker";

/**
 * The bars for the open chat: the owner's to-do bar (OwnerTodoBar, behind
 * `owner_todo_v1`), then the pending events, which show only in the member's
 * Super Agent chats. They sit in RouterChatDock, which gives them the
 * input's column. While the flags are off they touch no query or workspace
 * context, so the chat page behaves as upstream.
 */
export function RouterChatPendingBar({
  sessionId,
  agentName,
}: {
  sessionId: string | null | undefined;
  agentName?: string | null;
}) {
  const enabled = useFeatureEnabled(ROUTER_CHAT_FLAG, false);
  return (
    <>
      <OwnerTodoBar sessionId={sessionId} agentName={agentName} />
      {enabled && sessionId ? <SuperAgentChatOnly key={sessionId} chatId={sessionId} /> : null}
    </>
  );
}

function SuperAgentChatOnly({ chatId }: { chatId: string }) {
  const summary = useRouterChatSummary(chatId);
  if (!summary) return null;
  return <PendingBar chatId={chatId} />;
}

/** Ticks every second while on, for the countdown. */
function useNow(on: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!on) return;
    // The first tick comes right away, from a timer like the rest: the clock
    // may have stood still while the countdown was off.
    const tick = () => setNow(Date.now());
    const first = setTimeout(tick, 0);
    const id = setInterval(tick, 1_000);
    return () => {
      clearTimeout(first);
      clearInterval(id);
    };
  }, [on]);
  return now;
}

function PendingBar({ chatId }: { chatId: string }) {
  const wsId = useWorkspaceId();
  const { data } = useRouterChatPending(wsId, chatId, { enabled: true });
  const visible = !!data && data.count > 0;
  return (
    <CollapsibleSlot slotKey="router-chat-pending" visible={visible}>
      {data && visible ? <PendingPanel chatId={chatId} pending={data} /> : null}
    </CollapsibleSlot>
  );
}

/** "Sent to Super Agent in about 25s", or why it is not counting down. */
export function usePendingWhen() {
  const { t } = useT("router");
  return (pending: RouterChatPending, now: number): string => {
    if (pending.blocked) return t(($) => $.pending.blocked);
    const seconds = routerPendingSecondsLeft(pending, now);
    if (seconds === null || seconds === 0) return t(($) => $.pending.soon);
    return t(($) => $.pending.eta, { seconds });
  };
}

function PendingPanel({ chatId, pending }: { chatId: string; pending: RouterChatPending }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const [open, setOpen] = useState(false);
  const counting = !pending.blocked && pending.estimated_at !== null;
  const now = useNow(counting);
  const when = usePendingWhen()(pending, now);
  const send = useSendRouterChatPending(wsId, chatId);

  const sendNow = () => {
    send.mutateAsync().then(
      (res) => {
        if (res.dispatched === 0 && res.pending.count > 0 && res.pending.blocked) {
          toast.info(t(($) => $.pending.toast_blocked));
        }
      },
      (e: unknown) =>
        toast.error(t(($) => $.pending.toast_failed, { error: e instanceof Error ? e.message : String(e) })),
    );
  };

  return (
    <div data-router-pending={pending.count}>
      <Collapsible
        open={open}
        onOpenChange={setOpen}
        className="rounded-lg border border-surface-border bg-surface text-caption text-muted-foreground"
      >
        <div className="flex min-w-0 items-center gap-2 py-1 pr-1 pl-2">
          <CollapsibleTrigger
            aria-label={t(($) => $.pending.toggle)}
            className="flex min-w-0 flex-1 items-center gap-1.5 rounded-sm py-0.5 text-left outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
          >
            <ChevronRight
              aria-hidden
              className={cn("size-3.5 shrink-0 transition-transform duration-200", open && "rotate-90")}
            />
            <Hourglass aria-hidden className="size-3.5 shrink-0 text-brand" />
            <span className="min-w-0 truncate">
              <span className="font-medium text-foreground">{t(($) => $.pending.summary, { n: pending.count })}</span>
              <span aria-hidden> · </span>
              <span className="tabular-nums">{when}</span>
            </span>
          </CollapsibleTrigger>
          <Button
            type="button"
            size="xs"
            variant="outline"
            className="shrink-0"
            disabled={send.isPending}
            aria-busy={send.isPending}
            onClick={sendNow}
          >
            {send.isPending ? t(($) => $.pending.sending) : t(($) => $.pending.send_now)}
          </Button>
        </div>
        <CollapsibleContent>
          <PendingList pending={pending} />
        </CollapsibleContent>
      </Collapsible>
    </div>
  );
}

function PendingList({ pending }: { pending: RouterChatPending }) {
  const { t } = useT("router");
  const more = pending.count - pending.events.length;
  return (
    <ul className="flex max-h-48 flex-col gap-0.5 overflow-y-auto border-t px-2 py-1.5">
      {pending.events.map((ev) => (
        <PendingRow key={ev.id} event={ev} />
      ))}
      {more > 0 && <li className="px-1 py-0.5">{t(($) => $.pending.more, { n: more })}</li>}
    </ul>
  );
}

/** "moved it to In review", "assigned it to Dev": what the event did. */
export function usePendingAction() {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const statusLabel = useStatusLabel(wsId);
  return (ev: RouterChatPendingEvent): string => {
    switch (ev.kind) {
      case "issue_created":
        return t(($) => $.pending.action.issue_created);
      case "status_changed":
        return t(($) => $.pending.action.status_changed, { status: statusLabel(ev.to_status) });
      case "assignee_changed":
        return ev.to_assignee_id
          ? t(($) => $.pending.action.assignee_changed, { name: ev.to_assignee_name || t(($) => $.pending.someone) })
          : t(($) => $.pending.action.unassigned);
      case "comment_created":
        return t(($) => $.pending.action.comment_created);
      case "task_failed":
        return t(($) => $.pending.action.task_failed);
      default:
        return t(($) => $.pending.action.other);
    }
  };
}

function PendingRow({ event }: { event: RouterChatPendingEvent }) {
  const { t } = useT("router");
  const paths = useWorkspacePaths();
  const action = usePendingAction()(event);
  const actor = event.actor_name || t(($) => $.pending.someone);
  return (
    <li className="flex min-w-0 items-center gap-1 px-1 py-0.5">
      {event.issue_identifier ? (
        <AppLink
          href={paths.issueDetail(issueRouteRef({ id: event.issue_id, identifier: event.issue_identifier }))}
          title={event.issue_title}
          className="shrink-0 rounded-sm font-medium text-foreground tabular-nums outline-none hover:underline focus-visible:ring-1 focus-visible:ring-ring"
        >
          {event.issue_identifier}
        </AppLink>
      ) : null}
      <span className="min-w-0 truncate">
        {event.issue_identifier ? " · " : ""}
        {actor} · {action}
      </span>
    </li>
  );
}
