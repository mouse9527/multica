// Added by the mouse9527/multica fork: the owner's choice on a to-do card shown as one line in their chat (M-732).
import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import type { ChatMessage } from "@multica/core/types";
import { renderWithI18n } from "../test/i18n";
import { OwnerTodoDecisionBubble, ownerTodoDecisionOf } from "./owner-todo-message";

const ID = "0190f0aa-0000-7000-8000-000000000001";
const ACK = `Act on it, then run \`multica todo ack ${ID}\`.`;

function message(content: string, role: ChatMessage["role"] = "user"): ChatMessage {
  return { id: "m1", chat_session_id: "chat-1", role, content, task_id: null, created_at: "" };
}

function bubble(content: string, locale: "en" | "zh-Hans" = "zh-Hans") {
  const decision = ownerTodoDecisionOf(message(content));
  if (!decision) throw new Error("not a decision message");
  return renderWithI18n(<OwnerTodoDecisionBubble decision={decision} />, { locale });
}

describe("the owner's choice on a card in their chat", () => {
  it("shows one line naming the card's number and the option, without the agent's instructions", () => {
    const { container } = bubble(`Decided in the to-do book: card 3 "测试卡 Y" → option "A": "测试：批准" (to-do ${ID}, revision 2). ${ACK}`);
    expect(container).toHaveTextContent(/^在 3 号卡选了 A：测试：批准$/);
    expect(screen.queryByText(/multica todo ack/)).not.toBeInTheDocument();
    expect(screen.queryByText(new RegExp(ID))).not.toBeInTheDocument();
  });

  // Review R1: an arrow in the option's label stays in the label.
  it("keeps an option label with an arrow whole", () => {
    const { container } = bubble(
      `Decided in the to-do book: card 3 "发布 → 生产" → option "A": "从预发 → 生产" (to-do ${ID}, revision 1). ${ACK}`,
    );
    expect(container).toHaveTextContent(/^在 3 号卡选了 A：从预发 → 生产$/);
  });

  it("names the card by its title when it has no number", () => {
    const { container } = bubble(`Decided in the to-do book: card "Merge?" → option "B": "Wait" (to-do ${ID}, revision 1). ${ACK}`, "en");
    expect(container).toHaveTextContent(/^Chose B: Wait on “Merge\?”$/);
  });

  it("shows an older message's card and option as one text, without the agent's instructions", () => {
    const { container } = bubble(`Decided in the to-do book: 发布 → 生产 → A: 从预发 → 生产 (to-do ${ID}, revision 1). ${ACK}`);
    expect(container).toHaveTextContent(/^在待办里选了：发布 → 生产 → A: 从预发 → 生产$/);
  });

  it("leaves every other message alone: typed text, the agent's, or a near miss", () => {
    expect(ownerTodoDecisionOf(message("3A"))).toBeNull();
    expect(
      ownerTodoDecisionOf(message(`Decided in the to-do book: card 3 "Merge?" → option "B" (to-do ${ID}, revision 1). ${ACK}`, "assistant")),
    ).toBeNull();
    expect(ownerTodoDecisionOf(message(`Decided in the to-do book: card 3 "Merge?" → option "B" (to-do ${ID}, revision 1).`))).toBeNull();
  });
});
