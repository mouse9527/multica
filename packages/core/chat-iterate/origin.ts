// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
//
// `GET /api/chat/sessions/:id/iteration-origin` returns the head of the
// carryover that opened a continued chat, so the web can say where the chat
// came from above its composer even when the carryover is pages back in the
// chat's history. It answers 404 while `chat_iterate_v1` is off; the UI only
// asks while the flag is on.

import { queryOptions } from "@tanstack/react-query";
import { z } from "zod";
import { api, parseWithFallback } from "../api";
import { parseChatIterationCarryover, CHAT_ITERATION_CARRYOVER_KIND, type ChatIterationOrigin } from "./carryover";

export const ChatIterationOriginResponseSchema = z.object({
  origin: z
    .object({
      message_id: z.string().default(""),
      head: z.string().default(""),
      owner_replied: z.boolean().catch(false).default(false),
    })
    .loose()
    .nullable()
    .catch(null),
});

type ChatIterationOriginResponse = z.infer<typeof ChatIterationOriginResponseSchema>;

export interface ChatSessionOrigin extends ChatIterationOrigin {
  /** The carryover message the origin was read from. */
  messageId: string;
  /** Whether the owner has written in the chat since it was continued. */
  ownerReplied: boolean;
}

/** Where a continued chat came from, or null for a chat that was not continued (or an unreadable answer). */
export async function getChatSessionOrigin(wsId: string, sessionId: string): Promise<ChatSessionOrigin | null> {
  const raw = await api.request(`/api/chat/sessions/${encodeURIComponent(sessionId)}/iteration-origin`, {
    headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId },
  });
  // Typed from the schema: inferred from the fallback, origin would be null only.
  const { origin } = parseWithFallback<ChatIterationOriginResponse>(
    raw,
    ChatIterationOriginResponseSchema,
    { origin: null },
    { endpoint: "GET /api/chat/sessions/:id/iteration-origin" },
  );
  if (!origin) return null;
  const parsed = parseChatIterationCarryover({ content: origin.head, message_kind: CHAT_ITERATION_CARRYOVER_KIND });
  if (!parsed) return null;
  return { ...parsed, messageId: origin.message_id, ownerReplied: origin.owner_replied };
}

export const chatIterationOriginKeys = {
  all: (wsId: string) => ["chat-iterate", wsId, "origin"] as const,
  session: (wsId: string, sessionId: string) => ["chat-iterate", wsId, "origin", sessionId] as const,
};

/**
 * Query for a chat's origin. A chat's origin never changes; whether the owner
 * has replied does, and the caller refetches it when the owner sends there.
 */
export function chatIterationOriginOptions(wsId: string, sessionId: string, enabled: boolean) {
  return queryOptions({
    queryKey: chatIterationOriginKeys.session(wsId, sessionId),
    queryFn: () => getChatSessionOrigin(wsId, sessionId),
    enabled: enabled && !!wsId && !!sessionId,
    staleTime: Infinity,
    retry: false,
  });
}
