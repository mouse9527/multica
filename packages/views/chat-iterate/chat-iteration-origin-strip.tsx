// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
//
// The notice at the top of a continued chat is its first message, and a chat
// opens at its newest messages, so after a busy while the notice is pages
// back. This strip sits in the chat's status slot, above the composer, and
// says where the chat came from as soon as the chat is opened. It stays until
// the owner writes in the chat or closes it (for this page load). The chat
// page and the floating window call useChatIterationOriginStrip and put it
// above whatever status banner they show (withChatIterationOrigin): an agent
// that is offline is exactly when the owner most needs to know where the
// conversation went.

import { useEffect, useReducer, useRef, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useChatStore } from "@multica/core/chat";
import {
  CHAT_ITERATE_FLAG,
  chatIterationOriginKeys,
  chatIterationOriginOptions,
  type ChatSessionOrigin,
} from "@multica/core/chat-iterate";
import { useFeatureEnabled } from "@multica/core/config";
import type { ChatSession } from "@multica/core/types";
import { Button } from "@multica/ui/components/ui/button";
import { History, X } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CHAT_COLUMN, CHAT_GUTTER } from "../chat/components/chat-column";
import { useT } from "../i18n";
import { markChatIterationHandled } from "./follow-iterated-chat";

const dismissed = new Set<string>();

/** Test hook: forget every dismissed strip. */
export function resetChatIterationOriginStripsForTest(): void {
  dismissed.clear();
}

interface MessageLike {
  role?: string;
  message_kind?: string | null;
}

// The owner's own messages: what they type, not Router batches or wakeups.
function ownerMessageCount(messages: readonly MessageLike[]): number {
  return messages.filter((m) => m.role === "user" && (!m.message_kind || m.message_kind === "message")).length;
}

/**
 * The strip for an active chat that was continued from another one and that
 * its owner has not written in yet, or null. Asks the server only while
 * `chat_iterate_v1` is on.
 */
export function useChatIterationOriginStrip(
  session: Pick<ChatSession, "id" | "status" | "workspace_id"> | null | undefined,
  messages: readonly MessageLike[],
): ReactNode {
  const enabled = useFeatureEnabled(CHAT_ITERATE_FLAG, false);
  const qc = useQueryClient();
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  const wsId = session?.workspace_id ?? "";
  const sessionId = session?.status === "active" ? session.id : "";
  const { data: origin } = useQuery(chatIterationOriginOptions(wsId, sessionId, enabled));

  // Once the owner sends a message here, ask again whether they have replied.
  // The messages that moved along with the iteration are there from the start.
  const owned = ownerMessageCount(messages);
  const seen = useRef<{ sessionId: string; owned: number } | null>(null);
  useEffect(() => {
    const last = seen.current;
    seen.current = { sessionId, owned };
    if (!origin || origin.ownerReplied || !last || last.sessionId !== sessionId || owned <= last.owned) return;
    void qc.invalidateQueries({ queryKey: chatIterationOriginKeys.session(wsId, sessionId) });
  }, [qc, wsId, sessionId, owned, origin]);

  if (!enabled || !sessionId || !origin || origin.ownerReplied || dismissed.has(sessionId)) return null;
  const close = () => {
    dismissed.add(sessionId);
    rerender();
  };
  return <ChatIterationOriginStrip origin={origin} onClose={close} />;
}

/** The status slot's content: the origin strip above the chat's own status banner, either alone, or null. */
export function withChatIterationOrigin(strip: ReactNode, banner: ReactNode): ReactNode {
  if (strip == null) return banner;
  if (banner == null) return strip;
  return (
    <>
      {strip}
      {banner}
    </>
  );
}

function ChatIterationOriginStrip({ origin, onClose }: { origin: ChatSessionOrigin; onClose: () => void }) {
  const { t } = useT("router");
  const title = t(($) => $.iterate.origin_title, { title: origin.fromTitle });
  const detail =
    origin.movedTurns > 0
      ? t(($) => $.iterate.origin_moved, { turns: origin.movedTurns })
      : origin.reason
        ? t(($) => $.iterate.origin_reason, { reason: origin.reason })
        : "";
  const viewEarlier = () => {
    // Opened on purpose: the old chat's banner must not send the owner back.
    markChatIterationHandled(origin.fromSessionId);
    useChatStore.getState().setActiveSession(origin.fromSessionId);
  };
  return (
    <div className={cn(CHAT_GUTTER, "mb-1.5")}>
      <div
        role="status"
        title={detail ? `${title} · ${detail}` : title}
        className={cn(
          CHAT_COLUMN,
          "flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-caption bg-brand/10 text-foreground ring-1 ring-brand/30",
        )}
      >
        <History className="size-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate">
          <span className="font-medium">{title}</span>
          {detail && <span className="text-muted-foreground"> · {detail}</span>}
        </span>
        <Button type="button" size="xs" variant="outline" onClick={viewEarlier}>
          {t(($) => $.iterate.origin_view_earlier)}
        </Button>
        <Button type="button" size="icon-xs" variant="ghost" aria-label={t(($) => $.iterate.origin_dismiss)} onClick={onClose}>
          <X />
        </Button>
      </div>
    </div>
  );
}
