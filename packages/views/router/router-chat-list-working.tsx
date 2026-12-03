// Added by the mouse9527/multica fork: the chat list's working indicator (M-363).
// Modified for the mouse9527/multica fork: motion and one sync per workspace (M-366).
// Modified for the mouse9527/multica fork: reduced motion follows the content's width (M-370).
//
// Beside a Super Agent chat's marker in the chat list: the agents at work in
// the chat's scopes and on how many issues, as the chat header's working entry
// shows them (router-chat-working.tsx), without opening the chat. The list
// makes one read for all its Super Agent chats and follows run and issue
// events once (RouterChatListWorkingSync, rendered by the list; when two
// lists are on screen, only one of them follows); each row only reads its
// chat from that. Nothing while `router_chat` or `router_chat_working` is
// off, and nothing for a chat no agent is working for.
//
// The indicator opens and closes its width as runs start and end, and eases
// to its new width when the agents or the count change, so the title beside
// it moves rather than jumps (packages/ui/docs/motion.md). The state of the
// first read is shown as it is. With reduced motion nothing moves, so the
// width is not measured and written but left to follow the content: a
// measured width lands a frame late and would show the old width once.

import { useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { AnimatePresence, motion, useIsPresent } from "motion/react";
import { useQuery } from "@tanstack/react-query";
import { useReducedMotion } from "@multica/core/appearance";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import {
  ROUTER_CHAT_FLAG,
  ROUTER_CHAT_WORKING_FLAG,
  routerChatsOptions,
  useRouterChatWorkingInList,
  useRouterChatsWorking,
  useRouterChatsWorkingRead,
  type RouterWorkingIssue,
} from "@multica/core/router";
import { NumberFlow } from "@multica/ui/components/ui/number-flow";
import { Activity } from "@multica/ui/icons";
import { UI_EASE_IN, UI_EASE_OUT, UI_MOTION_DURATION } from "@multica/ui/lib/motion";
import { AgentAvatarStack } from "../agents/components/agent-avatar-stack";
import { DeferredTooltip } from "../common/deferred-tooltip";
import { useT } from "../i18n";
import { workingAgents } from "./router-chat-working";

function useListWorkingEnabled(): boolean {
  const chat = useFeatureEnabled(ROUTER_CHAT_FLAG, false);
  const working = useFeatureEnabled(ROUTER_CHAT_WORKING_FLAG, false);
  return chat && working;
}

// The mounted syncs, in mount order, by workspace. The chat page's rail and
// the list space's chat peek both render the list; when both are on screen,
// the first one mounted follows the events and the other waits, taking over
// when the first unmounts.
const syncHosts = new Map<string, symbol[]>();
const syncListeners = new Set<() => void>();

function subscribeSyncHosts(listener: () => void) {
  syncListeners.add(listener);
  return () => {
    syncListeners.delete(listener);
  };
}

function useLeadSync(wsId: string): boolean {
  const [id] = useState(() => Symbol("router-chat-list-working-sync"));
  useLayoutEffect(() => {
    syncHosts.set(wsId, [...(syncHosts.get(wsId) ?? []), id]);
    syncListeners.forEach((l) => l());
    return () => {
      const rest = (syncHosts.get(wsId) ?? []).filter((h) => h !== id);
      if (rest.length > 0) syncHosts.set(wsId, rest);
      else syncHosts.delete(wsId);
      syncListeners.forEach((l) => l());
    };
  }, [wsId, id]);
  return useSyncExternalStore(
    subscribeSyncHosts,
    () => syncHosts.get(wsId)?.[0] === id,
    () => false,
  );
}

/**
 * Keeps the working state of all the member's Super Agent chats current for
 * the chat list's rows. Render it once, in the list; it renders nothing, and
 * reads nothing while the features are off or the member has no Super Agent
 * chat. With two lists on screen only one follows the events.
 */
export function RouterChatListWorkingSync() {
  const on = useListWorkingEnabled();
  if (!on) return null;
  return <ListWorkingSyncHost />;
}

function ListWorkingSyncHost() {
  const wsId = useWorkspaceId();
  const lead = useLeadSync(wsId);
  return lead ? <ListWorkingSync wsId={wsId} /> : null;
}

function ListWorkingSync({ wsId }: { wsId: string }) {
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
  const wsId = useWorkspaceId();
  const issues = useRouterChatWorkingInList(wsId, sessionId);
  const read = useRouterChatsWorkingRead(wsId);
  // Until the first read lands there is nothing to show; what it shows then
  // appears as it is, like the rest of the row, and only later changes move.
  if (!read) return null;
  return (
    <AnimatePresence initial={false}>
      {issues.length > 0 && <WorkingIndicator key="working" issues={issues} />}
    </AnimatePresence>
  );
}

/** Follows the width of the element in ref, read when it resizes rather than on every frame. */
function useContentWidth(ref: React.RefObject<HTMLElement | null>): number | "auto" {
  const [width, setWidth] = useState<number | "auto">("auto");
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setWidth(el.offsetWidth);
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      const size = entry?.borderBoxSize?.[0]?.inlineSize;
      setWidth(size ?? el.offsetWidth);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return width;
}

function WorkingIndicator({ issues }: { issues: RouterWorkingIssue[] }) {
  const { t } = useT("router");
  const reduceMotion = useReducedMotion();
  const isPresent = useIsPresent();
  const contentRef = useRef<HTMLSpanElement>(null);
  const width = useContentWidth(contentRef);
  const count = issues.length;
  const agents = workingAgents(issues);
  const unknown = t(($) => $.scopes.unknown);
  const label = t(($) => $.working.button, { agents: agents.map((a) => a.name || unknown).join(", "), n: count });
  const stackIds = agents.map((a) => a.id).filter(Boolean);
  // The row's gap sits before the indicator; the indicator carries it inside
  // (-ml-1.5 then pl-1.5), so at zero width it takes no room at all. It holds
  // nothing focusable, so it may clip at rest; the vertical padding keeps the
  // avatars' rings inside the clip.
  return (
    <motion.span
      data-router-working-motion=""
      initial={reduceMotion ? false : { width: 0, opacity: 0 }}
      animate={{
        width: reduceMotion ? "auto" : width,
        opacity: 1,
        transition: { duration: reduceMotion ? 0 : UI_MOTION_DURATION.fast, ease: UI_EASE_OUT },
      }}
      exit={{
        width: reduceMotion ? "auto" : 0,
        opacity: 0,
        transition: { duration: reduceMotion ? 0 : UI_MOTION_DURATION.micro, ease: UI_EASE_IN },
      }}
      className="-my-0.5 -ml-1.5 inline-flex shrink-0 overflow-hidden"
    >
      <span ref={contentRef} inert={!isPresent} className="inline-flex w-max shrink-0 py-0.5 pl-1.5">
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
              <NumberFlow value={count} animated={!reduceMotion} />
            </span>
          }
          content={label}
        />
      </span>
    </motion.span>
  );
}
