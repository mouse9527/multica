// Added by the mouse9527/multica fork: the owner's choice on a to-do shown as one line in their chat (M-732, M-746), with the owner's own words (M-795).
//
// A choice on a to-do writes a message into the chat as the owner's, worded
// for the agent (to-do id, revision, the `multica todo ack` command). The
// agent still gets all of it; the owner's side of the chat shows only what
// they did, named by the to-do's title: "<标题>：选了 A（批准）", with what
// they wrote along with it under it ("补充：…"), or '<标题>：自己写了"…"'
// for an answer of their own.

import { parseOwnerTodoDecisionMessage, type OwnerTodoDecisionMessage } from "@multica/core/router/owner-todo-message";
import type { ChatMessage } from "@multica/core/types";
import { useT } from "../i18n";

/** The parsed choice when message is the owner's message a choice on a to-do wrote. */
export function ownerTodoDecisionOf(message: ChatMessage): OwnerTodoDecisionMessage | null {
  if (message.role !== "user") return null;
  return parseOwnerTodoDecisionMessage(message.content);
}

/** The owner's bubble for a choice on a to-do: one line, in their language. */
export function OwnerTodoDecisionBubble({ decision }: { decision: OwnerTodoDecisionMessage }) {
  const { t } = useT("router");
  let line: string;
  let note = "";
  if (decision.form === "own") {
    line = t(($) => $.owner_todo.message_own, { title: decision.title, answer: decision.answer });
  } else if (decision.form === "text") {
    // A message from before the fields were quoted: to-do and option as one
    // text, which cannot be split safely, so it is shown whole.
    line = t(($) => $.owner_todo.message_text, { text: decision.text });
  } else {
    line = decision.label
      ? t(($) => $.owner_todo.message_labelled, { title: decision.title, key: decision.key, label: decision.label })
      : t(($) => $.owner_todo.message, { title: decision.title, key: decision.key });
    if (decision.note) note = t(($) => $.owner_todo.note_state, { note: decision.note });
  }
  return (
    <div className="flex justify-end">
      <div
        data-mc="chat-bubble"
        data-owner-todo-decision={decision.todoId}
        className="max-w-[80%] whitespace-pre-wrap break-words rounded-2xl bg-muted px-3.5 py-2 text-body"
      >
        {line}
        {note ? <span className="block text-muted-foreground" data-owner-todo-decision-note>{note}</span> : null}
      </div>
    </div>
  );
}
