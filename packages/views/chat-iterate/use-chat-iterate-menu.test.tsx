// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { chatKeys, chatSessionsOptions } from "@multica/core/chat/queries";
import type { ChatSession } from "@multica/core/types";
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "@multica/ui/components/ui/dropdown-menu";
import { toast } from "sonner";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { useChatIterateMenu } from "./use-chat-iterate-menu";

const state = vi.hoisted(() => ({ flag: true, userId: "user-1", setActiveSession: vi.fn() }));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({ useFeatureEnabled: () => state.flag }));
vi.mock("@multica/core/auth", () => ({
  useAuthStore: (selector: (s: { user: { id: string } }) => unknown) => selector({ user: { id: state.userId } }),
}));
vi.mock("@multica/core/chat", () => {
  const store = { setActiveSession: state.setActiveSession };
  return {
    useChatStore: Object.assign((selector: (s: typeof store) => unknown) => selector(store), { getState: () => store }),
  };
});
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));
vi.mock("@multica/core/api", async (original) => ({
  ...(await original<typeof import("@multica/core/api")>()),
  api: { request: vi.fn(), listChatSessions: vi.fn() },
}));

const request = vi.mocked(api.request);
const listChatSessions = vi.mocked(api.listChatSessions);

const session = {
  id: "chat-1",
  workspace_id: "ws-1",
  agent_id: "agent-1",
  creator_id: "user-1",
  title: "Mika",
  status: "active",
  has_unread: false,
  created_at: "2026-11-30T00:00:00Z",
  updated_at: "2026-11-30T00:00:00Z",
} as ChatSession;

function Harness({ chat }: { chat: ChatSession }) {
  const iterate = useChatIterateMenu(chat);
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger>menu</DropdownMenuTrigger>
        <DropdownMenuContent>{iterate.menuItem}</DropdownMenuContent>
      </DropdownMenu>
      {iterate.dialog}
    </>
  );
}

function show(chat: ChatSession = session, withList = false) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  const view = renderWithI18n(
    <QueryClientProvider client={qc}>
      <Harness chat={chat} />
      {withList && <SessionList />}
    </QueryClientProvider>,
  );
  return { ...view, qc };
}

/** Stands in for the chat list the page keeps loaded. */
function SessionList() {
  useQuery(chatSessionsOptions("ws-1"));
  return null;
}

const continued = { ...session, id: "chat-2", title: "Mika（续 2）" } as ChatSession;

function openMenu() {
  fireEvent.click(screen.getByRole("button", { name: "menu" }));
}

beforeEach(() => {
  vi.clearAllMocks();
  state.flag = true;
  state.userId = "user-1";
});

describe("Continue in a new chat", () => {
  it("is not offered while chat_iterate_v1 is off", () => {
    state.flag = false;
    show();
    openMenu();
    expect(screen.queryByRole("menuitem", { name: en.iterate.menu })).not.toBeInTheDocument();
    expect(request).not.toHaveBeenCalled();
  });

  it("is not offered on a project's main chat", () => {
    show({ ...session, is_project_main: true } as ChatSession);
    openMenu();
    expect(screen.queryByText(en.iterate.menu)).not.toBeInTheDocument();
  });

  it("is not offered on an archived chat", () => {
    show({ ...session, status: "archived" } as ChatSession);
    openMenu();
    expect(screen.queryByRole("menuitem", { name: en.iterate.menu })).not.toBeInTheDocument();
  });

  it("is not offered on someone else's chat", () => {
    state.userId = "user-2";
    show();
    openMenu();
    expect(screen.queryByRole("menuitem", { name: en.iterate.menu })).not.toBeInTheDocument();
  });

  it("continues the chat after confirmation and opens the new chat", async () => {
    listChatSessions.mockResolvedValue([{ ...session, status: "archived" } as ChatSession, continued]);
    request.mockResolvedValue({
      old_session: { id: "chat-1", status: "archived" },
      new_session: { id: "chat-2", title: "Mika（续 2）", status: "active" },
    });
    show();
    openMenu();
    fireEvent.click(await screen.findByRole("menuitem", { name: en.iterate.menu }));
    expect(request).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole("button", { name: en.iterate.confirm }));

    await waitFor(() => expect(state.setActiveSession).toHaveBeenCalledWith("chat-2"));
    expect(request).toHaveBeenCalledWith(
      "/api/chat/sessions/chat-1/iterate",
      expect.objectContaining({ method: "POST" }),
    );
    // The new chat's agent tells the owner about the move; no toast does (M-511).
    expect(toast.success).not.toHaveBeenCalled();
  });

  // The page drops a selected chat the chat list does not include, so opening
  // the new chat before the list has it left an empty page (M-498). A list
  // request sent before the iteration committed must not decide it either.
  it("opens the new chat from a list read after the iteration, not from one already in flight", async () => {
    let answerStale: (rows: ChatSession[]) => void = () => {};
    listChatSessions
      .mockImplementationOnce(() => new Promise((resolve) => (answerStale = resolve)))
      .mockResolvedValueOnce([{ ...session, status: "archived" } as ChatSession, continued]);
    request.mockResolvedValue({
      old_session: { id: "chat-1", status: "archived" },
      new_session: { id: "chat-2", title: "Mika（续 2）", status: "active" },
    });
    const { qc } = show(session, true);
    await waitFor(() => expect(listChatSessions).toHaveBeenCalledTimes(1));
    openMenu();
    fireEvent.click(await screen.findByRole("menuitem", { name: en.iterate.menu }));
    fireEvent.click(await screen.findByRole("button", { name: en.iterate.confirm }));

    await waitFor(() => expect(state.setActiveSession).toHaveBeenCalledWith("chat-2"));
    expect(listChatSessions.mock.calls.length).toBeGreaterThanOrEqual(2);
    // The request sent before the commit answers late, without the new chat.
    answerStale([session]);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(qc.getQueryData<ChatSession[]>(chatKeys.sessions("ws-1"))?.map((s) => s.id)).toContain("chat-2");
  });

  it("leaves the old chat open when the list does not include the new chat", async () => {
    listChatSessions.mockResolvedValue([session]);
    request.mockResolvedValue({
      old_session: { id: "chat-1", status: "archived" },
      new_session: { id: "chat-2", title: "Mika（续 2）", status: "active" },
    });
    show();
    openMenu();
    fireEvent.click(await screen.findByRole("menuitem", { name: en.iterate.menu }));
    fireEvent.click(await screen.findByRole("button", { name: en.iterate.confirm }));

    await waitFor(() => expect(listChatSessions).toHaveBeenCalled());
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(state.setActiveSession).not.toHaveBeenCalled();
    expect(toast.success).not.toHaveBeenCalled();
  });

  it("keeps the chat open and reports a refusal", async () => {
    request.mockRejectedValue(new Error("the chat has a turn queued or running"));
    show();
    openMenu();
    fireEvent.click(await screen.findByRole("menuitem", { name: en.iterate.menu }));
    fireEvent.click(await screen.findByRole("button", { name: en.iterate.confirm }));

    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    expect(state.setActiveSession).not.toHaveBeenCalled();
  });
});
