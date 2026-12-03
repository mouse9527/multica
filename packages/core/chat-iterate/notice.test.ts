// @vitest-environment node
// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
import { describe, expect, it } from "vitest";
import { ApiError } from "../api";
import {
  CHAT_ITERATION_NOTICE_LABEL,
  findChatIterationTarget,
  isChatSessionArchivedError,
  parseChatIterationAlert,
  parseChatIterationNotice,
} from ".";

const NEW_ID = "11111111-2222-7333-8444-555555555555";

// The text server/internal/chatiterate.BuildNotice writes.
function notice(id = NEW_ID, title = "Mika（续 7）") {
  return (
    `${CHAT_ITERATION_NOTICE_LABEL}\n对话已移到新 chat「${title}」继续（上下文约 312000 token，超过阈值 300000）。\n\n` +
    `- 新 chat：${id}\n- Super Agent 订阅和定时唤醒已随之迁移；这里保留为只读历史。\n- 还在排队的 1 轮连同它们的消息已移到新 chat。\n`
  );
}

describe("parseChatIterationNotice", () => {
  it("reads the new chat's id and title from a notice", () => {
    expect(parseChatIterationNotice({ content: notice(), message_kind: "chat_iteration_notice" })).toEqual({
      sessionId: NEW_ID,
      title: "Mika（续 7）",
    });
  });

  it("recognises a notice without a kind only as an assistant row with no task", () => {
    expect(parseChatIterationNotice({ content: notice(), role: "assistant", task_id: null })?.sessionId).toBe(NEW_ID);
    // A person or an agent quoting a notice (M-492).
    expect(parseChatIterationNotice({ content: notice(), role: "user" })).toBeNull();
    expect(parseChatIterationNotice({ content: notice(), role: "user", message_kind: "message" })).toBeNull();
    expect(parseChatIterationNotice({ content: notice(), role: "assistant", task_id: "task-1" })).toBeNull();
    expect(parseChatIterationNotice({ content: notice(), role: "assistant", message_kind: "message" })).toBeNull();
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
    const older = "11111111-2222-7333-8444-000000000001";
    expect(
      findChatIterationTarget([
        { content: notice(older, "A"), message_kind: "chat_iteration_notice" },
        { content: "reply", message_kind: "message" },
        { content: notice(), message_kind: "chat_iteration_notice" },
      ]),
    ).toEqual({ sessionId: NEW_ID, title: "Mika（续 7）" });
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

describe("parseChatIterationAlert", () => {
  const reply = {
    workspace_id: "ws-1",
    chat_session_id: NEW_ID,
    message_id: "msg-1",
    title: "Mika（续 7）",
    body: "对话已从「Mika（续 6）」移到这里继续（手动迭代），原对话已归档。",
  };

  it("reads an iteration alert", () => {
    expect(parseChatIterationAlert({ ...reply, iterated_from_chat_session_id: "chat-old" })).toEqual({
      workspaceId: "ws-1",
      sessionId: NEW_ID,
      fromSessionId: "chat-old",
      messageId: "msg-1",
      title: "Mika（续 7）",
      body: reply.body,
    });
  });

  it("ignores ordinary reply alerts and malformed payloads", () => {
    expect(parseChatIterationAlert(reply)).toBeNull();
    expect(parseChatIterationAlert({ ...reply, iterated_from_chat_session_id: 42 })).toBeNull();
    expect(parseChatIterationAlert({ iterated_from_chat_session_id: "chat-old" })).toBeNull();
    expect(parseChatIterationAlert(null)).toBeNull();
    expect(parseChatIterationAlert("chat:reply_notification")).toBeNull();
  });
});
