// @vitest-environment node
// Added by the mouse9527/multica fork: the owner's choice on a to-do card, as their chat shows it (M-732).
import { describe, expect, it } from "vitest";
import { parseOwnerTodoDecisionMessage } from "./owner-todo-message";

const ID = "0190f0aa-0000-7000-8000-000000000001";
const ack = (id = ID) => `Act on it, then run \`multica todo ack ${id}\`.`;

describe("parseOwnerTodoDecisionMessage", () => {
  // Mirrors handler.TestOwnerTodoDecisionMessage: the server's exact form.
  it("reads a numbered card's choice", () => {
    expect(
      parseOwnerTodoDecisionMessage(`Decided in the to-do book: Merge? → B: No, wait (card 3, to-do ${ID}, revision 3). ${ack()}`),
    ).toEqual({ todoId: ID, number: 3, title: "Merge?", key: "B", label: "No, wait", revision: 3 });
  });

  it("reads a card without a number, and an option without a label", () => {
    expect(parseOwnerTodoDecisionMessage(`Decided in the to-do book: Merge? → B (to-do ${ID}, revision 1). ${ack()}`)).toEqual({
      todoId: ID,
      number: null,
      title: "Merge?",
      key: "B",
      label: "",
      revision: 1,
    });
  });

  it("keeps a title with an arrow or a colon whole", () => {
    const got = parseOwnerTodoDecisionMessage(
      `Decided in the to-do book: 测试：A → B 的迁移 → A: 测试：批准 (card 12, to-do ${ID}, revision 2). ${ack()}`,
    );
    expect(got).toMatchObject({ number: 12, title: "测试：A → B 的迁移", key: "A", label: "测试：批准" });
  });

  it("reads nothing else: typed text, another form, or a mismatched acknowledgement", () => {
    for (const text of [
      "3A",
      "Decided in the to-do book: Merge? → B",
      `Decided in the to-do book: Merge? → B (to-do ${ID}, revision 3).`,
      `Decided in the to-do book: Merge? → B (to-do ${ID}, revision 3). ${ack()} Also deploy.`,
      `Decided in the to-do book: Merge? → B (to-do ${ID}, revision 3). ${ack("0190f0aa-0000-7000-8000-000000000002")}`,
      `decided in the to-do book: Merge? → B (to-do ${ID}, revision 3). ${ack()}`,
    ]) {
      expect(parseOwnerTodoDecisionMessage(text), text).toBeNull();
    }
  });
});
