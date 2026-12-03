// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
//
// `POST /api/chat/sessions/:id/iterate` archives the chat and continues it in
// a new chat with the same agent, carrying the recent conversation and moving
// its Super Agent subscriptions and active wakeups. It answers 404 while
// `chat_iterate_v1` is off; the UI only offers it when the flag is on.

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { z } from "zod";
import { api, parseWithFallback } from "../api";
import { chatKeys, chatSessionsOptions } from "../chat/queries";
import { useWorkspaceId } from "../hooks";

/** Frontend flag: the chat header offers "Continue in a new chat" while it is on. */
export const CHAT_ITERATE_FLAG = "chat_iterate_v1";

/** Message kinds the server writes when it iterates a chat. */
export const CHAT_ITERATION_KINDS: readonly string[] = ["chat_iteration", "chat_iteration_notice"];

export interface ChatIterationResult {
  oldSessionId: string;
  newSessionId: string;
  newTitle: string;
}

export const ChatIterationResponseSchema = z.object({
  old_session: z.object({ id: z.string() }).passthrough(),
  new_session: z.object({ id: z.string(), title: z.string().default("") }).passthrough(),
});

/** Whether a chat message was written by a chat iteration. */
export function isChatIterationMessage(message: { message_kind?: string | null }): boolean {
  return CHAT_ITERATION_KINDS.includes(message.message_kind ?? "");
}

export async function iterateChatSession(wsId: string, sessionId: string): Promise<ChatIterationResult> {
  const raw = await api.request(`/api/chat/sessions/${encodeURIComponent(sessionId)}/iterate`, {
    method: "POST",
    headers: { "X-Workspace-Slug": "", "X-Workspace-ID": wsId },
  });
  const parsed = parseWithFallback(
    raw,
    ChatIterationResponseSchema,
    { old_session: { id: "" }, new_session: { id: "", title: "" } },
    { endpoint: "POST /api/chat/sessions/:id/iterate" },
  );
  if (!parsed.new_session.id) throw new Error("POST /api/chat/sessions/:id/iterate: unexpected response");
  return {
    oldSessionId: parsed.old_session.id,
    newSessionId: parsed.new_session.id,
    newTitle: parsed.new_session.title,
  };
}

/**
 * Continues a chat in a new chat. The result says whether the chat list, read
 * again after the iteration committed, includes the new chat: the caller opens
 * it only then, because a chat the list does not include is dropped as a
 * dangling selection and the page falls back to an empty chat (M-498). A list
 * request sent before the commit is cancelled first, so its stale answer is
 * neither joined nor kept.
 */
export function useIterateChatSession() {
  const qc = useQueryClient();
  const wsId = useWorkspaceId();
  return useMutation({
    mutationFn: async (sessionId: string): Promise<ChatIterationResult & { listed: boolean }> => {
      const result = await iterateChatSession(wsId, sessionId);
      let listed = false;
      try {
        await qc.cancelQueries({ queryKey: chatKeys.sessions(wsId) });
        const sessions = await qc.fetchQuery({ ...chatSessionsOptions(wsId), staleTime: 0 });
        listed = sessions.some((s) => s.id === result.newSessionId);
      } catch {
        // The chat was continued; only opening it waits for the list.
      }
      return { ...result, listed };
    },
    onSettled: (_data, _error, sessionId) => {
      qc.invalidateQueries({ queryKey: chatKeys.messages(sessionId) });
      qc.invalidateQueries({ queryKey: chatKeys.messagesPage(sessionId) });
    },
  });
}

export * from "./thresholds";
export * from "./notice";
export * from "./carryover";
export * from "./origin";
