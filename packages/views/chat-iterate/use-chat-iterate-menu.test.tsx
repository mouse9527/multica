// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import { chatKeys } from "@multica/core/chat/queries";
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
  api: { request: vi.fn() },
}));

const request = vi.mocked(api.request);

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

function show(chat: ChatSession = session, listSessions?: () => Promise<ChatSession[]>) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return renderWithI18n(
    <QueryClientProvider client={qc}>
      <Harness chat={chat} />
      {listSessions && <SessionList load={listSessions} />}
    </QueryClientProvider>,
  );
}

/** Stands in for the chat list the page keeps loaded. */
function SessionList({ load }: { load: () => Promise<ChatSession[]> }) {
  useQuery({ queryKey: chatKeys.sessions("ws-1"), queryFn: load });
  return null;
}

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
    expect(toast.success).toHaveBeenCalled();
  });

  // The page drops a selected chat the chat list does not include, so opening
  // the new chat before the list is refetched left an empty page (M-498).
  it("opens the new chat only once the chat list includes it", async () => {
    request.mockResolvedValue({
      old_session: { id: "chat-1", status: "archived" },
      new_session: { id: "chat-2", title: "Mika（续 2）", status: "active" },
    });
    let release: () => void = () => {};
    const load = vi
      .fn<() => Promise<ChatSession[]>>()
      .mockResolvedValueOnce([session])
      .mockImplementationOnce(
        () => new Promise((resolve) => (release = () => resolve([{ ...session, id: "chat-2" } as ChatSession]))),
      );
    show(session, load);
    await waitFor(() => expect(load).toHaveBeenCalledTimes(1));
    openMenu();
    fireEvent.click(await screen.findByRole("menuitem", { name: en.iterate.menu }));
    fireEvent.click(await screen.findByRole("button", { name: en.iterate.confirm }));

    await waitFor(() => expect(load).toHaveBeenCalledTimes(2));
    expect(state.setActiveSession).not.toHaveBeenCalled();
    release();
    await waitFor(() => expect(state.setActiveSession).toHaveBeenCalledWith("chat-2"));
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
