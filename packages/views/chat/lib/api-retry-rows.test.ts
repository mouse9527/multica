// @vitest-environment node
// Added by the mouse9527/multica fork (M-898, M-316).
import { describe, it, expect } from "vitest";
import type { ChatTimelineItem } from "@multica/core/chat";
import { isFailureStep, liftAPIRetryRows } from "./api-retry-rows";

function item(
  seq: number,
  type: ChatTimelineItem["type"],
  extra: Partial<ChatTimelineItem> = {},
): ChatTimelineItem {
  return { seq, type, ...extra } as ChatTimelineItem;
}

describe("liftAPIRetryRows", () => {
  it("leaves a fold without retries as it is", () => {
    const fold = [item(1, "tool_use", { tool: "Bash" }), item(2, "error", { content: "boom" })];
    const result = liftAPIRetryRows(fold);
    expect(result.fold).toBe(fold);
    expect(result.retries).toEqual([]);
  });

  it("moves every retry row out of the fold in order and keeps the other steps", () => {
    const retry1 = item(2, "error", { tool: "api_retry", content: "attempt 1/10" });
    const retry2 = item(4, "error", { tool: "api_retry", content: "attempt 2/10" });
    const tool = item(1, "tool_use", { tool: "Bash" });
    const thinking = item(3, "thinking", { content: "hmm" });
    const failure = item(5, "error", { content: "the turn failed" });
    const result = liftAPIRetryRows([tool, retry1, thinking, retry2, failure]);
    expect(result.fold).toEqual([tool, thinking, failure]);
    expect(result.retries).toEqual([retry1, retry2]);
  });

  it("does not treat a tool call named api_retry as a retry", () => {
    const call = item(1, "tool_use", { tool: "api_retry" });
    expect(liftAPIRetryRows([call]).retries).toEqual([]);
  });
});

describe("isFailureStep", () => {
  it("is true only for a real error", () => {
    expect(isFailureStep(item(1, "error", { content: "the turn failed" }))).toBe(true);
    expect(isFailureStep(item(1, "error", { tool: "api_retry" }))).toBe(false);
    expect(isFailureStep(item(1, "thinking"))).toBe(false);
    expect(isFailureStep(undefined)).toBe(false);
  });
});
