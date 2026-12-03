// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
//
// An iterated chat's continuation opens with the carryover, a long message
// written for the agent. In its place the owner sees a notice of their own:
// which chat this one continues (with a way back to it), why it moved, and how
// many unanswered messages moved along. The carryover itself stays one click
// away, collapsed under the notice. A carryover the notice cannot read falls
// back to the collapsed card every other system message uses.

import { useState } from "react";
import { parseChatIterationCarryover } from "@multica/core/chat-iterate";
import { useChatStore } from "@multica/core/chat";
import type { ChatMessage } from "@multica/core/types";
import { Button } from "@multica/ui/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@multica/ui/components/ui/collapsible";
import { ChevronDown, ChevronRight, History } from "@multica/ui/icons";
import { RichContent } from "../rich-content";
import { RouterBatchMessage } from "../chat/components/router-batch";
import { useT } from "../i18n";
import { markChatIterationHandled } from "./follow-iterated-chat";

export function ChatIterationOriginMessage({ message }: { message: ChatMessage }) {
  const { t } = useT("router");
  const [open, setOpen] = useState(false);
  const origin = parseChatIterationCarryover(message);
  if (!origin) return <RouterBatchMessage message={message} />;
  const viewEarlier = () => {
    // Opened on purpose: the old chat's banner must not send the owner back.
    markChatIterationHandled(origin.fromSessionId);
    useChatStore.getState().setActiveSession(origin.fromSessionId);
  };
  return (
    <div role="note" className="rounded-lg bg-brand/10 px-3 py-2 ring-1 ring-brand/30">
      <div className="flex items-start gap-2">
        <History className="mt-0.5 size-4 shrink-0" />
        <div className="min-w-0 flex-1 space-y-0.5">
          <p className="font-medium break-words">{t(($) => $.iterate.origin_title, { title: origin.fromTitle })}</p>
          {origin.reason && (
            <p className="text-caption text-muted-foreground break-words">
              {t(($) => $.iterate.origin_reason, { reason: origin.reason })}
            </p>
          )}
          {origin.movedTurns > 0 && (
            <p className="text-caption break-words">{t(($) => $.iterate.origin_moved, { turns: origin.movedTurns })}</p>
          )}
        </div>
        <Button type="button" size="xs" variant="outline" onClick={viewEarlier}>
          {t(($) => $.iterate.origin_view_earlier)}
        </Button>
      </div>
      <Collapsible open={open} onOpenChange={setOpen}>
        <CollapsibleTrigger className="mt-1.5 flex items-center gap-1 text-caption text-muted-foreground hover:text-foreground transition-colors">
          {open ? <ChevronDown className="size-3 shrink-0" /> : <ChevronRight className="size-3 shrink-0" />}
          {t(($) => $.iterate.origin_carryover)}
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className="mt-1 rounded-lg border bg-background/60 px-3 py-2 text-body break-words">
            <RichContent content={message.content} density="compact" phase="settled" />
          </div>
        </CollapsibleContent>
      </Collapsible>
    </div>
  );
}
