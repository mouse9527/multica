// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { CHAT_ITERATION_CARRYOVER_LABEL } from "@multica/core/chat-iterate";
import type { ChatMessage } from "@multica/core/types";
import { I18nProvider } from "@multica/core/i18n/react";
import { getTestResources, renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { ChatIterationOriginMessage } from "./chat-iteration-origin";
import { chatIterationListPreview } from "./chat-iteration-list-preview";
import { claimChatIterationFollow, resetChatIterationFollowsForTest } from "./follow-iterated-chat";

const store = vi.hoisted(() => ({ setActiveSession: vi.fn() }));
vi.mock("@multica/core/chat", () => ({
  useChatStore: Object.assign((selector: (s: typeof store) => unknown) => selector(store), { getState: () => store }),
}));
vi.mock("../rich-content", () => ({
  RichContent: ({ content }: { content: string }) => <div data-testid="carryover-text">{content}</div>,
}));

const OLD = "11111111-2222-7333-8444-000000000006";

// The head server/internal/chatiterate.BuildCarryover writes.
function carryover(turns = 2) {
  return (
    `${CHAT_ITERATION_CARRYOVER_LABEL}\n` +
    `从「Mika（续 6）」迭代而来（上下文约 312000 token，超过阈值 300000）。旧对话已归档为只读历史，这里是最近的对话和未结事项，接着做即可；不要重复已经完成的事。\n\n` +
    `## 来源\n- 原 chat：「Mika（续 6）」（${OLD}），已归档\n` +
    (turns > 0 ? `- 原对话里还在排队的 ${turns} 轮已移到这里，它们的消息在这条之后\n` : "") +
    `\n## 最近的对话（旧 → 新）\n（没有可带过来的消息）\n`
  );
}

function message(content: string): ChatMessage {
  return {
    id: "m-1",
    chat_session_id: "chat-new",
    role: "assistant",
    content,
    task_id: null,
    created_at: "2026-12-03T10:28:48Z",
    message_kind: "chat_iteration",
  } as unknown as ChatMessage;
}

beforeEach(() => {
  vi.clearAllMocks();
  resetChatIterationFollowsForTest();
});

describe("the notice at the top of a continued chat", () => {
  it("tells the owner where the chat came from, why, and what moved along", () => {
    renderWithI18n(<ChatIterationOriginMessage message={message(carryover())} />);
    const note = screen.getByRole("note");
    expect(note.textContent).toContain(en.iterate.origin_title.replace("{{title}}", "Mika（续 6）"));
    expect(note.textContent).toContain(
      en.iterate.origin_reason.replace("{{reason}}", "上下文约 312000 token，超过阈值 300000"),
    );
    expect(note.textContent).toContain(en.iterate.origin_moved.replace("{{turns}}", "2"));
  });

  it("keeps the agent's carryover collapsed until asked", () => {
    renderWithI18n(<ChatIterationOriginMessage message={message(carryover())} />);
    expect(screen.queryByTestId("carryover-text")).toBeNull();
    fireEvent.click(screen.getByText(en.iterate.origin_carryover));
    expect(screen.getByTestId("carryover-text").textContent).toContain("## 来源");
  });

  it("says nothing about moved messages when none moved", () => {
    renderWithI18n(<ChatIterationOriginMessage message={message(carryover(0))} />);
    expect(screen.getByRole("note").textContent).not.toContain(en.iterate.origin_moved.split("{{")[0]!);
  });

  it("opens the earlier chat and keeps the owner there", () => {
    renderWithI18n(<ChatIterationOriginMessage message={message(carryover())} />);
    fireEvent.click(screen.getByRole("button", { name: en.iterate.origin_view_earlier }));
    expect(store.setActiveSession).toHaveBeenCalledWith(OLD);
    // The earlier chat's banner must not send the owner straight back.
    expect(claimChatIterationFollow(OLD)).toBe(false);
  });

  it("falls back to the collapsed card when the carryover cannot be read", () => {
    renderWithI18n(<ChatIterationOriginMessage message={message(`${CHAT_ITERATION_CARRYOVER_LABEL}\nsomething else`)} />);
    expect(screen.queryByRole("note")).toBeNull();
    expect(screen.getByText(CHAT_ITERATION_CARRYOVER_LABEL)).toBeTruthy();
  });
});

describe("the chat list preview of a continued chat", () => {
  // The list schema knows no fork kinds, so a carryover's kind reads as absent.
  const preview = {
    content: `${CHAT_ITERATION_CARRYOVER_LABEL} 从「Mika（续 6）」迭代而来（手动迭代）。旧对话已归档为只读历史`,
    role: "assistant" as const,
  };

  function show(last: { content: string; role: "user" | "assistant"; message_kind?: "message" }) {
    const node = chatIterationListPreview(last, true);
    if (!node) return null;
    return render(
      <I18nProvider locale="en" resources={getTestResources()}>
        {node}
      </I18nProvider>,
    );
  }

  it("names the chat it came from instead of the carryover's label", () => {
    show(preview);
    expect(screen.getByText(en.iterate.origin_title.replace("{{title}}", "Mika（续 6）"))).toBeTruthy();
    expect(screen.queryByText(preview.content)).toBeNull();
  });

  it("falls back to a generic line when the title did not fit", () => {
    show({ content: `${CHAT_ITERATION_CARRYOVER_LABEL} 从「a very long ti`, role: "assistant" });
    expect(screen.getByText(en.iterate.origin_title_untitled)).toBeTruthy();
  });

  it("leaves other previews to the list, including a message that quotes a carryover", () => {
    expect(chatIterationListPreview({ content: "plain reply", role: "assistant", message_kind: "message" }, false)).toBeNull();
    expect(chatIterationListPreview({ ...preview, role: "user", message_kind: "message" }, false)).toBeNull();
    expect(chatIterationListPreview({ ...preview, message_kind: "message" }, false)).toBeNull();
  });
});
