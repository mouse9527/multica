// Added by the mouse9527/multica fork: where the owner begins a draft, for the to-do bar's report (M-732).
//
// A typed choice is recorded only against the bar the owner saw from when
// they began writing until the send (`@multica/core/router/owner-todo-view`).
// The composer writes the chat store only after a debounce that each
// keystroke restarts, so the store cannot tell when writing began. The start
// is taken here instead, from the composer's own events, before the edit
// lands: a key, an input, the start of a composition (IME), a paste or a drop
// in an empty composer. The chat page and the chat window edit the same
// chat's draft (one shared store), so an edit in either one counts. A draft
// begun without such an edit (voice, an inserted prompt) has no known start
// and reports nothing.

import { useEffect } from "react";
import { useOwnerTodoSend, type OwnerTodoSend } from "@multica/core/router/owner-todo-view";

const COMPOSER = '[data-slot="chat-input-surface"]';
const EDIT_EVENTS = ["keydown", "beforeinput", "compositionstart", "paste", "drop"] as const;

/** True when the event comes from a chat composer that holds no text yet. */
export function isEditOfEmptyComposer(event: Event): boolean {
  const target = event.target;
  if (!(target instanceof Element)) return false;
  const composer = target.closest(COMPOSER);
  if (!composer) return false;
  const editable = composer.querySelector('[contenteditable="true"]') ?? composer;
  return (editable.textContent ?? "").trim() === "";
}

/** useOwnerTodoSend, with the draft's start taken from the composer's first edit. */
export function useOwnerTodoComposerSend(wsId: string, chatId: string | null): OwnerTodoSend {
  const send = useOwnerTodoSend(wsId, chatId);
  const { markEdit } = send;
  useEffect(() => {
    if (!chatId || typeof document === "undefined") return;
    const onEdit = (event: Event) => {
      if (isEditOfEmptyComposer(event)) markEdit();
    };
    for (const type of EDIT_EVENTS) document.addEventListener(type, onEdit, true);
    return () => {
      for (const type of EDIT_EVENTS) document.removeEventListener(type, onEdit, true);
    };
  }, [chatId, markEdit]);
  return send;
}
