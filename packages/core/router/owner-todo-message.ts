// Added by the mouse9527/multica fork: the owner's choice on a to-do, as their chat shows it (M-732, M-746, M-794).
//
// A choice on a to-do writes a message into the chat as the owner's, worded
// for the agent: the to-do's title, the option, the to-do id and revision, and
// the command to acknowledge it (handler.ownerTodoDecisionMessage). The agent
// reads all of it; the owner's chat shows one line instead ("<标题>：选了 A（批准）").
// This reads the server's exact form, nothing looser, so a message the owner
// typed themselves is never taken for one:
//
//   Decided in the to-do book: to-do "<title>" → option "<key>": "<label>" (to-do <id>, revision <r>). Act on it, then run `multica todo ack <id>`.
//
// Messages written before M-746 start with `card 3 "<title>"` or
// `card "<title>"` instead; they are read the same way and shown by title too:
// the title says what was decided, a number on the bar does not.
// The title, key and label are JSON strings, so a " → " or a quote inside
// them never moves a field boundary. Messages written before that form
// ("<title> → <key>: <label> (to-do …)") cannot be split safely, since title
// and label may both hold " → ": they are read as one piece of text and shown
// whole.
//
// Choices the owner made together reach the agent as one message (M-794): a
// line that counts them, then a line per choice worded as above after the
// prefix (handler.ownerTodoDecisionsMessage):
//
//   Decided in the to-do book: 2 to-dos at once.
//   - to-do "<title>" → option "<key>": "<label>" (to-do <id>, revision <r>). Act on it, then run `multica todo ack <id>`.
//   - to-do "<title>" → option "<key>" (to-do <id>, revision <r>). Act on it, then run `multica todo ack <id>`.

/** The prefix the server starts a choice's message with. */
export const OWNER_TODO_DECISION_PREFIX = "Decided in the to-do book: ";

/** A choice on a to-do, as read from the message it wrote into the chat. */
export type OwnerTodoDecisionMessage =
  | {
      form: "fields";
      todoId: string;
      title: string;
      key: string;
      label: string;
      revision: number;
    }
  | {
      /** A message from before the fields were quoted: the to-do and option as one text. */
      form: "text";
      todoId: string;
      text: string;
      revision: number;
    };

const UUID = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}";
const JSON_STRING = String.raw`"(?:[^"\\]|\\.)*"`;
const TAIL = String.raw` \(to-do (${UUID}), revision (\d+)\)\. Act on it, then run ` + "`multica todo ack (" + UUID + ")`" + String.raw`\.$`;

const FIELDS_RE = new RegExp(
  String.raw`^(?:to-do|card(?: \d+)?) (${JSON_STRING}) → option (${JSON_STRING})(?:: (${JSON_STRING}))?` + TAIL,
);
const TEXT_RE = new RegExp(String.raw`^([\s\S]+?)` + TAIL);
/** The first line of a message for several choices made together. */
const ROUND_HEAD_RE = /^(\d+) to-dos at once\.$/;

function jsonString(token: string | undefined): string | null {
  if (token === undefined) return null;
  try {
    const v: unknown = JSON.parse(token);
    return typeof v === "string" ? v : null;
  } catch {
    return null;
  }
}

/** Reads a message a choice on a to-do wrote, or null for any other message. */
export function parseOwnerTodoDecisionMessage(content: string): OwnerTodoDecisionMessage | null {
  if (!content.startsWith(OWNER_TODO_DECISION_PREFIX)) return null;
  const body = content.slice(OWNER_TODO_DECISION_PREFIX.length);
  // The last line of a message for several choices ends like a single
  // choice's message; never read it as one.
  if (ROUND_HEAD_RE.test(body.split("\n", 1)[0] ?? "")) return null;
  const fields = readFields(body);
  if (fields) return fields;
  const text = TEXT_RE.exec(body);
  if (!text) return null;
  const [, middle = "", todoId = "", revision = "", ackId = ""] = text;
  if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
  return { form: "text", todoId: todoId.toLowerCase(), text: middle, revision: Number(revision) };
}

/**
 * Reads the message the owner's choices wrote into the chat, one choice or
 * several made together, oldest first; null for any other message.
 */
export function parseOwnerTodoDecisionsMessage(content: string): OwnerTodoDecisionMessage[] | null {
  if (!content.startsWith(OWNER_TODO_DECISION_PREFIX)) return null;
  const [head = "", ...lines] = content.slice(OWNER_TODO_DECISION_PREFIX.length).split("\n");
  const round = ROUND_HEAD_RE.exec(head);
  if (!round) {
    const one = parseOwnerTodoDecisionMessage(content);
    return one ? [one] : null;
  }
  const count = Number(round[1]);
  if (count < 2 || lines.length !== count) return null;
  const decisions: OwnerTodoDecisionMessage[] = [];
  const seen = new Set<string>();
  for (const line of lines) {
    if (!line.startsWith("- ")) return null;
    const decision = readFields(line.slice(2));
    if (!decision || seen.has(decision.todoId)) return null;
    seen.add(decision.todoId);
    decisions.push(decision);
  }
  return decisions;
}

/** One choice in the quoted form, after the prefix; null when it is not. */
function readFields(body: string): OwnerTodoDecisionMessage | null {
  const fields = FIELDS_RE.exec(body);
  if (!fields) return null;
  const [, titleToken, keyToken, labelToken, todoId = "", revision = "", ackId = ""] = fields;
  const title = jsonString(titleToken);
  const key = jsonString(keyToken);
  const label = labelToken === undefined ? "" : jsonString(labelToken);
  if (title === null || key === null || label === null) return null;
  if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
  return {
    form: "fields",
    todoId: todoId.toLowerCase(),
    title,
    key,
    label,
    revision: Number(revision),
  };
}
