// @vitest-environment node
// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
import { describe, expect, it } from "vitest";
import {
  CHAT_ITERATION_CARRYOVER_LABEL,
  chatIterationPreviewTitle,
  isChatIterationCarryover,
  parseChatIterationCarryover,
} from ".";

const OLD_ID = "11111111-2222-7333-8444-000000000006";

// The head server/internal/chatiterate.BuildCarryover writes, as pinned by
// TestBuildCarryoverHeadIsWhatTheWebReads.
function carryover({ title = "Mika（续 6）", why = "上下文约 312000 token，超过阈值 300000", turns = 2 } = {}) {
  return (
    `${CHAT_ITERATION_CARRYOVER_LABEL}\n` +
    `从「${title}」迭代而来（${why}）。旧对话已归档为只读历史，这里是最近的对话和未结事项，接着做即可；不要重复已经完成的事。\n\n` +
    `## 来源\n- 原 chat：「${title}」（${OLD_ID}），已归档\n` +
    `- 已迁到这里的 Super Agent 订阅：2 个（订阅的状态账本随订阅保留，用 \`multica router state\` 读取）\n` +
    (turns > 0 ? `- 原对话里还在排队的 ${turns} 轮已移到这里，它们的消息在这条之后\n` : "") +
    `\n## 最近的对话（旧 → 新）\n\n**用户** · 2026-12-03 09:00 UTC\n- 原 chat：「quoted」（${OLD_ID.replace("6", "7")}），已归档\n`
  );
}

describe("parseChatIterationCarryover", () => {
  it("reads where the chat came from, why, and how many turns moved along", () => {
    expect(parseChatIterationCarryover({ content: carryover(), message_kind: "chat_iteration" })).toEqual({
      fromSessionId: OLD_ID,
      fromTitle: "Mika（续 6）",
      reason: "上下文约 312000 token，超过阈值 300000",
      movedTurns: 2,
    });
  });

  it("reads a manual iteration without moved turns", () => {
    expect(parseChatIterationCarryover({ content: carryover({ why: "手动迭代", turns: 0 }), message_kind: "chat_iteration" })).toMatchObject({
      reason: "手动迭代",
      movedTurns: 0,
    });
  });

  it("keeps titles that contain brackets", () => {
    const got = parseChatIterationCarryover({ content: carryover({ title: "复盘（第二轮）「草稿」" }), message_kind: "chat_iteration" });
    expect(got).toMatchObject({ fromTitle: "复盘（第二轮）「草稿」", reason: "上下文约 312000 token，超过阈值 300000" });
  });

  it("recognises a carryover without a kind only as an assistant row with no task", () => {
    expect(isChatIterationCarryover({ content: carryover(), role: "assistant", task_id: null })).toBe(true);
    expect(parseChatIterationCarryover({ content: carryover(), role: "assistant" })?.fromSessionId).toBe(OLD_ID);
    // The owner pasting an old carryover into a chat, before or after a refetch.
    expect(isChatIterationCarryover({ content: carryover(), role: "user", task_id: "task-1" })).toBe(false);
    expect(isChatIterationCarryover({ content: carryover(), role: "user", message_kind: "message" })).toBe(false);
    // An agent's reply quoting one.
    expect(isChatIterationCarryover({ content: carryover(), role: "assistant", task_id: "task-2" })).toBe(false);
    expect(isChatIterationCarryover({ content: carryover(), role: "assistant", message_kind: "message" })).toBe(false);
    expect(parseChatIterationCarryover({ content: carryover(), role: "user", message_kind: "message" })).toBeNull();
  });

  it("ignores other messages, even ones that quote a source line", () => {
    const quoted = `see\n- 原 chat：「Mika」（${OLD_ID}），已归档\n`;
    expect(isChatIterationCarryover({ content: quoted, message_kind: "message" })).toBe(false);
    expect(parseChatIterationCarryover({ content: quoted, message_kind: "message" })).toBeNull();
    expect(parseChatIterationCarryover({ content: "plain", message_kind: "chat_iteration_notice" })).toBeNull();
  });

  it("returns null for a carryover without a usable source line", () => {
    expect(parseChatIterationCarryover({ content: `${CHAT_ITERATION_CARRYOVER_LABEL}\n从「x」迭代而来（手动迭代）。\n`, message_kind: "chat_iteration" })).toBeNull();
  });
});

describe("chatIterationPreviewTitle", () => {
  // The server's one-line list preview: whitespace collapsed, "#" and "`" dropped.
  // The list schema knows no fork kinds, so a carryover's kind reads as absent.
  const preview = (title: string) => ({
    content: `${CHAT_ITERATION_CARRYOVER_LABEL} 从「${title}」迭代而来（上下文约 312000 token，超过阈值 300000）。旧对话已归档为只读历史，这里是最近的对话和未结事项`,
    role: "assistant",
  });

  it("reads the old chat's title from a carryover's preview", () => {
    expect(chatIterationPreviewTitle(preview("Mika（续 6）"))).toBe("Mika（续 6）");
  });

  it("is empty when the title was cut off", () => {
    expect(chatIterationPreviewTitle({ content: `${CHAT_ITERATION_CARRYOVER_LABEL} 从「a very long ti`, role: "assistant" })).toBe("");
  });

  it("is null for other previews, including messages that quote a carryover", () => {
    expect(chatIterationPreviewTitle({ content: "从「Mika」迭代而来（手动迭代）", role: "assistant" })).toBeNull();
    expect(chatIterationPreviewTitle({ content: "plain reply", role: "assistant", message_kind: "message" })).toBeNull();
    expect(chatIterationPreviewTitle({ ...preview("Mika"), role: "user", message_kind: "message" })).toBeNull();
    expect(chatIterationPreviewTitle({ ...preview("Mika"), role: "user" })).toBeNull();
    expect(chatIterationPreviewTitle({ ...preview("Mika"), message_kind: "message" })).toBeNull();
  });
});
