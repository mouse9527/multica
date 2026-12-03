// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
//
// An iterated chat is archived, so its composer is disabled. Without a pointer
// the owner, still looking at it, has no way to tell that the conversation
// went on elsewhere. This banner sits in the chat's status slot, names the new
// chat and opens it, taking along whatever the owner had typed here. The chat
// page and the floating window call chatIteratedBanner, and the chat controller
// calls useChatArchivedSendFailure, one line each.
//
// The banner also moves the window on to the new chat by itself the first time
// it shows for a chat (M-492, follow-iterated-chat.ts): the owner should learn
// of the move in the new chat, whose notice says where it came from.

import { useCallback, useEffect, type ReactNode } from "react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { chatKeys } from "@multica/core/chat/queries";
import { findChatIterationTarget, isChatSessionArchivedError, type ChatIterationTarget } from "@multica/core/chat-iterate";
import type { ChatSession } from "@multica/core/types";
import { Button } from "@multica/ui/components/ui/button";
import { ArrowRight, MessagesSquare } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CHAT_COLUMN, CHAT_GUTTER } from "../chat/components/chat-column";
import { useT } from "../i18n";
import { chatIterationToastId, claimChatIterationFollow, openChatContinuation } from "./follow-iterated-chat";

/**
 * The banner for an archived chat that was continued in a new chat, or null.
 * Only an archived chat whose loaded messages hold an iteration notice gets
 * one; every other chat renders as upstream.
 */
export function chatIteratedBanner(
  session: Pick<ChatSession, "id" | "status"> | null | undefined,
  messages: readonly { content: string; message_kind?: string | null; role?: string; task_id?: string | null }[],
): ReactNode {
  if (!session || session.status !== "archived") return null;
  const target = findChatIterationTarget(messages);
  if (!target) return null;
  return <ChatIteratedBanner fromSessionId={session.id} target={target} />;
}

function ChatIteratedBanner({ fromSessionId, target }: { fromSessionId: string; target: ChatIterationTarget }) {
  const { t } = useT("router");
  const open = () => openChatContinuation(fromSessionId, target.sessionId);
  useEffect(() => {
    if (!claimChatIterationFollow(fromSessionId)) return;
    openChatContinuation(fromSessionId, target.sessionId);
    toast.info(
      target.title
        ? t(($) => $.iterate.followed, { title: target.title })
        : t(($) => $.iterate.followed_untitled),
      { id: chatIterationToastId(target.sessionId) },
    );
    // Runs once per archived chat: claimChatIterationFollow refuses repeats.
  }, [fromSessionId, target.sessionId, target.title, t]);
  return (
    <div className={cn(CHAT_GUTTER, "mb-1.5")}>
      <div
        role="status"
        className={cn(
          CHAT_COLUMN,
          "flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-caption bg-brand/10 text-foreground ring-1 ring-brand/30",
        )}
      >
        <MessagesSquare className="size-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate">
          {target.title
            ? t(($) => $.iterate.moved_banner, { title: target.title })
            : t(($) => $.iterate.moved_banner_untitled)}
        </span>
        <Button type="button" size="xs" variant="default" onClick={open}>
          {t(($) => $.iterate.open_new)}
          <ArrowRight />
        </Button>
      </div>
    </div>
  );
}

/**
 * Handles a send the server refused because the chat was archived meanwhile,
 * typically because it was continued in a new chat. Returns true when it did:
 * the message was not stored and stays in the composer, the toast says so, and
 * the chat list is refreshed so the archived state (and the banner above, for
 * an iterated chat) shows. Any other error returns false and is left to the
 * caller.
 */
export function useChatArchivedSendFailure(wsId: string): (err: unknown) => boolean {
  const { t } = useT("router");
  const qc = useQueryClient();
  return useCallback(
    (err: unknown) => {
      if (!isChatSessionArchivedError(err)) return false;
      void qc.invalidateQueries({ queryKey: chatKeys.sessions(wsId) });
      toast.error(t(($) => $.iterate.send_archived));
      return true;
    },
    [qc, wsId, t],
  );
}
