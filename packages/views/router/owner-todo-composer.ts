// Added by the mouse9527/multica fork: where the owner begins a draft, for the to-do bar's report (M-732).
//
// A typed choice is recorded only against the bar the owner saw from when
// they began writing until the send (`@multica/core/router/owner-todo-view`).
// The composer writes the chat store only after a debounce that each
// keystroke restarts, so the store cannot tell when writing began. The start
// is taken here instead, from the composer's own events, before the insertion
// lands: typed text, the start of a composition (IME), a paste or a drop into
// an empty composer. Keys that insert nothing (Tab, arrows, Enter on an empty
// composer) are not a start.
//
// The start is bound to the text the owner's editing produced: after every
// edit the composer's text is read again, and a draft takes the start only
// when it reaches the store as that text. A queued message put back for
// editing, voice or an inserted prompt is written to the store without such
// an edit, so it never takes the bar of an unrelated keystroke.
//
// The chat page and the chat window edit the same chat's draft (one shared
// store), so an edit in either one counts.

import { useEffect } from "react";
import { useOwnerTodoSend, type OwnerTodoSend } from "@multica/core/router/owner-todo-view";

const COMPOSER = '[data-slot="chat-input-surface"]';
// Events that insert into the composer, caught before the insertion lands.
// ProseMirror handles paste and drop itself (no beforeinput follows).
const INSERT_EVENTS = ["beforeinput", "compositionstart", "paste", "drop"] as const;
// Events after which the composer's text may have changed. The read runs
// once the event's own handling is done; `input` is read at once as well.
const CHANGE_EVENTS = ["input", "keydown", "paste", "drop", "cut", "compositionend"] as const;

function composerOf(event: Event): Element | null {
  const target = event.target;
  return target instanceof Element ? target.closest(COMPOSER) : null;
}

function composerText(composer: Element): string {
  const editable = composer.querySelector('[contenteditable="true"]') ?? composer;
  return editable.textContent ?? "";
}

/** True when the event inserts into a chat composer that holds no text yet. */
export function isInsertIntoEmptyComposer(event: Event): boolean {
  if (event.type === "beforeinput" && !(event instanceof InputEvent && event.inputType.startsWith("insert"))) return false;
  const composer = composerOf(event);
  return !!composer && composerText(composer).trim() === "";
}

/** useOwnerTodoSend, with the draft's start taken from the owner's first insertion into the composer. */
export function useOwnerTodoComposerSend(wsId: string, chatId: string | null): OwnerTodoSend {
  const send = useOwnerTodoSend(wsId, chatId);
  const { markEdit, markTyped } = send;
  useEffect(() => {
    if (!chatId || typeof document === "undefined") return;
    let read: ReturnType<typeof setTimeout> | undefined;
    const onInsert = (event: Event) => {
      if (isInsertIntoEmptyComposer(event)) markEdit();
    };
    const onChange = (event: Event) => {
      const composer = composerOf(event);
      if (!composer) return;
      if (event.type === "input") markTyped(composerText(composer));
      clearTimeout(read);
      read = setTimeout(() => markTyped(composerText(composer)), 0);
    };
    for (const type of INSERT_EVENTS) document.addEventListener(type, onInsert, true);
    for (const type of CHANGE_EVENTS) document.addEventListener(type, onChange, true);
    return () => {
      clearTimeout(read);
      for (const type of INSERT_EVENTS) document.removeEventListener(type, onInsert, true);
      for (const type of CHANGE_EVENTS) document.removeEventListener(type, onChange, true);
    };
  }, [chatId, markEdit, markTyped]);
  return send;
}
