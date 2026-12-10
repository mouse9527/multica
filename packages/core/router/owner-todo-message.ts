// Added by the mouse9527/multica fork: the owner's choice on a to-do card, as their chat shows it (M-732).
//
// A choice on a card writes a message into the chat as the owner's, worded for
// the agent: the card, the option, the to-do id and revision, and the command
// to acknowledge it (handler.ownerTodoDecisionMessage). The agent reads all of
// it; the owner's chat shows one line instead ("在 3 号卡选了 A：批准"). This
// reads the server's exact form, nothing looser, so a message the owner typed
// themselves is never taken for one.

/** The prefix the server starts a choice's message with. */
export const OWNER_TODO_DECISION_PREFIX = "Decided in the to-do book: ";

/** A choice on a card, as read from the message it wrote into the chat. */
export type OwnerTodoDecisionMessage = {
  todoId: string;
  /** The card's number on the bar; null from a card without one, or a server that did not write it. */
  number: number | null;
  title: string;
  key: string;
  label: string;
  revision: number;
};

const UUID = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";

// "<title> → <key>[: <label>] ([card <n>, ]to-do <id>, revision <r>). Act on it, then run `multica todo ack <id>`."
const DECISION_RE = new RegExp(
  `^([\\s\\S]*) → ([\\s\\S]+?) \\((?:card (\\d+), )?to-do (${UUID}), revision (\\d+)\\)\\. ` +
    "Act on it, then run `multica todo ack (" + UUID + ")`\\.$",
);

/** Reads a message a choice on a card wrote, or null for any other message. */
export function parseOwnerTodoDecisionMessage(content: string): OwnerTodoDecisionMessage | null {
  if (!content.startsWith(OWNER_TODO_DECISION_PREFIX)) return null;
  const m = DECISION_RE.exec(content.slice(OWNER_TODO_DECISION_PREFIX.length));
  if (!m) return null;
  const [, title = "", choice = "", card, todoId = "", revision = "", ackId = ""] = m;
  if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
  const sep = choice.indexOf(": ");
  return {
    todoId: todoId.toLowerCase(),
    number: card ? Number(card) : null,
    title,
    key: sep < 0 ? choice : choice.slice(0, sep),
    label: sep < 0 ? "" : choice.slice(sep + 2),
    revision: Number(revision),
  };
}
