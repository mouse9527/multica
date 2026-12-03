// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { I18nProvider } from "@multica/core/i18n/react";
import { toast } from "sonner";
import { getTestResources } from "../test/i18n";
import en from "../locales/en/router.json";
import { CHAT_ITERATION_TOAST_MS, useChatIterationAlert } from "./use-chat-iteration-alert";

type Handler = (payload: unknown, actorId?: string, actorType?: string) => void;
const state = vi.hoisted(() => ({ handlers: new Map<string, Handler>(), push: vi.fn() }));

vi.mock("@multica/core/realtime", () => ({
  useWSEvent: (event: string, handler: Handler) => {
    state.handlers.set(event, handler);
  },
}));
vi.mock("@multica/core/paths", () => ({ useWorkspacePaths: () => ({ chat: () => "/acme/chat" }) }));
vi.mock("../navigation", () => ({ useNavigation: () => ({ push: state.push }) }));
vi.mock("sonner", () => ({ toast: { info: vi.fn() } }));

const alert = {
  workspace_id: "ws-1",
  chat_session_id: "chat-new",
  message_id: "msg-1",
  title: "Mika（续 7）",
  body: "对话已从「Mika（续 6）」移到这里继续（上下文约 312000 token，超过阈值 300000），原对话已归档。",
  iterated_from_chat_session_id: "chat-old",
};

function mount() {
  const wrapper = ({ children }: { children: ReactNode }) => (
    <I18nProvider locale="en" resources={getTestResources()}>
      {children}
    </I18nProvider>
  );
  renderHook(() => useChatIterationAlert(), { wrapper });
  const handler = state.handlers.get("chat:reply_notification");
  if (!handler) throw new Error("no chat:reply_notification subscription");
  return handler;
}

beforeEach(() => {
  vi.clearAllMocks();
  state.handlers.clear();
});

describe("the in-app notice for an iterated chat", () => {
  it("says where the chat came from and why, and opens the new chat", () => {
    const handler = mount();
    handler(alert, "", "system");
    expect(toast.info).toHaveBeenCalledTimes(1);
    const [title, options] = vi.mocked(toast.info).mock.calls[0]!;
    expect(title).toBe(en.iterate.alert_title.replace("{{title}}", "Mika（续 7）"));
    const opts = options as {
      description: string;
      duration: number;
      action: { label: string; onClick: () => void };
    };
    expect(opts.description).toBe(alert.body);
    expect(opts.duration).toBe(CHAT_ITERATION_TOAST_MS);
    expect(opts.action.label).toBe(en.iterate.open_new);
    opts.action.onClick();
    expect(state.push).toHaveBeenCalledWith("/acme/chat?session=chat-new");
  });

  it("shows each alert once", () => {
    const handler = mount();
    handler(alert, "", "system");
    handler(alert, "", "system");
    expect(toast.info).toHaveBeenCalledTimes(1);
  });

  it("stays quiet for ordinary replies and for the owner's own manual iteration", () => {
    const handler = mount();
    const reply: Record<string, unknown> = { ...alert };
    delete reply.iterated_from_chat_session_id;
    handler(reply, "", "system");
    handler({ ...alert, message_id: "msg-2" }, "user-1", "member");
    expect(toast.info).not.toHaveBeenCalled();
  });
});
