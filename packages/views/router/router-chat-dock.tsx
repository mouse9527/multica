// Added by the mouse9527/multica fork: one region above the input of a Super Agent chat (M-732).
//
// Above a Super Agent chat's input sit the wakeup strip, the owner's to-do
// bar, the pending events and the queued messages. Upstream lays the strip
// and the queue out on their own (the queue tucked under the composer, inset
// from it), and the fork's bars had a third width. In a chat with the to-do
// book or a Super Agent, they go into one region instead: the input's column
// (CHAT_GUTTER + CHAT_COLUMN), so every bar has the input's left and right
// edges, stacked in that order, with a height cap past which the region
// scrolls by itself rather than pushing the conversation out of view. The
// strip and the queue keep their own markup; the region only drops their own
// gutter and the queue's inset and tuck through their data-slot hooks, so no
// upstream component changes. Every other chat, and every chat while the
// fork's flags are off, gets the strip and the queue exactly as upstream.

import type { ReactNode } from "react";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import { OWNER_TODO_FLAG, ROUTER_CHAT_FLAG, useOwnerTodoBook } from "@multica/core/router";
import { cn } from "@multica/ui/lib/utils";
import { CHAT_COLUMN, CHAT_GUTTER } from "../chat/components/chat-column";
import { RouterChatPendingBar } from "./router-chat-pending";
import { useRouterChatSummary } from "./router-chat-marker";

/**
 * Inside the region the strip and the queue take the region's column: their
 * own gutter, the queue's inset (mx-3, pb-4) and its tuck under the composer
 * (-mb-3) go. A descendant selector outranks their single-class utilities,
 * the gutter's container-query steps included.
 */
const DOCKED_UPSTREAM =
  "[&_[data-slot=chat-wakeup-strip]]:px-0 [&_[data-slot=chat-wakeup-strip]]:mb-0 " +
  "[&_[data-slot=chat-queue-shell]]:px-0 [&_[data-slot=chat-queue-shell]]:mb-0 " +
  "[&_[data-slot=chat-queue]]:mx-0 [&_[data-slot=chat-queue]]:pb-0";

export type RouterChatDockProps = {
  sessionId: string | null | undefined;
  /** The chat's agent, named on decided to-dos. */
  agentName?: string | null;
  /** The upstream wakeup strip, in its slot. */
  wakeup: ReactNode;
  /** The upstream queued-message list. */
  queue: ReactNode;
};

export function RouterChatDock({ sessionId, agentName, wakeup, queue }: RouterChatDockProps) {
  const routerOn = useFeatureEnabled(ROUTER_CHAT_FLAG, false);
  const todoOn = useFeatureEnabled(OWNER_TODO_FLAG, false);
  if (!sessionId || (!routerOn && !todoOn)) {
    return (
      <>
        {wakeup}
        {queue}
      </>
    );
  }
  return (
    <Dock key={sessionId} chatId={sessionId} agentName={agentName} wakeup={wakeup} queue={queue} todoOn={todoOn} />
  );
}

function Dock({
  chatId,
  agentName,
  wakeup,
  queue,
  todoOn,
}: {
  chatId: string;
  agentName?: string | null;
  wakeup: ReactNode;
  queue: ReactNode;
  todoOn: boolean;
}) {
  const wsId = useWorkspaceId();
  const superAgent = useRouterChatSummary(chatId) !== null;
  const { data: book } = useOwnerTodoBook(wsId, chatId, { enabled: todoOn });
  if (!superAgent && !(todoOn && book?.enabled)) {
    return (
      <>
        {wakeup}
        {queue}
      </>
    );
  }
  return (
    <div data-slot="router-chat-dock" className={cn(CHAT_GUTTER, "flex max-h-[min(40%,28rem)] min-h-0 shrink-0 flex-col")}>
      <div
        className={cn(
          CHAT_COLUMN,
          DOCKED_UPSTREAM,
          "flex min-h-0 flex-col gap-1.5 overflow-y-auto overscroll-contain pb-1.5 empty:hidden",
        )}
      >
        {wakeup}
        <RouterChatPendingBar sessionId={chatId} agentName={agentName} />
        {queue}
      </div>
    </div>
  );
}
