// Added by the mouse9527/multica fork: the owner's choice on a to-do card, as their chat shows it (M-732).
//
// A choice on a card writes a message into the chat as the owner's, worded for
// the agent: the card, the option, the to-do id and revision, and the command
// to acknowledge it (handler.ownerTodoDecisionMessage). The agent reads all of
// it; the owner's chat shows one line instead ("在 3 号卡选了 A：批准"). This
// reads the server's exact form, nothing looser, so a message the owner typed
// themselves is never taken for one:
//
//   Decided in the to-do book: card 3 "<title>" → option "<key>": "<label>" (to-do <id>, revision <r>). Act on it, then run `multica todo ack <id>`.
//
// The title, key and label are JSON strings, so a " → " or a quote inside
// them never moves a field boundary. Messages written before that form
// ("<title> → <key>: <label> (to-do …)") cannot be split safely, since title
// and label may both hold " → ": they are read as one piece of text and shown
// whole.

/** The prefix the server starts a choice's message with. */
export const OWNER_TODO_DECISION_PREFIX = "Decided in the to-do book: ";

/** A choice on a card, as read from the message it wrote into the chat. */
export type OwnerTodoDecisionMessage =
  | {
      form: "fields";
      todoId: string;
      /** The card's number on the bar; null for a card without one. */
      number: number | null;
      title: string;
      key: string;
      label: string;
      revision: number;
    }
  | {
      /** A message from before the fields were quoted: the card and option as one text. */
      form: "text";
      todoId: string;
      text: string;
      revision: number;
    };

const UUID = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";
const JSON_STRING = String.raw`"(?:[^"\\]|\\.)*"`;
const TAIL = String.raw` \(to-do (${UUID}), revision (\d+)\)\. Act on it, then run ` + "`multica todo ack (" + UUID + ")`" + String.raw`\.$`;

const FIELDS_RE = new RegExp(
  String.raw`^card (?:(\d+) )?(${JSON_STRING}) → option (${JSON_STRING})(?:: (${JSON_STRING}))?` + TAIL,
);
const TEXT_RE = new RegExp(String.raw`^([\s\S]+?)` + TAIL);

function jsonString(token: string | undefined): string | null {
  if (token === undefined) return null;
  try {
    const v: unknown = JSON.parse(token);
    return typeof v === "string" ? v : null;
  } catch {
    return null;
  }
}

/** Reads a message a choice on a card wrote, or null for any other message. */
export function parseOwnerTodoDecisionMessage(content: string): OwnerTodoDecisionMessage | null {
  if (!content.startsWith(OWNER_TODO_DECISION_PREFIX)) return null;
  const body = content.slice(OWNER_TODO_DECISION_PREFIX.length);
  const fields = FIELDS_RE.exec(body);
  if (fields) {
    const [, number, titleToken, keyToken, labelToken, todoId = "", revision = "", ackId = ""] = fields;
    const title = jsonString(titleToken);
    const key = jsonString(keyToken);
    const label = labelToken === undefined ? "" : jsonString(labelToken);
    if (title === null || key === null || label === null) return null;
    if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
    return {
      form: "fields",
      todoId: todoId.toLowerCase(),
      number: number ? Number(number) : null,
      title,
      key,
      label,
      revision: Number(revision),
    };
  }
  const text = TEXT_RE.exec(body);
  if (!text) return null;
  const [, middle = "", todoId = "", revision = "", ackId = ""] = text;
  if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
  return { form: "text", todoId: todoId.toLowerCase(), text: middle, revision: Number(revision) };
}
