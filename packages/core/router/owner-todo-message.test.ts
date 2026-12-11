// @vitest-environment node
// Added by the mouse9527/multica fork: the owner's choice on a to-do, as their chat shows it (M-732, M-746, M-794).
import { describe, expect, it } from "vitest";
import { parseOwnerTodoDecisionMessage, parseOwnerTodoDecisionsMessage } from "./owner-todo-message";

const ID = "0190f0aa-0000-7000-8000-000000000001";
const tail = (id = ID, revision = 3) => ` (to-do ${ID}, revision ${revision}). Act on it, then run \`multica todo ack ${id}\`.`;

describe("parseOwnerTodoDecisionMessage", () => {
  // Mirrors handler.TestOwnerTodoDecisionMessage: the server's exact form.
  it("reads a to-do's choice by its title", () => {
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: to-do "Merge?" → option "B": "No, wait"${tail()}`)).toEqual({
      form: "fields",
      todoId: ID,
      title: "Merge?",
      key: "B",
      label: "No, wait",
      revision: 3,
    });
  });

  it("reads an option without a label", () => {
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: to-do "Merge?" → option "B"${tail(ID, 1)}`)).toEqual({
      form: "fields",
      todoId: ID,
      title: "Merge?",
      key: "B",
      label: "",
      revision: 1,
    });
  });

  // Messages written before M-746 name the card with or without its number;
  // they read the same, and the number is dropped.
  it("reads an earlier message's card by its title, with or without a number", () => {
    const want = { form: "fields", todoId: ID, title: "Merge?", key: "B", label: "No, wait", revision: 3 };
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: card 3 "Merge?" → option "B": "No, wait"${tail()}`)).toEqual(want);
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: card "Merge?" → option "B": "No, wait"${tail()}`)).toEqual(want);
  });

  // Review R1: arrows in the title and the label never move a field boundary.
  it("keeps every field whole with arrows, colons and quotes in the title and the label", () => {
    const got = parseOwnerTodoDecisionMessage(
      `Decided in the to-do book: to-do "从预发 → 生产 \\"now\\"：先测" → option "A": "从预发 → 生产"${tail()}`,
    );
    expect(got).toMatchObject({ form: "fields", title: '从预发 → 生产 "now"：先测', key: "A", label: "从预发 → 生产" });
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
      `to-do "Merge?" → option "B"${tail()}`,
      'Decided in the to-do book: card 3 "Merge?" → option "B"',
      `Decided in the to-do book: card 3 "Merge?" → option "B" (to-do ${ID}, revision 3).`,
      `Decided in the to-do book: card 3 "Merge?" → option "B"${tail()} Also deploy.`,
      `Decided in the to-do book: to-do "Merge?" → option "B"${tail("0190f0aa-0000-7000-8000-000000000002")}`,
      `decided in the to-do book: card 3 "Merge?" → option "B"${tail()}`,
    ]) {
      expect(parseOwnerTodoDecisionMessage(text), text).toBeNull();
    }
  });
});

describe("parseOwnerTodoDecisionsMessage", () => {
  const OTHER = "0190f0aa-0000-7000-8000-000000000002";
  const line = (title: string, key: string, id: string, revision: number) =>
    `- to-do ${JSON.stringify(title)} → option "${key}" (to-do ${id}, revision ${revision}). Act on it, then run \`multica todo ack ${id}\`.`;
  // Mirrors handler.TestOwnerTodoDecisionsMessage: the server's exact form.
  const round = [
    "Decided in the to-do book: 2 to-dos at once.",
    `- to-do "Merge?" → option "B": "No, wait"${tail()}`,
    line("从预发 → 生产 \"now\"", "A", OTHER, 1),
  ].join("\n");

  it("reads every choice of a message for choices made together, oldest first", () => {
    expect(parseOwnerTodoDecisionsMessage(round)).toEqual([
      { form: "fields", todoId: ID, title: "Merge?", key: "B", label: "No, wait", revision: 3 },
      { form: "fields", todoId: OTHER, title: '从预发 → 生产 "now"', key: "A", label: "", revision: 1 },
    ]);
  });

  it("reads a single choice's message as one choice", () => {
    const single = `Decided in the to-do book: to-do "Merge?" → option "B": "No, wait"${tail()}`;
    expect(parseOwnerTodoDecisionsMessage(single)).toEqual([parseOwnerTodoDecisionMessage(single)]);
  });

  it("never reads a message for several choices as a single choice", () => {
    expect(parseOwnerTodoDecisionMessage(round)).toBeNull();
  });

  it("reads nothing else: a wrong count, a broken or repeated line, or extra text", () => {
    const first = line("Merge?", "B", ID, 3);
    const second = line("Deploy?", "A", OTHER, 1);
    for (const text of [
      ["Decided in the to-do book: 3 to-dos at once.", first, second].join("\n"),
      ["Decided in the to-do book: 1 to-dos at once.", first].join("\n"),
      ["Decided in the to-do book: 2 to-dos at once.", first, first].join("\n"),
      ["Decided in the to-do book: 2 to-dos at once.", first, second.slice(2)].join("\n"),
      ["Decided in the to-do book: 2 to-dos at once.", first, `${second} Also deploy.`].join("\n"),
      ["Decided in the to-do book: 2 to-dos at once.", first, second, ""].join("\n"),
      ["Decided in the to-do book: 2 to-dos at once.", first, line("Deploy?", "A", OTHER, 1).replace(`ack ${OTHER}`, `ack ${ID}`)].join("\n"),
      ["2 to-dos at once.", first, second].join("\n"),
    ]) {
      expect(parseOwnerTodoDecisionsMessage(text), text).toBeNull();
    }
  });
});
