// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
//
// A new chat's last message is its carryover until anything else arrives, and
// the carryover is written for the agent. The chat list shows the owner where
// the chat came from instead of the carryover's label.

import { chatIterationPreviewTitle } from "@multica/core/chat-iterate";
import type { ChatLastMessage } from "@multica/core/types";
import { cn } from "@multica/ui/lib/utils";
import { useT } from "../i18n";

/** The list preview for a chat whose last message is a carryover, or null. */
export function chatIterationListPreview(last: Pick<ChatLastMessage, "content" | "role" | "message_kind">, unread: boolean) {
  const title = chatIterationPreviewTitle(last);
  if (title === null) return null;
  return <ChatIterationListPreview title={title} unread={unread} />;
}

function ChatIterationListPreview({ title, unread }: { title: string; unread: boolean }) {
  const { t } = useT("router");
  return (
    <span className={cn("block truncate", unread ? "text-foreground" : "text-muted-foreground")}>
      {title ? t(($) => $.iterate.origin_title, { title }) : t(($) => $.iterate.origin_title_untitled)}
    </span>
  );
}
