// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
//
// When the chat on screen turns out to have been continued in a new chat, the
// window moves on to the new chat by itself, once per archived chat and page
// load, so the owner learns of the move in the new chat rather than in the
// read-only old one. A chat the owner opens on purpose from the new chat's
// notice is not left again. This is per page, in memory: after a reload an
// iterated chat opened again moves on once more, and its banner and the new
// chat's "view earlier chat" button still go either way.

import { useChatStore } from "@multica/core/chat";

const handled = new Set<string>();

/** Records that the owner chose to look at this archived chat; it is not followed away from. */
export function markChatIterationHandled(fromSessionId: string): void {
  handled.add(fromSessionId);
}

/** True the first time an iterated chat should be followed to its continuation, false after. */
export function claimChatIterationFollow(fromSessionId: string): boolean {
  if (handled.has(fromSessionId)) return false;
  handled.add(fromSessionId);
  return true;
}

/** Test hook: forget every follow. */
export function resetChatIterationFollowsForTest(): void {
  handled.clear();
}

/**
 * Opens the chat an archived chat continues in. The composer of the archived
 * chat is read-only; its draft goes along unless the new chat has one of its
 * own.
 */
export function openChatContinuation(fromSessionId: string, toSessionId: string): void {
  const store = useChatStore.getState();
  const draft = store.inputDrafts[fromSessionId] ?? "";
  const uploads = store.inputDraftAttachments[fromSessionId] ?? [];
  const targetEmpty =
    !(store.inputDrafts[toSessionId] ?? "").trim() && (store.inputDraftAttachments[toSessionId] ?? []).length === 0;
  if ((draft.trim() || uploads.length > 0) && targetEmpty) {
    store.setInputDraft(toSessionId, draft);
    store.setInputDraftAttachments(toSessionId, uploads);
    store.clearInputDraft(fromSessionId);
  }
  store.setActiveSession(toSessionId);
}

/** Toast id shared by every notice of one iteration, so the owner sees it once. */
export function chatIterationToastId(newSessionId: string): string {
  return `chat-iteration:${newSessionId}`;
}
