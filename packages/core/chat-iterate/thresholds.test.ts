// @vitest-environment node
// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).
import { describe, expect, it } from "vitest";
import {
  CHAT_ITERATE_THRESHOLD_KEYS,
  isValidChatIterateThreshold,
  parseChatIterateThresholdInput,
  readChatIterateThreshold,
  withChatIterateThreshold,
} from "./thresholds";

describe("chat iteration threshold settings", () => {
  it("accepts whole numbers from 100,000 to 800,000", () => {
    for (const ok of [100_000, 300_000, 800_000]) expect(isValidChatIterateThreshold(ok)).toBe(true);
    for (const bad of [99_999, 800_001, 300_000.5, "300000", null, undefined, Number.NaN]) {
      expect(isValidChatIterateThreshold(bad)).toBe(false);
    }
  });

  it("reads a valid setting and treats anything else as unset", () => {
    const settings = { chat_iterate_super_agent_tokens: 200_000, chat_iterate_chat_tokens: 5 };
    expect(readChatIterateThreshold(settings, "superAgent")).toBe(200_000);
    expect(readChatIterateThreshold(settings, "chat")).toBeNull();
    expect(readChatIterateThreshold({}, "chat")).toBeNull();
    expect(readChatIterateThreshold(undefined, "superAgent")).toBeNull();
  });

  it("parses typed numbers with separators", () => {
    expect(parseChatIterateThresholdInput(" 250,000 ")).toBe(250_000);
    expect(parseChatIterateThresholdInput("250 000")).toBe(250_000);
    expect(parseChatIterateThresholdInput("")).toBeNull();
    expect(parseChatIterateThresholdInput("2.5e5")).toBeNaN();
    expect(parseChatIterateThresholdInput("-100000")).toBeNaN();
  });

  it("changes one key and keeps every other setting", () => {
    const settings = { pr_merge_status: "done", co_authored_by_enabled: false, chat_iterate_chat_tokens: 500_000 };
    expect(withChatIterateThreshold(settings, "superAgent", 200_000)).toEqual({
      ...settings,
      [CHAT_ITERATE_THRESHOLD_KEYS.superAgent]: 200_000,
    });
    expect(withChatIterateThreshold(settings, "chat", null)).toEqual({
      pr_merge_status: "done",
      co_authored_by_enabled: false,
    });
    expect(settings.chat_iterate_chat_tokens).toBe(500_000);
    expect(withChatIterateThreshold(undefined, "chat", 300_000)).toEqual({ chat_iterate_chat_tokens: 300_000 });
  });
});
