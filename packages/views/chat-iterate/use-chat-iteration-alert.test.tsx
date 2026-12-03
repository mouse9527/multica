// Added by the mouse9527/multica fork: tell the owner where an iterated chat went (M-473).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nProvider } from "@multica/core/i18n/react";
import { workspaceKeys } from "@multica/core/workspace/queries";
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
vi.mock("../navigation", () => ({ useNavigation: () => ({ push: state.push }) }));
vi.mock("sonner", () => ({ toast: { info: vi.fn() } }));

// The owner has two workspaces; the alert comes from "alpha" whatever is on screen.
const workspaces = [
  { id: "ws-alpha", slug: "alpha", name: "Alpha" },
  { id: "ws-beta", slug: "beta", name: "Beta" },
];

const alert = {
  workspace_id: "ws-alpha",
  chat_session_id: "chat-new",
  message_id: "msg-1",
  title: "Mika（续 7）",
  body: "对话已从「Mika（续 6）」移到这里继续（上下文约 312000 token，超过阈值 300000），原对话已归档。",
  iterated_from_chat_session_id: "chat-old",
};

type ToastOptions = {
  description: string;
  duration: number;
  action?: { label: string; onClick: () => void };
};

function mount(list: unknown = workspaces) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  if (list) qc.setQueryData(workspaceKeys.list(), list);
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={qc}>
      <I18nProvider locale="en" resources={getTestResources()}>
        {children}
      </I18nProvider>
    </QueryClientProvider>
  );
  renderHook(() => useChatIterationAlert(), { wrapper });
  const handler = state.handlers.get("chat:reply_notification");
  if (!handler) throw new Error("no chat:reply_notification subscription");
  return handler;
}

async function shown(): Promise<[string, ToastOptions]> {
  await waitFor(() => expect(toast.info).toHaveBeenCalled());
  const [title, options] = vi.mocked(toast.info).mock.calls[0]!;
  return [title as string, options as ToastOptions];
}

beforeEach(() => {
  vi.clearAllMocks();
  state.handlers.clear();
});

describe("the in-app notice for an iterated chat", () => {
  it("says where the chat came from and why, and opens the new chat in its own workspace", async () => {
    mount()(alert, "", "system");
    const [title, opts] = await shown();
    expect(title).toBe(en.iterate.alert_title.replace("{{title}}", "Mika（续 7）"));
    expect(opts.description).toBe(alert.body);
    expect(opts.duration).toBe(CHAT_ITERATION_TOAST_MS);
    expect(opts.action?.label).toBe(en.iterate.open_new);
    opts.action!.onClick();
    expect(state.push).toHaveBeenCalledWith("/alpha/chat?session=chat-new");
  });

  it("still informs, without a link, when the chat's workspace is unknown", async () => {
    mount([workspaces[1]])(alert, "", "system");
    const [, opts] = await shown();
    expect(opts.description).toBe(alert.body);
    expect(opts.action).toBeUndefined();
  });

  it("shows each alert once", async () => {
    const handler = mount();
    handler(alert, "", "system");
    handler(alert, "", "system");
    await shown();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(toast.info).toHaveBeenCalledTimes(1);
  });

  it("stays quiet for ordinary replies and for the owner's own manual iteration", async () => {
    const handler = mount();
    const reply: Record<string, unknown> = { ...alert };
    delete reply.iterated_from_chat_session_id;
    handler(reply, "", "system");
    handler({ ...alert, message_id: "msg-2" }, "user-1", "member");
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(toast.info).not.toHaveBeenCalled();
  });
});
