// Added by the mouse9527/multica fork: the owner's choice on a to-do card shown as one line in their chat (M-732).
//
// A choice on a card writes a message into the chat as the owner's, worded
// for the agent (to-do id, revision, the `multica todo ack` command). The
// agent still gets all of it; the owner's side of the chat shows only what
// they did: "在 3 号卡选了 A：批准".

import { parseOwnerTodoDecisionMessage, type OwnerTodoDecisionMessage } from "@multica/core/router/owner-todo-message";
import type { ChatMessage } from "@multica/core/types";
import { useT } from "../i18n";

/** The parsed choice when message is the owner's message a choice on a card wrote. */
export function ownerTodoDecisionOf(message: ChatMessage): OwnerTodoDecisionMessage | null {
  if (message.role !== "user") return null;
  return parseOwnerTodoDecisionMessage(message.content);
}

/** The owner's bubble for a choice on a card: one line, in their language. */
export function OwnerTodoDecisionBubble({ decision }: { decision: OwnerTodoDecisionMessage }) {
  const { t } = useT("router");
  let line: string;
  if (decision.form === "text") {
    // A message from before the fields were quoted: card and option as one
    // text, which cannot be split safely, so it is shown whole.
    line = t(($) => $.owner_todo.message_text, { text: decision.text });
  } else {
    const choice = decision.label
      ? t(($) => $.owner_todo.message_choice, { key: decision.key, label: decision.label })
      : decision.key;
    line =
      decision.number !== null
        ? t(($) => $.owner_todo.message_numbered, { n: decision.number, choice })
        : t(($) => $.owner_todo.message_titled, { title: decision.title, choice });
  }
  return (
    <div className="flex justify-end">
      <div
        data-mc="chat-bubble"
        data-owner-todo-decision={decision.todoId}
        className="max-w-[80%] break-words rounded-2xl bg-muted px-3.5 py-2 text-body"
      >
        {line}
      </div>
    </div>
  );
}
