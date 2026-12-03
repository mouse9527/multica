// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
//
// An iterated chat is archived, so its composer is disabled. Without a pointer
// the owner, still looking at it, has no way to tell that the conversation
// went on elsewhere. This banner sits in the chat's status slot, names the new
// chat and opens it, taking along whatever the owner had typed here. The chat
// page and the floating window call chatIteratedBanner, and the chat controller
// calls useChatArchivedSendFailure, one line each.
//
// The banner only offers the way to the new chat: the window does not move
// there by itself and no toast announces the move (M-511). The owner hears of
// it from the new chat's agent (M-498).

import { useCallback, type ReactNode } from "react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { useChatStore } from "@multica/core/chat";
import { chatKeys } from "@multica/core/chat/queries";
import { findChatIterationTarget, isChatSessionArchivedError, type ChatIterationTarget } from "@multica/core/chat-iterate";
import type { ChatSession } from "@multica/core/types";
import { Button } from "@multica/ui/components/ui/button";
import { ArrowRight, MessagesSquare } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CHAT_COLUMN, CHAT_GUTTER } from "../chat/components/chat-column";
import { useT } from "../i18n";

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
  const open = () => {
    const store = useChatStore.getState();
    // The composer here is read-only now; carry its draft over unless the new
    // chat already has one of its own.
    const draft = store.inputDrafts[fromSessionId] ?? "";
    const uploads = store.inputDraftAttachments[fromSessionId] ?? [];
    const targetEmpty =
      !(store.inputDrafts[target.sessionId] ?? "").trim() && (store.inputDraftAttachments[target.sessionId] ?? []).length === 0;
    if ((draft.trim() || uploads.length > 0) && targetEmpty) {
      store.setInputDraft(target.sessionId, draft);
      store.setInputDraftAttachments(target.sessionId, uploads);
      store.clearInputDraft(fromSessionId);
    }
    store.setActiveSession(target.sessionId);
  };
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
