// Added by the mouse9527/multica fork: tell the owner in the new chat where it came from (M-492).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { chatIterationOriginKeys, type ChatSessionOrigin } from "@multica/core/chat-iterate";
import { I18nProvider } from "@multica/core/i18n/react";
import { getTestResources } from "../test/i18n";
import en from "../locales/en/router.json";
import {
  resetChatIterationOriginStripsForTest,
  useChatIterationOriginStrip,
  withChatIterationOrigin,
} from "./chat-iteration-origin-strip";
import { claimChatIterationFollow, resetChatIterationFollowsForTest } from "./follow-iterated-chat";

const state = vi.hoisted(() => ({ flag: true, setActiveSession: vi.fn() }));
vi.mock("@multica/core/config", () => ({ useFeatureEnabled: () => state.flag }));
vi.mock("@multica/core/chat", () => ({
  useChatStore: Object.assign(() => undefined, { getState: () => ({ setActiveSession: state.setActiveSession }) }),
}));

const WS = "ws-1";
const NEW = "chat-new";
const OLD = "11111111-2222-7333-8444-000000000006";
const origin: ChatSessionOrigin = {
  fromSessionId: OLD,
  fromTitle: "Mika（续 6）",
  reason: "上下文约 312000 token，超过阈值 300000",
  movedTurns: 2,
  messageId: "m-1",
  ownerReplied: false,
};

type Msg = { role: string; message_kind?: string };
const session = (status: "active" | "archived" = "active") => ({ id: NEW, status, workspace_id: WS });

function Strip({ status = "active", messages = [] }: { status?: "active" | "archived"; messages?: Msg[] }) {
  return <>{useChatIterationOriginStrip(session(status), messages)}</>;
}

function setup(data: ChatSessionOrigin | null = origin) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  qc.setQueryData(chatIterationOriginKeys.session(WS, NEW), data);
  const invalidate = vi.spyOn(qc, "invalidateQueries");
  const wrap = (ui: ReactNode) => (
    <QueryClientProvider client={qc}>
      <I18nProvider locale="en" resources={getTestResources()}>
        {ui}
      </I18nProvider>
    </QueryClientProvider>
  );
  return { qc, invalidate, wrap };
}

beforeEach(() => {
  vi.clearAllMocks();
  state.flag = true;
  resetChatIterationOriginStripsForTest();
  resetChatIterationFollowsForTest();
});

describe("the strip above a continued chat's composer", () => {
  it("says where the chat came from and what moved along, whatever messages are loaded", () => {
    const { wrap } = setup();
    render(wrap(<Strip />));
    const strip = screen.getByRole("status");
    expect(strip.textContent).toContain(en.iterate.origin_title.replace("{{title}}", "Mika（续 6）"));
    expect(strip.textContent).toContain(en.iterate.origin_moved.replace("{{turns}}", "2"));
  });

  it("gives the reason when nothing moved along", () => {
    const { wrap } = setup({ ...origin, movedTurns: 0 });
    render(wrap(<Strip />));
    expect(screen.getByRole("status").textContent).toContain(
      en.iterate.origin_reason.replace("{{reason}}", origin.reason),
    );
  });

  it("is absent for a chat that was not continued, once the owner replied, for archived chats and with the flag off", () => {
    let view = render(setup(null).wrap(<Strip />));
    expect(screen.queryByRole("status")).toBeNull();
    view.unmount();
    view = render(setup({ ...origin, ownerReplied: true }).wrap(<Strip />));
    expect(screen.queryByRole("status")).toBeNull();
    view.unmount();
    view = render(setup().wrap(<Strip status="archived" />));
    expect(screen.queryByRole("status")).toBeNull();
    view.unmount();
    state.flag = false;
    render(setup().wrap(<Strip />));
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("opens the earlier chat and keeps the owner there", () => {
    render(setup().wrap(<Strip />));
    fireEvent.click(screen.getByRole("button", { name: en.iterate.origin_view_earlier }));
    expect(state.setActiveSession).toHaveBeenCalledWith(OLD);
    expect(claimChatIterationFollow(OLD)).toBe(false);
  });

  it("closes for this page load", () => {
    const { wrap } = setup();
    const view = render(wrap(<Strip />));
    fireEvent.click(screen.getByRole("button", { name: en.iterate.origin_dismiss }));
    expect(screen.queryByRole("status")).toBeNull();
    view.unmount();
    render(wrap(<Strip />));
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("asks again once the owner sends a message, not for batches or the messages that moved along", () => {
    const { wrap, invalidate } = setup();
    const moved: Msg[] = [{ role: "assistant", message_kind: "chat_iteration" }, { role: "user", message_kind: "message" }];
    const view = render(wrap(<Strip messages={moved} />));
    view.rerender(wrap(<Strip messages={[...moved, { role: "user", message_kind: "router_batch" }]} />));
    expect(invalidate).not.toHaveBeenCalled();
    view.rerender(wrap(<Strip messages={[...moved, { role: "user", message_kind: "router_batch" }, { role: "user" }]} />));
    expect(invalidate).toHaveBeenCalledWith({ queryKey: chatIterationOriginKeys.session(WS, NEW) });
  });
});

describe("the status slot of a continued chat", () => {
  it("shows the strip above the chat's own banner, so an offline agent does not hide it", () => {
    render(<>{withChatIterationOrigin(<p>strip</p>, <p>agent offline</p>)}</>);
    expect(screen.getAllByText(/strip|agent offline/).map((n) => n.textContent)).toEqual(["strip", "agent offline"]);
  });

  it("shows either alone, and nothing when there is neither", () => {
    expect(withChatIterationOrigin(null, null)).toBeNull();
    render(<>{withChatIterationOrigin(<p>strip</p>, null)}</>);
    expect(screen.getByText("strip")).toBeTruthy();
    const banner = <p>agent offline</p>;
    expect(withChatIterationOrigin(null, banner)).toBe(banner);
  });
});
