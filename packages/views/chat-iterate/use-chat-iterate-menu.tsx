// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
//
// The chat header's "Continue in a new chat" action: a menu item and its
// confirmation. While `chat_iterate_v1` is off it renders nothing and touches
// no query, so the header behaves as upstream. Only the chat's creator can
// continue an active chat, and a project's main chat stays with its project; the
// server refuses channel chats and chats with a turn in flight, and the refusal is shown as a toast. Success shows none.

import { useState } from "react";
import { toast } from "sonner";
import { useAuthStore } from "@multica/core/auth";
import { useChatStore } from "@multica/core/chat";
import { CHAT_ITERATE_FLAG, useIterateChatSession } from "@multica/core/chat-iterate";
import { useFeatureEnabled } from "@multica/core/config";
import type { ChatSession } from "@multica/core/types";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@multica/ui/components/ui/alert-dialog";
import { DropdownMenuItem } from "@multica/ui/components/ui/dropdown-menu";
import { MessageSquarePlus } from "@multica/ui/icons";
import { useT } from "../i18n";

export function useChatIterateMenu(session: ChatSession) {
  const enabled = useFeatureEnabled(CHAT_ITERATE_FLAG, false);
  const [open, setOpen] = useState(false);
  if (!enabled) return { menuItem: null, dialog: null };
  return {
    menuItem: <ChatIterateMenuItem session={session} onSelect={() => setOpen(true)} />,
    dialog: <ChatIterateDialog session={session} open={open} onOpenChange={setOpen} />,
  };
}

function ChatIterateMenuItem({ session, onSelect }: { session: ChatSession; onSelect: () => void }) {
  const { t } = useT("router");
  const userId = useAuthStore((s) => s.user?.id);
  if (session.status === "archived" || session.is_project_main || !userId || session.creator_id !== userId) return null;
  return (
    <DropdownMenuItem onClick={onSelect}>
      <MessageSquarePlus className="h-4 w-4" />
      {t(($) => $.iterate.menu)}
    </DropdownMenuItem>
  );
}

function ChatIterateDialog({
  session,
  open,
  onOpenChange,
}: {
  session: ChatSession;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useT("router");
  const iterate = useIterateChatSession();
  const setActiveSession = useChatStore((s) => s.setActiveSession);

  const confirm = () => {
    // The request outlives the dialog, so its follow-up hangs off the
    // promise, not off per-call mutate callbacks.
    iterate.mutateAsync(session.id).then(
      (result) => {
        onOpenChange(false);
        // When the list does not have the new chat yet, the archived chat's
        // banner leads there. No toast: the new chat's agent tells the owner
        // about the move (M-498, M-511).
        if (result.listed) setActiveSession(result.newSessionId);
      },
      (error: unknown) => {
        toast.error(t(($) => $.iterate.failed, { error: error instanceof Error ? error.message : String(error) }));
      },
    );
  };

  return (
    <AlertDialog open={open} onOpenChange={(next) => !iterate.isPending && onOpenChange(next)}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{t(($) => $.iterate.title)}</AlertDialogTitle>
          <AlertDialogDescription>{t(($) => $.iterate.description)}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={iterate.isPending}>{t(($) => $.iterate.cancel)}</AlertDialogCancel>
          <AlertDialogAction
            disabled={iterate.isPending}
            onClick={(event) => {
              event.preventDefault();
              confirm();
            }}
          >
            {t(($) => $.iterate.confirm)}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
