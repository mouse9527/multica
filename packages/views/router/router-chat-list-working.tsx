// Added by the mouse9527/multica fork: the chat list's working indicator (M-363).
//
// Beside a Super Agent chat's marker in the chat list: the agents at work in
// the chat's scopes and on how many issues, as the chat header's working entry
// shows them (router-chat-working.tsx), without opening the chat. The list
// makes one read for all its Super Agent chats and follows run and issue
// events once (RouterChatListWorkingSync, rendered by the list); each row
// only reads its chat from that. Nothing while `router_chat` or
// `router_chat_working` is off, and nothing for a chat no agent is working for.

import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import {
  ROUTER_CHAT_FLAG,
  ROUTER_CHAT_WORKING_FLAG,
  routerChatsOptions,
  useRouterChatWorkingInList,
  useRouterChatsWorking,
} from "@multica/core/router";
import { Activity } from "@multica/ui/icons";
import { AgentAvatarStack } from "../agents/components/agent-avatar-stack";
import { DeferredTooltip } from "../common/deferred-tooltip";
import { useT } from "../i18n";
import { workingAgents } from "./router-chat-working";

function useListWorkingEnabled(): boolean {
  const chat = useFeatureEnabled(ROUTER_CHAT_FLAG, false);
  const working = useFeatureEnabled(ROUTER_CHAT_WORKING_FLAG, false);
  return chat && working;
}

/**
 * Keeps the working state of all the member's Super Agent chats current for
 * the chat list's rows. Render it once, in the list; it renders nothing, and
 * reads nothing while the features are off or the member has no Super Agent
 * chat.
 */
export function RouterChatListWorkingSync() {
  const on = useListWorkingEnabled();
  if (!on) return null;
  return <ListWorkingSync />;
}

function ListWorkingSync() {
  const wsId = useWorkspaceId();
  const { data: chats } = useQuery(routerChatsOptions(wsId));
  const projectIds = useMemo(
    () => [
      ...new Set(
        (chats ?? []).flatMap((c) => c.scopes.filter((s) => s.scope_type === "project").map((s) => s.scope_id)),
      ),
    ],
    [chats],
  );
  useRouterChatsWorking(wsId, { enabled: (chats?.length ?? 0) > 0, projectIds });
  return null;
}

/** The working indicator in a Super Agent chat's list row; nothing while no agent is at work. */
export function RouterChatListWorking({ sessionId }: { sessionId: string }) {
  const on = useListWorkingEnabled();
  if (!on) return null;
  return <ListWorking sessionId={sessionId} />;
}

function ListWorking({ sessionId }: { sessionId: string }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const issues = useRouterChatWorkingInList(wsId, sessionId);
  const count = issues.length;
  if (count === 0) return null;
  const agents = workingAgents(issues);
  const unknown = t(($) => $.scopes.unknown);
  const label = t(($) => $.working.button, { agents: agents.map((a) => a.name || unknown).join(", "), n: count });
  const stackIds = agents.map((a) => a.id).filter(Boolean);
  return (
    <DeferredTooltip
      trigger={
        <span
          role="img"
          aria-label={label}
          data-router-working={count}
          className="inline-flex shrink-0 items-center gap-0.5 text-micro text-muted-foreground"
        >
          <Activity aria-hidden className="size-3 text-brand" />
          {stackIds.length > 0 && <AgentAvatarStack agentIds={stackIds} size="xs" max={3} />}
          <span className="tabular-nums">{count}</span>
        </span>
      }
      content={label}
    />
  );
}
