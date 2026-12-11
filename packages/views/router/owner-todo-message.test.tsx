// Added by the mouse9527/multica fork: the owner's choice on a to-do shown as one line in their chat (M-732, M-746), with the owner's own words (M-795), choices made together in one bubble (M-794).
import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import type { ChatMessage } from "@multica/core/types";
import { renderWithI18n } from "../test/i18n";
import { OwnerTodoDecisionBubble, ownerTodoDecisionsOf } from "./owner-todo-message";

const ID = "0190f0aa-0000-7000-8000-000000000001";
const ACK = `Act on it, then run \`multica todo ack ${ID}\`.`;

function message(content: string, role: ChatMessage["role"] = "user"): ChatMessage {
  return { id: "m1", chat_session_id: "chat-1", role, content, task_id: null, created_at: "" };
}

function bubble(content: string, locale: "en" | "zh-Hans" = "zh-Hans") {
  const decisions = ownerTodoDecisionsOf(message(content));
  if (!decisions) throw new Error("not a decision message");
  return renderWithI18n(<OwnerTodoDecisionBubble decisions={decisions} />, { locale });
}

describe("the owner's choice on a to-do in their chat", () => {
  it("shows one line naming the to-do by its title and the option, without the agent's instructions", () => {
    const { container } = bubble(`Decided in the to-do book: to-do "prod 换镜像" → option "A": "测试：批准" (to-do ${ID}, revision 2). ${ACK}`);
    expect(container).toHaveTextContent(/^prod 换镜像：选了 A（测试：批准）$/);
    expect(screen.queryByText(/multica todo ack/)).not.toBeInTheDocument();
    expect(screen.queryByText(new RegExp(ID))).not.toBeInTheDocument();
  });

  // Review R1: an arrow in the option's label stays in the label.
  it("keeps an option label with an arrow whole", () => {
    const { container } = bubble(
      `Decided in the to-do book: to-do "发布 → 生产" → option "A": "从预发 → 生产" (to-do ${ID}, revision 1). ${ACK}`,
    );
    expect(container).toHaveTextContent(/^发布 → 生产：选了 A（从预发 → 生产）$/);
  });

  it("shows only the key for an option without a label, in English too", () => {
    const { container } = bubble(`Decided in the to-do book: to-do "Merge?" → option "B" (to-do ${ID}, revision 1). ${ACK}`, "en");
    expect(container).toHaveTextContent(/^Merge\?: chose B$/);
  });

  // M-746: a message written before carries the card's number on the bar;
  // the line names the to-do by its title instead.
  it("names an earlier message's numbered card by its title, never by the number", () => {
    const { container } = bubble(`Decided in the to-do book: card 13 "prod 换镜像" → option "A": "批准" (to-do ${ID}, revision 1). ${ACK}`);
    expect(container).toHaveTextContent(/^prod 换镜像：选了 A（批准）$/);
    expect(container).not.toHaveTextContent(/13|号卡/);
  });

  it("shows an older message's card and option as one text, without the agent's instructions", () => {
    const { container } = bubble(`Decided in the to-do book: 发布 → 生产 → A: 从预发 → 生产 (to-do ${ID}, revision 1). ${ACK}`);
    expect(container).toHaveTextContent(/^在待办里选了：发布 → 生产 → A: 从预发 → 生产$/);
  });

  // M-795: what the owner wrote with the choice shows under it, and an answer
  // of their own shows instead of an option; the agent's instructions do not.
  it("shows the owner's note under the choice", () => {
    const { container } = bubble(
      `Decided in the to-do book: to-do "prod 换镜像" → option "A": "批准", note "周末再做" (to-do ${ID}, revision 2). ` +
        `Act on it and keep the owner's note word for word in the decision you record, then run \`multica todo ack ${ID}\`.`,
    );
    expect(container).toHaveTextContent(/^prod 换镜像：选了 A（批准）补充：周末再做$/);
    expect(container.querySelector("[data-owner-todo-decision-note]")).toHaveTextContent("补充：周末再做");
    expect(screen.queryByText(/word for word/)).not.toBeInTheDocument();
  });

  it("shows the owner's own answer instead of an option", () => {
    const { container } = bubble(
      `Decided in the to-do book: to-do "prod 换镜像" → own answer "先只换 staging" (to-do ${ID}, revision 2). ` +
        `Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record, then run \`multica todo ack ${ID}\`.`,
    );
    expect(container).toHaveTextContent(/^prod 换镜像：自己写了"先只换 staging"$/);
    expect(screen.queryByText(/multica todo ack/)).not.toBeInTheDocument();
  });

  // M-794: choices made together arrive as one message, shown as one bubble
  // with a line per to-do, each with the owner's words as above.
  it("shows choices made together as one bubble, a line per to-do", () => {
    const OTHER = "0190f0aa-0000-7000-8000-000000000002";
    const THIRD = "0190f0aa-0000-7000-8000-000000000003";
    const { container } = bubble(
      [
        "Decided in the to-do book: 3 to-dos at once.",
        `- to-do "prod 换镜像" → option "A": "批准", note "周末再做" (to-do ${ID}, revision 2). ` +
          `Act on it and keep the owner's note word for word in the decision you record, then run \`multica todo ack ${ID}\`.`,
        `- to-do "Merge?" → option "B" (to-do ${OTHER}, revision 1). Act on it, then run \`multica todo ack ${OTHER}\`.`,
        `- to-do "Deploy?" → own answer "先只换 staging" (to-do ${THIRD}, revision 1). ` +
          `Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record, then run \`multica todo ack ${THIRD}\`.`,
      ].join("\n"),
    );
    expect(screen.getByText("你一次决定了 3 条待办")).toBeInTheDocument();
    const lines = screen.getAllByRole("listitem").map((li) => li.textContent);
    expect(lines).toEqual(["prod 换镜像：选了 A（批准）补充：周末再做", "Merge?：选了 B", 'Deploy?：自己写了"先只换 staging"']);
    expect(container).not.toHaveTextContent(/multica todo ack|to-do book|word for word/);
    expect(container.querySelector("[data-owner-todo-decision]")?.getAttribute("data-owner-todo-decision")).toBe(`${ID} ${OTHER} ${THIRD}`);
  });

  it("leaves every other message alone: typed text, the agent's, or a near miss", () => {
    expect(ownerTodoDecisionsOf(message("3A"))).toBeNull();
    expect(
      ownerTodoDecisionsOf(message(`Decided in the to-do book: card 3 "Merge?" → option "B" (to-do ${ID}, revision 1). ${ACK}`, "assistant")),
    ).toBeNull();
    expect(ownerTodoDecisionsOf(message(`Decided in the to-do book: card 3 "Merge?" → option "B" (to-do ${ID}, revision 1).`))).toBeNull();
  });
});
