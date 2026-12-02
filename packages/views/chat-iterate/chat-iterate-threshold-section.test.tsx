// Added by the mouse9527/multica fork: workspace chat iteration thresholds (M-425).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { api } from "@multica/core/api";
import type { Workspace } from "@multica/core/types";
import { toast } from "sonner";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { ChatIterateThresholdSection } from "./chat-iterate-threshold-section";

const state = vi.hoisted(() => ({
  flag: true,
  workspace: null as unknown as Workspace,
}));

vi.mock("@multica/core/config", () => ({ useFeatureEnabled: () => state.flag }));
vi.mock("@multica/core/paths", () => ({ useCurrentWorkspace: () => state.workspace }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));
vi.mock("@multica/core/api", async (original) => ({
  ...(await original<typeof import("@multica/core/api")>()),
  api: { listWorkspaces: vi.fn(), updateWorkspace: vi.fn() },
}));

const listWorkspaces = vi.mocked(api.listWorkspaces);
const updateWorkspace = vi.mocked(api.updateWorkspace);

function workspace(settings: Record<string, unknown>): Workspace {
  return { id: "ws-1", name: "Acme", slug: "acme", settings } as unknown as Workspace;
}

function show(canManage = true) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  return renderWithI18n(
    <QueryClientProvider client={qc}>
      <ChatIterateThresholdSection canManage={canManage} />
    </QueryClientProvider>,
  );
}

const superAgentField = () => screen.getByRole("textbox", { name: en.iterate_settings.super_agent });
const chatField = () => screen.getByRole("textbox", { name: en.iterate_settings.chat });
const resetButtons = () => screen.getAllByRole("button", { name: en.iterate_settings.reset });

beforeEach(() => {
  vi.clearAllMocks();
  state.flag = true;
  state.workspace = workspace({ pr_merge_status: "done", chat_iterate_chat_tokens: 500_000 });
  listWorkspaces.mockResolvedValue([state.workspace]);
  updateWorkspace.mockImplementation(async (id, data) => ({ ...state.workspace, id, settings: data.settings }) as Workspace);
});

describe("chat iteration threshold settings", () => {
  it("renders nothing while chat_iterate_v1 is off", () => {
    state.flag = false;
    show();
    expect(screen.queryByText(en.iterate_settings.title)).not.toBeInTheDocument();
    expect(listWorkspaces).not.toHaveBeenCalled();
  });

  it("shows the stored values, empty when unset", () => {
    show();
    expect(superAgentField()).toHaveValue("");
    expect(chatField()).toHaveValue("500000");
    const [superAgentReset, chatReset] = resetButtons();
    expect(superAgentReset).toBeDisabled();
    expect(chatReset).toBeEnabled();
  });

  it("saves a typed value on top of the workspace's latest settings", async () => {
    // Another setting changed on the server since the page loaded: the save
    // must keep it, not the cached copy.
    listWorkspaces.mockResolvedValue([
      workspace({ pr_merge_status: "in_review", co_authored_by_enabled: false, chat_iterate_chat_tokens: 500_000 }),
    ]);
    show();
    fireEvent.change(superAgentField(), { target: { value: "200,000" } });
    fireEvent.blur(superAgentField());

    await waitFor(() => expect(updateWorkspace).toHaveBeenCalledTimes(1));
    expect(listWorkspaces).toHaveBeenCalled();
    expect(updateWorkspace).toHaveBeenCalledWith("ws-1", {
      settings: {
        pr_merge_status: "in_review",
        co_authored_by_enabled: false,
        chat_iterate_chat_tokens: 500_000,
        chat_iterate_super_agent_tokens: 200_000,
      },
    });
  });

  it("refuses a value outside the range without saving", () => {
    show();
    for (const value of ["99999", "800001", "3e5", "lots"]) {
      fireEvent.change(superAgentField(), { target: { value } });
      fireEvent.keyDown(superAgentField(), { key: "Enter" });
      expect(screen.getByRole("alert")).toHaveTextContent("100,000");
    }
    expect(updateWorkspace).not.toHaveBeenCalled();
  });

  it("does not save an unchanged value", () => {
    show();
    fireEvent.blur(chatField());
    expect(updateWorkspace).not.toHaveBeenCalled();
  });

  it("restores the default by removing the key and keeping every other setting", async () => {
    show();
    fireEvent.click(resetButtons()[1]!);
    await waitFor(() => expect(updateWorkspace).toHaveBeenCalledTimes(1));
    expect(updateWorkspace).toHaveBeenCalledWith("ws-1", { settings: { pr_merge_status: "done" } });
  });

  it("clearing the field restores the default too", async () => {
    show();
    fireEvent.change(chatField(), { target: { value: "" } });
    fireEvent.blur(chatField());
    await waitFor(() => expect(updateWorkspace).toHaveBeenCalledWith("ws-1", { settings: { pr_merge_status: "done" } }));
  });

  it("reports a refused save", async () => {
    updateWorkspace.mockRejectedValue(new Error("chat_iterate_chat_tokens must be a whole number"));
    show();
    fireEvent.change(chatField(), { target: { value: "600000" } });
    fireEvent.blur(chatField());
    await waitFor(() => expect(toast.error).toHaveBeenCalled());
  });

  it("keeps showing the stored value when restoring the default fails", async () => {
    updateWorkspace.mockRejectedValue(new Error("network down"));
    show();
    fireEvent.click(resetButtons()[1]!);
    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    await waitFor(() => expect(chatField()).toHaveValue("500000"));
    expect(updateWorkspace).toHaveBeenCalledTimes(1);
  });

  it("is read-only for members who cannot manage the workspace", () => {
    show(false);
    expect(superAgentField()).toBeDisabled();
    expect(chatField()).toBeDisabled();
    for (const button of resetButtons()) expect(button).toBeDisabled();
  });
});
