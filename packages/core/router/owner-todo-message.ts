// Added by the mouse9527/multica fork: the owner's choice on a to-do, as their chat shows it (M-732, M-746), with the owner's own words (M-795), choices made together in one message (M-794).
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
// What the owner wrote with the choice (M-795) comes after the option, and
// the instruction to the agent says to keep it:
//
//   … → option "<key>": "<label>", note "<note>" (to-do <id>, revision <r>). Act on it and keep the owner's note word for word in the decision you record, then run `multica todo ack <id>`.
//
// or replaces the option, when the owner wrote their own answer:
//
//   … → own answer "<answer>" (to-do <id>, revision <r>). Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record, then run `multica todo ack <id>`.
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
// prefix, with a note or an own answer as above (handler.ownerTodoDecisionsMessage):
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
      /** What the owner wrote with the option; "" for none. */
      note: string;
      revision: number;
    }
  | {
      /** The owner's own answer instead of an option ("other, I write it myself"). */
      form: "own";
      todoId: string;
      title: string;
      answer: string;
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
/** What the message asks of the agent: the server's exact phrases (handler.ownerTodoAct*). */
const ACTS = [
  "Act on it",
  "Act on it and keep the owner's note word for word in the decision you record",
  "Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record",
].map((act) => act.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));
const TAIL =
  String.raw` \(to-do (${UUID}), revision (\d+)\)\. (?:${ACTS.join("|")}), then run ` +
  "`multica todo ack (" +
  UUID +
  ")`" +
  String.raw`\.$`;

const FIELDS_RE = new RegExp(
  String.raw`^(?:to-do|card(?: \d+)?) (${JSON_STRING}) → option (${JSON_STRING})(?:: (${JSON_STRING}))?(?:, note (${JSON_STRING}))?` +
    TAIL,
);
const OWN_RE = new RegExp(String.raw`^to-do (${JSON_STRING}) → own answer (${JSON_STRING})` + TAIL);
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
  const quoted = readQuoted(body);
  if (quoted) return quoted;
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
    const decision = readQuoted(line.slice(2));
    if (!decision || seen.has(decision.todoId)) return null;
    seen.add(decision.todoId);
    decisions.push(decision);
  }
  return decisions;
}

/**
 * One choice in the quoted form, after the prefix: an option, with the
 * owner's note if any, or the owner's own answer; null when it is neither.
 */
function readQuoted(body: string): OwnerTodoDecisionMessage | null {
  const fields = FIELDS_RE.exec(body);
  if (fields) {
    const [, titleToken, keyToken, labelToken, noteToken, todoId = "", revision = "", ackId = ""] = fields;
    const title = jsonString(titleToken);
    const key = jsonString(keyToken);
    const label = labelToken === undefined ? "" : jsonString(labelToken);
    const note = noteToken === undefined ? "" : jsonString(noteToken);
    if (title === null || key === null || label === null || note === null) return null;
    if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
    return {
      form: "fields",
      todoId: todoId.toLowerCase(),
      title,
      key,
      label,
      note,
      revision: Number(revision),
    };
  }
  const own = OWN_RE.exec(body);
  if (own) {
    const [, titleToken, answerToken, todoId = "", revision = "", ackId = ""] = own;
    const title = jsonString(titleToken);
    const answer = jsonString(answerToken);
    if (title === null || answer === null) return null;
    if (todoId.toLowerCase() !== ackId.toLowerCase()) return null;
    return { form: "own", todoId: todoId.toLowerCase(), title, answer, revision: Number(revision) };
  }
  return null;
}
