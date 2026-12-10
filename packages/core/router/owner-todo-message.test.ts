// @vitest-environment node
// Added by the mouse9527/multica fork: the owner's choice on a to-do card, as their chat shows it (M-732).
import { describe, expect, it } from "vitest";
import { parseOwnerTodoDecisionMessage } from "./owner-todo-message";

const ID = "0190f0aa-0000-7000-8000-000000000001";
const tail = (id = ID, revision = 3) => ` (to-do ${ID}, revision ${revision}). Act on it, then run \`multica todo ack ${id}\`.`;

describe("parseOwnerTodoDecisionMessage", () => {
  // Mirrors handler.TestOwnerTodoDecisionMessage: the server's exact form.
  it("reads a numbered card's choice", () => {
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: card 3 "Merge?" → option "B": "No, wait"${tail()}`)).toEqual({
      form: "fields",
      todoId: ID,
      number: 3,
      title: "Merge?",
      key: "B",
      label: "No, wait",
      revision: 3,
    });
  });

  it("reads a card without a number, and an option without a label", () => {
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: card "Merge?" → option "B"${tail(ID, 1)}`)).toEqual({
      form: "fields",
      todoId: ID,
      number: null,
      title: "Merge?",
      key: "B",
      label: "",
      revision: 1,
    });
  });

  // Review R1: arrows in the title and the label never move a field boundary.
  it("keeps every field whole with arrows, colons and quotes in the title and the label", () => {
    const got = parseOwnerTodoDecisionMessage(
      `Decided in the to-do book: card 3 "从预发 → 生产 \\"now\\"：先测" → option "A": "从预发 → 生产"${tail()}`,
    );
    expect(got).toMatchObject({ form: "fields", number: 3, title: '从预发 → 生产 "now"：先测', key: "A", label: "从预发 → 生产" });
  });

  // Messages written before the fields were quoted cannot be split safely:
  // they are read as one text, never as a key and a label.
  it("reads an older message as one text", () => {
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: 迁移 → 生产 → A: 从预发 → 生产${tail(ID, 2)}`)).toEqual({
      form: "text",
      todoId: ID,
      text: "迁移 → 生产 → A: 从预发 → 生产",
      revision: 2,
    });
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: Merge? → B: Wait${tail(ID, 1)}`)).toEqual({
      form: "text",
      todoId: ID,
      text: "Merge? → B: Wait",
      revision: 1,
    });
  });

  it("reads nothing else: typed text, another form, or a mismatched acknowledgement", () => {
    for (const text of [
      "3A",
      `card 3 "Merge?" → option "B"${tail()}`,
      'Decided in the to-do book: card 3 "Merge?" → option "B"',
      `Decided in the to-do book: card 3 "Merge?" → option "B" (to-do ${ID}, revision 3).`,
      `Decided in the to-do book: card 3 "Merge?" → option "B"${tail()} Also deploy.`,
      `Decided in the to-do book: card 3 "Merge?" → option "B"${tail("0190f0aa-0000-7000-8000-000000000002")}`,
      `decided in the to-do book: card 3 "Merge?" → option "B"${tail()}`,
    ]) {
      expect(parseOwnerTodoDecisionMessage(text), text).toBeNull();
    }
  });
});
