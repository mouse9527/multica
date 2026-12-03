// @vitest-environment node
// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
import { describe, expect, it } from "vitest";
import { ApiError } from "../api";
import {
  CHAT_ITERATION_NOTICE_LABEL,
  findChatIterationTarget,
  isChatSessionArchivedError,
  parseChatIterationNotice,
} from ".";

const NEW_ID = "01a235d3-0998-7d60-ae59-d9bd9857e534";

// The text server/internal/chatiterate.BuildNotice writes.
function notice(id = NEW_ID, title = "Multica（续 7）") {
  return (
    `${CHAT_ITERATION_NOTICE_LABEL}\n对话已移到新 chat「${title}」继续（上下文约 312000 token，超过阈值 300000）。\n\n` +
    `- 新 chat：${id}\n- Super Agent 订阅和定时唤醒已随之迁移；这里保留为只读历史。\n- 还在排队的 1 轮连同它们的消息已移到新 chat。\n`
  );
}

describe("parseChatIterationNotice", () => {
  it("reads the new chat's id and title from a notice", () => {
    expect(parseChatIterationNotice({ content: notice(), message_kind: "chat_iteration_notice" })).toEqual({
      sessionId: NEW_ID,
      title: "Multica（续 7）",
    });
  });

  it("recognises a notice by its label before its kind is known", () => {
    expect(parseChatIterationNotice({ content: notice() })?.sessionId).toBe(NEW_ID);
  });

  it("ignores other messages, even ones that quote a notice line", () => {
    expect(parseChatIterationNotice({ content: `see\n- 新 chat：${NEW_ID}\n`, message_kind: "message" })).toBeNull();
    expect(parseChatIterationNotice({ content: "plain reply" })).toBeNull();
  });

  it("returns null for a notice without a usable id", () => {
    expect(parseChatIterationNotice({ content: notice("not-an-id"), message_kind: "chat_iteration_notice" })).toBeNull();
  });
});

describe("findChatIterationTarget", () => {
  it("uses the newest notice", () => {
    const older = "01a235d3-0000-7000-8000-000000000001";
    expect(
      findChatIterationTarget([
        { content: notice(older, "A"), message_kind: "chat_iteration_notice" },
        { content: "reply", message_kind: "message" },
        { content: notice(), message_kind: "chat_iteration_notice" },
      ]),
    ).toEqual({ sessionId: NEW_ID, title: "Multica（续 7）" });
  });

  it("is null for a chat that was not iterated", () => {
    expect(findChatIterationTarget([{ content: "hi", message_kind: "message" }])).toBeNull();
    expect(findChatIterationTarget([])).toBeNull();
  });
});

describe("isChatSessionArchivedError", () => {
  it("matches the send refusals for an archived chat", () => {
    expect(isChatSessionArchivedError(new ApiError("chat session is archived", 400, "Bad Request"))).toBe(true);
    expect(isChatSessionArchivedError(new ApiError("chat session is archived", 409, "Conflict"))).toBe(true);
  });

  it("does not match other failures", () => {
    expect(isChatSessionArchivedError(new ApiError("chat agent is archived", 409, "Conflict"))).toBe(false);
    expect(isChatSessionArchivedError(new ApiError("chat session is archived", 500, "Internal"))).toBe(false);
    expect(isChatSessionArchivedError(new Error("chat session is archived"))).toBe(false);
  });
});
