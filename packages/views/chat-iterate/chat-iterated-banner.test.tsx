// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
// Following the chat to its continuation by itself: M-492.
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, renderHook, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { ApiError } from "@multica/core/api";
import { CHAT_ITERATION_NOTICE_LABEL } from "@multica/core/chat-iterate";
import { toast } from "sonner";
import { I18nProvider } from "@multica/core/i18n/react";
import { getTestResources, renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { chatIteratedBanner, useChatArchivedSendFailure } from "./chat-iterated-banner";
import { markChatIterationHandled, resetChatIterationFollowsForTest } from "./follow-iterated-chat";

const store = vi.hoisted(() => ({
  inputDrafts: {} as Record<string, string>,
  inputDraftAttachments: {} as Record<string, unknown[]>,
  setInputDraft: vi.fn((id: string, text: string) => {
    store.inputDrafts[id] = text;
  }),
  setInputDraftAttachments: vi.fn((id: string, uploads: unknown[]) => {
    store.inputDraftAttachments[id] = uploads;
  }),
  clearInputDraft: vi.fn((id: string) => {
    delete store.inputDrafts[id];
    delete store.inputDraftAttachments[id];
  }),
  setActiveSession: vi.fn(),
}));

vi.mock("@multica/core/chat", () => ({
  useChatStore: Object.assign((selector: (s: typeof store) => unknown) => selector(store), { getState: () => store }),
}));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn(), info: vi.fn() } }));

const OLD = "chat-old";
const NEW = "11111111-2222-7333-8444-555555555555";
const noticeText =
  `${CHAT_ITERATION_NOTICE_LABEL}\n对话已移到新 chat「Mika（续 7）」继续（手动迭代）。\n\n` +
  `- 新 chat：${NEW}\n- Super Agent 订阅和定时唤醒已随之迁移；这里保留为只读历史。\n`;
const notice = { content: noticeText, message_kind: "chat_iteration_notice" as const };
const reply = { content: "earlier reply", message_kind: "message" as const };

function show(status: "active" | "archived", messages = [reply, notice]) {
  return renderWithI18n(<>{chatIteratedBanner({ id: OLD, status }, messages)}</>);
}

beforeEach(() => {
  vi.clearAllMocks();
  store.inputDrafts = {};
  store.inputDraftAttachments = {};
  resetChatIterationFollowsForTest();
});

describe("the continued-in-a-new-chat banner", () => {
  it("is absent for an active chat, and for an archived chat that was not iterated", () => {
    expect(chatIteratedBanner({ id: OLD, status: "active" }, [reply, notice])).toBeNull();
    expect(chatIteratedBanner({ id: OLD, status: "archived" }, [reply])).toBeNull();
    expect(chatIteratedBanner(null, [notice])).toBeNull();
  });

  it("names the new chat and opens it", () => {
    markChatIterationHandled(OLD);
    show("archived");
    expect(screen.getByRole("status").textContent).toContain(
      en.iterate.moved_banner.replace("{{title}}", "Mika（续 7）"),
    );
    fireEvent.click(screen.getByRole("button", { name: en.iterate.open_new }));
    expect(store.setActiveSession).toHaveBeenCalledWith(NEW);
    expect(store.setInputDraft).not.toHaveBeenCalled();
  });

  it("takes the draft typed in the archived chat along", () => {
    markChatIterationHandled(OLD);
    store.inputDrafts[OLD] = "a message that never got sent";
    show("archived");
    fireEvent.click(screen.getByRole("button", { name: en.iterate.open_new }));
    expect(store.inputDrafts[NEW]).toBe("a message that never got sent");
    expect(store.inputDrafts[OLD]).toBeUndefined();
    expect(store.setActiveSession).toHaveBeenCalledWith(NEW);
  });

  it("keeps a draft the new chat already has", () => {
    markChatIterationHandled(OLD);
    store.inputDrafts[OLD] = "old draft";
    store.inputDrafts[NEW] = "new draft";
    show("archived");
    fireEvent.click(screen.getByRole("button", { name: en.iterate.open_new }));
    expect(store.inputDrafts[NEW]).toBe("new draft");
    expect(store.inputDrafts[OLD]).toBe("old draft");
    expect(store.setActiveSession).toHaveBeenCalledWith(NEW);
  });
});

describe("following an iterated chat to its continuation", () => {
  it("opens the new chat by itself the first time, with the draft, and says so", () => {
    store.inputDrafts[OLD] = "typed before the move";
    show("archived");
    expect(store.setActiveSession).toHaveBeenCalledTimes(1);
    expect(store.setActiveSession).toHaveBeenCalledWith(NEW);
    expect(store.inputDrafts[NEW]).toBe("typed before the move");
    expect(toast.info).toHaveBeenCalledWith(en.iterate.followed.replace("{{title}}", "Mika（续 7）"), {
      id: `chat-iteration:${NEW}`,
    });
  });

  it("does it once per chat, so the owner can go back to the old chat", () => {
    show("archived").unmount();
    vi.clearAllMocks();
    show("archived");
    expect(store.setActiveSession).not.toHaveBeenCalled();
    expect(toast.info).not.toHaveBeenCalled();
  });

  it("stays on a chat the owner opened on purpose", () => {
    markChatIterationHandled(OLD);
    show("archived");
    expect(store.setActiveSession).not.toHaveBeenCalled();
  });

  it("leaves active chats and chats archived by hand alone", () => {
    show("active");
    show("archived", [reply]);
    expect(store.setActiveSession).not.toHaveBeenCalled();
  });
});

describe("a send refused because the chat was archived", () => {
  function setup() {
    const qc = new QueryClient();
    const invalidate = vi.spyOn(qc, "invalidateQueries");
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>
        <I18nProvider locale="en" resources={getTestResources()}>
          {children}
        </I18nProvider>
      </QueryClientProvider>
    );
    const { result } = renderHook(() => useChatArchivedSendFailure("ws-1"), { wrapper });
    return { handle: result.current, invalidate };
  }

  it("says the message was not sent and refreshes the chat list", () => {
    const { handle, invalidate } = setup();
    expect(handle(new ApiError("chat session is archived", 409, "Conflict"))).toBe(true);
    expect(toast.error).toHaveBeenCalledWith(en.iterate.send_archived);
    expect(invalidate).toHaveBeenCalled();
  });

  it("leaves other failures to the caller", () => {
    const { handle, invalidate } = setup();
    expect(handle(new ApiError("chat agent is archived", 409, "Conflict"))).toBe(false);
    expect(handle(new Error("Failed to fetch"))).toBe(false);
    expect(toast.error).not.toHaveBeenCalled();
    expect(invalidate).not.toHaveBeenCalled();
  });
});
