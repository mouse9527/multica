// @vitest-environment jsdom

import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nProvider } from "@multica/core/i18n/react";
import enCommon from "../../locales/en/common.json";
import enSettings from "../../locales/en/settings.json";
import enAgents from "../../locales/en/agents.json";
import enLayout from "../../locales/en/layout.json";

const mockCreate = vi.hoisted(() => vi.fn());
const mockUpdate = vi.hoisted(() => vi.fn());
const mockDelete = vi.hoisted(() => vi.fn());
// mouse9527/multica fork (M-535): the saved entry the edit dialog opens on.
const mockGetConfig = vi.hoisted(() => vi.fn());
const mockToastError = vi.hoisted(() => vi.fn());

const server = (over: Record<string, unknown>) => ({
  id: "srv-1",
  workspace_id: "workspace-1",
  name: "linear",
  transport: "http",
  created_at: "2026-08-14T00:00:00Z",
  updated_at: "2026-08-14T00:00:00Z",
  ...over,
});

const data = vi.hoisted(() => ({
  servers: [] as Array<Record<string, unknown>>,
  isLoading: false,
  role: "owner" as "owner" | "admin" | "member",
  pluginsEnabled: false,
}));

vi.mock("@tanstack/react-query", () => ({
  queryOptions: <T,>(options: T) => options,
  useQuery: () => ({ data: data.servers, isLoading: data.isLoading }),
  // mouse9527/multica fork: the OAuth client secret hooks (M-295) take the client.
  useQueryClient: () => ({
    invalidateQueries: vi.fn(),
    fetchQuery: (options: { queryFn?: () => unknown }) => options.queryFn?.(),
  }),
}));

vi.mock("@multica/core/workspace/mcp-server-config", () => ({
  WorkspaceMcpServerConfigError: class WorkspaceMcpServerConfigError extends Error {},
  workspaceMcpServerConfigOptions: (wsId: string, serverId: string) => ({
    queryKey: ["workspaces", wsId, "mcp-servers", serverId, "config"],
    queryFn: () => mockGetConfig(wsId, serverId),
  }),
}));

vi.mock("@multica/core/workspace/queries", () => ({
  workspaceMcpServersOptions: () => ({ queryKey: ["workspaces", "workspace-1", "mcp-servers"] }),
  memberListOptions: () => ({ queryKey: ["workspaces", "workspace-1", "members"] }),
}));

vi.mock("@multica/core/workspace/mutations", () => ({
  useCreateWorkspaceMcpServer: () => ({ mutateAsync: mockCreate, isPending: false }),
  useUpdateWorkspaceMcpServer: () => ({ mutateAsync: mockUpdate, isPending: false }),
  useDeleteWorkspaceMcpServer: () => ({ mutateAsync: mockDelete, isPending: false }),
}));

vi.mock("@multica/core/paths", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@multica/core/paths")>();
  return {
    ...actual,
    useCurrentWorkspace: () => ({ id: "workspace-1", name: "Acme", slug: "acme" }),
  };
});

vi.mock("@multica/core/permissions", () => ({
  useCurrentMember: () => ({ role: data.role, isLoading: false }),
}));

vi.mock("@multica/core/config", async () => {
  const actual = await vi.importActual<typeof import("@multica/core/config")>(
    "@multica/core/config",
  );
  return {
    ...actual,
    useFeatureEnabled: () => data.pluginsEnabled,
  };
});

vi.mock("../../navigation", () => ({
  useOptionalNavigation: () => null,
  AppLink: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: mockToastError } }));

import { McpTab } from "./mcp-tab";

const TEST_RESOURCES = {
  en: { common: enCommon, settings: enSettings, agents: enAgents, layout: enLayout },
};

function Wrapper({ children }: { children: ReactNode }) {
  return (
    <I18nProvider locale="en" resources={TEST_RESOURCES}>
      {children}
    </I18nProvider>
  );
}

const LINEAR_CONFIG = {
  type: "http",
  url: "https://linear.example/mcp",
  headers: { Authorization: "Bearer sk-live-linear" },
  timeout: 30,
};
const LOCAL_TOOL_CONFIG = {
  command: "local-tool",
  args: ["--stdio"],
  env: { API_KEY: "sk-live-local" },
};
const SAVED_CONFIGS: Record<string, Record<string, unknown>> = {
  "srv-1": LINEAR_CONFIG,
  "srv-2": LOCAL_TOOL_CONFIG,
};

describe("McpTab", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    data.role = "owner";
    data.isLoading = false;
    data.pluginsEnabled = false;
    data.servers = [
      server({ id: "srv-1", name: "linear", transport: "http" }),
      server({ id: "srv-2", name: "local-tool", transport: "stdio" }),
    ];
    mockCreate.mockResolvedValue({});
    mockUpdate.mockResolvedValue({});
    mockDelete.mockResolvedValue({});
    mockGetConfig.mockImplementation(async (_wsId: string, serverId: string) => {
      const config = SAVED_CONFIGS[serverId];
      if (config === undefined) throw new Error("MCP server not found");
      return { id: serverId, name: "", transport: "", config };
    });
  });

  it("renders row skeletons instead of a spinner while loading", () => {
    data.isLoading = true;
    render(<McpTab />, { wrapper: Wrapper });

    const skeleton = screen.getByRole("status", { name: enSettings.mcp.servers_title });
    expect(skeleton).toHaveAttribute("aria-busy", "true");
    expect(skeleton.querySelectorAll("li")).toHaveLength(2);
    expect(skeleton.querySelector(".animate-spin")).toBeNull();
  });

  it("shows each transport as visible text beside its labeled icon", async () => {
    const user = userEvent.setup();
    data.servers[1] = server({ id: "srv-2", name: "local-tool", transport: "stdio", enabled: false });
    render(<McpTab />, { wrapper: Wrapper });

    expect(screen.getByText("linear")).toBeInTheDocument();
    expect(screen.getByLabelText("Streamable HTTP")).toBeInTheDocument();
    expect(screen.getByText("local-tool")).toBeInTheDocument();
    expect(screen.getByLabelText("STDIO")).toBeInTheDocument();
    expect(screen.getByText("Streamable HTTP")).toBeVisible();
    expect(screen.getByText("STDIO")).toBeVisible();
    expect(screen.getByText("Disabled")).toBeVisible();
    const editButton = screen.getByRole("button", {
      name: "Edit configuration linear",
    });
    expect(editButton).toHaveTextContent(/^$/);
    await user.hover(editButton);
    expect(await screen.findByText("Edit configuration", { exact: true })).toBeVisible();
  });

  it("adds a server to the library", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    await user.type(screen.getByLabelText("Server name"), "github");
    // The shared dialog defaults to the STDIO transport.
    await user.type(screen.getByLabelText("Command"), "github-mcp");
    await user.click(screen.getByRole("button", { name: "Add argument" }));
    await user.type(screen.getByLabelText("Startup arguments 1"), "   ");
    await user.click(screen.getByRole("button", { name: "Add argument" }));
    await user.type(screen.getByLabelText("Startup arguments 2"), "--stdio");
    await user.click(
      screen.getByRole("button", { name: "Add environment variable" }),
    );
    await user.type(
      screen.getByLabelText("Environment variables: Variable name 1"),
      "EMPTY_VALUE",
    );
    await user.type(
      screen.getByLabelText("Environment variables: Value 1"),
      "   ",
    );
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() =>
      expect(mockCreate).toHaveBeenCalledWith(
        expect.objectContaining({ name: "github" }),
      ),
    );
    // Every added row is explicit user input. Whitespace and empty values can
    // carry meaning for process arguments and environment variables.
    const call = mockCreate.mock.calls[0]![0] as { config: Record<string, unknown> };
    expect(call.config).toEqual({
      command: "github-mcp",
      args: ["   ", "--stdio"],
      env: { EMPTY_VALUE: "   " },
    });
  });

  it("opens a new shared dialog without displaying validation errors", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));

    expect(screen.getByLabelText("Server name")).not.toHaveAttribute("aria-invalid");
    expect(screen.getByLabelText("Command")).not.toHaveAttribute("aria-invalid");
    expect(screen.queryByText("Enter a server name.")).toBeNull();
    expect(screen.queryByText(/Enter the command used/)).toBeNull();
  });

  it("waits for an explicit save attempt before showing inline validation", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    const nameInput = screen.getByLabelText("Server name");
    await user.click(nameInput);
    await user.tab();

    expect(screen.queryByRole("alert")).toBeNull();
    expect(nameInput).not.toHaveAttribute("aria-invalid");

    await user.click(screen.getByRole("button", { name: "Add" }));

    const error = screen.getByText("Enter a server name.");
    expect(error).toHaveTextContent("Enter a server name.");
    expect(nameInput).toHaveAttribute("aria-describedby", error.id);
    expect(error.parentElement).toBe(nameInput.parentElement);
    expect(nameInput).toHaveFocus();
  });

  it("focuses the missing connection field after a save attempt", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    await user.type(screen.getByLabelText("Server name"), "github");
    await user.click(screen.getByRole("button", { name: "Add" }));

    expect(screen.getByLabelText("Command")).toHaveFocus();
    expect(
      screen.getByText("Enter the command used to launch this server."),
    ).toBeInTheDocument();
  });

  it("focuses a missing URL and clears the error when transport changes", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    await user.type(screen.getByLabelText("Server name"), "remote");
    await user.click(screen.getByRole("button", { name: /^Streamable HTTP/ }));
    await user.click(screen.getByRole("button", { name: "Add" }));

    const urlInput = screen.getByLabelText("Server URL");
    expect(urlInput).toHaveFocus();
    expect(screen.getByText("Enter the MCP server URL.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /^STDIO/ }));
    expect(screen.queryByText("Enter the MCP server URL.")).toBeNull();
    expect(screen.getByLabelText("Command")).not.toHaveAttribute("aria-invalid");
  });

  it.each([
    ["invalid name", "Use only letters, numbers, hyphens, and underscores."],
    ["linear", "A server with this name already exists."],
  ])("rejects the server name %s with its precise inline error", async (name, message) => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    const nameInput = screen.getByLabelText("Server name");
    await user.type(nameInput, name);
    await user.type(screen.getByLabelText("Command"), "tool");
    await user.click(screen.getByRole("button", { name: "Add" }));

    const error = screen.getByText(message);
    expect(nameInput).toHaveFocus();
    expect(nameInput).toHaveAttribute("aria-describedby", error.id);
    expect(mockCreate).not.toHaveBeenCalled();
  });

  it.each([
    ["[]", "The server configuration must be a JSON object."],
    ["{}", "The server configuration must include a command or URL."],
  ])("rejects semantic JSON error for %s", async (json, message) => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    await user.type(screen.getByLabelText("Server name"), "github");
    await user.click(screen.getByRole("tab", { name: "JSON" }));
    const jsonInput = screen.getByLabelText("MCP server JSON configuration");
    fireEvent.change(jsonInput, { target: { value: json } });
    await user.click(screen.getByRole("button", { name: "Add" }));

    const error = screen.getByText(message);
    expect(jsonInput).toHaveFocus();
    expect(jsonInput).toHaveAttribute("aria-describedby", error.id);
    expect(mockCreate).not.toHaveBeenCalled();
  });

  it("keeps the footer outside the scroll area and caps the dialog to the viewport", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    const expectStableDialogLayout = () => {
      const dialog = screen.getByRole("dialog");
      const scrollArea = dialog.querySelector<HTMLElement>(
        '[data-slot="mcp-dialog-scroll-area"]',
      );
      const footer = dialog.querySelector<HTMLElement>(
        '[data-slot="mcp-dialog-footer"]',
      );
      const submit = screen.getByRole("button", { name: "Add" });

      expect(dialog).toHaveClass("flex", "max-h-[88%]", "flex-col");
      expect(scrollArea).toHaveClass("overflow-y-auto");
      expect(scrollArea).not.toContainElement(footer);
      expect(footer).toHaveClass("shrink-0", "border-t", "bg-muted/30");
      expect(submit).toHaveAttribute("form", scrollArea?.id);
    };

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    expectStableDialogLayout();

    await user.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    await user.click(screen.getByRole("button", { name: /Add server/ }));
    expectStableDialogLayout();
  });

  it("renames a library server inline without replacing its config", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(
      screen.getAllByRole("button", { name: /Rename server/ })[0]!,
    );

    const nameInput = screen.getByRole("textbox", { name: "Rename server" });
    expect(nameInput).toHaveValue("linear");
    expect(screen.queryByRole("dialog")).toBeNull();

    await user.clear(nameInput);
    await user.type(nameInput, "linear-v2");
    await user.click(screen.getByRole("button", { name: "Save name" }));

    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({
        serverId: "srv-1",
        name: "linear-v2",
      }),
    );
    expect(mockCreate).not.toHaveBeenCalled();
  });

  it("validates every inline rename branch and cancels a no-op", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(
      screen.getAllByRole("button", { name: /Rename server/ })[1]!,
    );
    const nameInput = screen.getByRole("textbox", { name: "Rename server" });

    await user.clear(nameInput);
    await user.click(screen.getByRole("button", { name: "Save name" }));
    expect(screen.getByText("Enter a server name.")).toBeInTheDocument();
    expect(nameInput).toHaveAttribute("aria-invalid", "true");

    await user.type(nameInput, "bad name");
    await user.click(screen.getByRole("button", { name: "Save name" }));
    expect(
      screen.getByText("Use only letters, numbers, hyphens, and underscores."),
    ).toBeInTheDocument();

    await user.clear(nameInput);
    await user.type(nameInput, "linear");
    await user.click(screen.getByRole("button", { name: "Save name" }));

    expect(
      screen.getByText("A server with this name already exists."),
    ).toBeInTheDocument();
    expect(nameInput).toHaveAttribute("aria-invalid", "true");
    expect(mockUpdate).not.toHaveBeenCalled();

    await user.clear(nameInput);
    await user.type(nameInput, "local-tool");
    await user.click(screen.getByRole("button", { name: "Save name" }));
    expect(screen.queryByRole("textbox", { name: "Rename server" })).toBeNull();
    expect(mockUpdate).not.toHaveBeenCalled();
  });

  it.each([
    { reason: "an API error", error: new Error("Rename failed"), message: "Rename failed" },
    { reason: "an empty error", error: new Error(""), message: "Could not rename the shared MCP server" },
    { reason: "a non-Error rejection", error: null, message: "Could not rename the shared MCP server" },
  ])("keeps inline rename open after $reason", async ({ error, message }) => {
    const user = userEvent.setup();
    mockUpdate.mockRejectedValueOnce(error);
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(
      screen.getAllByRole("button", { name: /Rename server/ })[0]!,
    );
    const nameInput = screen.getByRole("textbox", { name: "Rename server" });
    await user.clear(nameInput);
    await user.type(nameInput, "linear-v2");
    await user.click(screen.getByRole("button", { name: "Save name" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(nameInput).toHaveValue("linear-v2");
    expect(nameInput).not.toBeDisabled();
  });

  it("blocks competing library actions while an inline rename is pending", async () => {
    const user = userEvent.setup();
    let finishRename!: () => void;
    mockUpdate.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishRename = () => resolve({});
        }),
    );
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(
      screen.getAllByRole("button", { name: /Rename server/ })[0]!,
    );
    const nameInput = screen.getByRole("textbox", { name: "Rename server" });
    await user.clear(nameInput);
    await user.type(nameInput, "linear-v2");
    await user.click(screen.getByRole("button", { name: "Save name" }));

    await waitFor(() => expect(mockUpdate).toHaveBeenCalledOnce());
    expect(nameInput).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save name" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Cancel rename" })).toBeDisabled();
    expect(screen.getByRole("button", { name: /Add server/ })).toBeDisabled();

    finishRename();
    await waitFor(() =>
      expect(screen.queryByRole("textbox", { name: "Rename server" })).toBeNull(),
    );
  });

  it("keeps an in-progress edit when the settings page rerenders", async () => {
    const user = userEvent.setup();
    const view = render(<McpTab />, { wrapper: Wrapper });

    await user.click(
      screen.getAllByRole("button", {
        name: /^Edit configuration /,
      })[0]!,
    );
    const urlInput = await screen.findByLabelText("Server URL");
    await user.clear(urlInput);
    await user.type(urlInput, "https://draft.example/mcp");

    view.rerender(<McpTab />);

    expect(urlInput).toHaveValue("https://draft.example/mcp");
  });

  // mouse9527/multica fork (M-535): editing opens on the saved entry,
  // credentials in clear, and fields left alone are saved back unchanged.
  it("opens the editor on the saved HTTP entry, credentials included", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));

    expect(mockGetConfig).toHaveBeenCalledWith("workspace-1", "srv-1");
    expect(
      await screen.findByRole("heading", { name: "Edit configuration for linear" }),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Server name")).toBeNull();
    expect(screen.getByRole("button", { name: /^Streamable HTTP/ })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    expect(screen.getByLabelText("Server URL")).toHaveValue("https://linear.example/mcp");
    expect(screen.getByLabelText("HTTP headers: Header name 1")).toHaveValue("Authorization");
    expect(screen.getByLabelText("HTTP headers: Value 1")).toHaveValue("Bearer sk-live-linear");
  });

  it("opens the editor on the saved STDIO entry, environment values included", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration local-tool" }));

    expect(await screen.findByLabelText("Command")).toHaveValue("local-tool");
    expect(screen.getByLabelText("Startup arguments 1")).toHaveValue("--stdio");
    expect(screen.getByLabelText("Environment variables: Variable name 1")).toHaveValue("API_KEY");
    expect(screen.getByLabelText("Environment variables: Value 1")).toHaveValue("sk-live-local");
  });

  it.each([
    ["linear", "srv-1", LINEAR_CONFIG],
    ["local-tool", "srv-2", LOCAL_TOOL_CONFIG],
  ])("saves an unchanged %s entry back exactly as it was", async (name, serverId, saved) => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: `Edit configuration ${name}` }));
    await user.click(await screen.findByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({ serverId, config: saved }),
    );
    expect(mockCreate).not.toHaveBeenCalled();
  });

  it("keeps every field it was not asked to change", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));
    const urlInput = await screen.findByLabelText("Server URL");
    await user.clear(urlInput);
    await user.type(urlInput, "https://linear-v2.example/mcp");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({
        serverId: "srv-1",
        config: { ...LINEAR_CONFIG, url: "https://linear-v2.example/mcp" },
      }),
    );
  });

  it("opens an entry the form cannot express in JSON, verbatim", async () => {
    const user = userEvent.setup();
    const sse = { type: "sse", url: "https://sse.example/mcp", headers: { "X-Key": "k-sse" } };
    data.servers = [server({ id: "srv-sse", name: "streamy", transport: "sse" })];
    mockGetConfig.mockResolvedValue({ id: "srv-sse", name: "streamy", transport: "sse", config: sse });
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration streamy" }));

    const jsonInput = await screen.findByLabelText("MCP server JSON configuration");
    expect(JSON.parse((jsonInput as HTMLTextAreaElement).value)).toEqual(sse);
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({ serverId: "srv-sse", config: sse }),
    );
  });

  // A failed read never falls back to a blank form: saving one would replace
  // the entry with only what was typed into it.
  it.each([
    ["the server refuses", new Error("insufficient permissions"), "insufficient permissions"],
    ["the entry is gone", new Error("MCP server not found"), "MCP server not found"],
    ["the response is unreadable", "config-error", "Could not load the saved configuration"],
  ])("does not open the editor when %s", async (_case, failure, message) => {
    const user = userEvent.setup();
    const { WorkspaceMcpServerConfigError } = await import(
      "@multica/core/workspace/mcp-server-config"
    );
    mockGetConfig.mockRejectedValue(
      failure === "config-error" ? new WorkspaceMcpServerConfigError() : failure,
    );
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));

    await waitFor(() => expect(mockToastError).toHaveBeenCalledWith(message));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(mockUpdate).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Edit configuration linear" })).not.toBeDisabled();
  });

  // Saved entries spelled differently from the form's own output keep their
  // spelling: the type, the `environment` key, an argv command, empty maps.
  it.each([
    [
      "a streamable-http entry",
      { type: "streamable-http", url: "https://a.example/mcp", headers: { "X-Key": "k" } },
    ],
    [
      "an entry without a type",
      { url: "https://a.example/mcp" },
    ],
    [
      "an entry with an `environment` map",
      { command: "tool", args: ["--stdio"], environment: { API_KEY: "sk-env" } },
    ],
    [
      "an argv-command local entry",
      { type: "local", command: ["npx", "-y", "tool"], environment: { API_KEY: "sk-env" } },
    ],
    [
      "a stdio entry with empty lists and maps",
      { type: "stdio", command: "tool", args: [], env: {} },
    ],
  ])("saves %s back unchanged", async (_case, saved) => {
    const user = userEvent.setup();
    mockGetConfig.mockResolvedValue({ id: "srv-1", name: "linear", transport: "", config: saved });
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));
    await screen.findByRole("heading", { name: "Edit configuration for linear" });
    expect(screen.queryByLabelText("MCP server JSON configuration")).toBeNull();
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({ serverId: "srv-1", config: saved }),
    );
  });

  it("keeps a streamable-http type when only the URL changes", async () => {
    const user = userEvent.setup();
    const saved = { type: "streamable-http", url: "https://a.example/mcp", headers: { "X-Key": "k" } };
    mockGetConfig.mockResolvedValue({ id: "srv-1", name: "linear", transport: "http", config: saved });
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));
    const urlInput = await screen.findByLabelText("Server URL");
    await user.clear(urlInput);
    await user.type(urlInput, "https://b.example/mcp");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({
        serverId: "srv-1",
        config: { ...saved, url: "https://b.example/mcp" },
      }),
    );
  });

  it("shows the saved spelling when switching to JSON", async () => {
    const user = userEvent.setup();
    const saved = { type: "local", command: ["npx", "tool"], environment: { API_KEY: "sk-env" } };
    mockGetConfig.mockResolvedValue({ id: "srv-2", name: "local-tool", transport: "stdio", config: saved });
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration local-tool" }));
    await screen.findByLabelText("Command");
    await user.click(screen.getByRole("tab", { name: "JSON" }));

    const jsonInput = screen.getByLabelText("MCP server JSON configuration") as HTMLTextAreaElement;
    expect(JSON.parse(jsonInput.value)).toEqual(saved);
  });

  // Values the form cannot show leave the entry to the JSON editor rather than
  // being dropped on save, and the visual editor stays unavailable for them.
  it.each([
    [
      "environment values on an HTTP entry",
      {
        type: "http",
        url: "https://linear.example/mcp",
        headers: { Authorization: "Bearer sk-live-linear" },
        env: { API_KEY: "k-1" },
        timeout: 30,
      },
    ],
    [
      "a URL and headers on a STDIO entry",
      { command: "tool", url: "https://a.example/mcp", headers: { "X-Key": "k" } },
    ],
    ["untrimmed values", { command: " tool ", env: { " KEY": "v" } }],
    ["a non-string header", { type: "http", url: "https://a.example/mcp", headers: { "X-Retries": 3 } }],
    ["a non-string argument", { command: "tool", args: ["--port", 8080] }],
    ["both environment spellings", { command: "tool", env: { A: "1" }, environment: { B: "2" } }],
  ])("opens an entry with %s in JSON", async (_case, saved) => {
    const user = userEvent.setup();
    mockGetConfig.mockResolvedValue({ id: "srv-1", name: "linear", transport: "", config: saved });
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));

    const jsonInput = (await screen.findByLabelText(
      "MCP server JSON configuration",
    )) as HTMLTextAreaElement;
    expect(JSON.parse(jsonInput.value)).toEqual(saved);
    expect(screen.getByRole("tab", { name: "Visual editor" })).toHaveAttribute(
      "aria-disabled",
      "true",
    );
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({ serverId: "srv-1", config: saved }),
    );
  });

  // A JSON draft is held to the same rule as a saved entry: one the form would
  // drop or respell stays in JSON, so a field just typed there is saved.
  it("keeps a JSON draft the form cannot hold in JSON and saves its new fields", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));
    await screen.findByLabelText("Server URL");
    await user.click(screen.getByRole("tab", { name: "JSON" }));
    const draft = { ...LINEAR_CONFIG, env: { API_KEY: "k-new" } };
    fireEvent.change(screen.getByLabelText("MCP server JSON configuration"), {
      target: { value: JSON.stringify(draft) },
    });

    const visual = screen.getByRole("tab", { name: "Visual editor" });
    expect(visual).toHaveAttribute("aria-disabled", "true");
    await user.click(visual);
    expect(screen.getByRole("tab", { name: "JSON" })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByLabelText("Server URL")).toBeNull();

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({ serverId: "srv-1", config: draft }),
    );
  });

  it("returns a JSON draft the form can hold to the form, edits included", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(screen.getByRole("button", { name: "Edit configuration linear" }));
    await screen.findByLabelText("Server URL");
    await user.click(screen.getByRole("tab", { name: "JSON" }));
    const draft = { ...LINEAR_CONFIG, url: "https://draft.example/mcp" };
    fireEvent.change(screen.getByLabelText("MCP server JSON configuration"), {
      target: { value: JSON.stringify(draft) },
    });

    const visual = screen.getByRole("tab", { name: "Visual editor" });
    expect(visual).toHaveAttribute("aria-disabled", "false");
    await user.click(visual);
    expect(screen.getByLabelText("Server URL")).toHaveValue("https://draft.example/mcp");

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith({ serverId: "srv-1", config: draft }),
    );
  });

  it("removes a server after confirmation", async () => {
    const user = userEvent.setup();
    render(<McpTab />, { wrapper: Wrapper });

    await user.click(
      screen.getAllByRole("button", { name: /Remove server/ })[0]!,
    );
    await user.click(screen.getByRole("button", { name: "Remove" }));

    await waitFor(() => expect(mockDelete).toHaveBeenCalledWith("srv-1"));
  });

  it("hides every write affordance from a plain member", () => {
    data.role = "member";
    render(<McpTab />, { wrapper: Wrapper });

    // The inventory itself stays visible — it carries no credential material.
    expect(screen.getByText("linear")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Add server/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /Rename server/ })).toBeNull();
    expect(
      screen.queryByRole("button", { name: /^Edit configuration / }),
    ).toBeNull();
    expect(mockGetConfig).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: /Remove server/ })).toBeNull();
    expect(
      screen.getByText(/Only workspace owners and admins/),
    ).toBeInTheDocument();
  });

  it("says how many agents use each server, when the server reports it", () => {
    data.servers = [
      server({ id: "s1", name: "sentry", agent_count: 3 }),
      server({ id: "s2", name: "figma", agent_count: 0 }),
      server({ id: "s3", name: "legacy" }),
    ];
    render(<McpTab />, { wrapper: Wrapper });

    expect(screen.getByText(/Used by 3 agents/)).toBeInTheDocument();
    expect(screen.getByText(/Not assigned to any agent/)).toBeInTheDocument();
    // An older server omits the count; say nothing rather than "0".
    expect(screen.getAllByText(/Used by|Not assigned/)).toHaveLength(2);
  });

  it("renders an empty state when the library is empty", () => {
    data.servers = [];
    render(<McpTab />, { wrapper: Wrapper });

    expect(screen.getByText("No shared MCP servers")).toBeInTheDocument();
  });

  it("survives a payload that is not an array", () => {
    // Backend drift: the schema defaults the list to [], but the component
    // must not crash if it ever arrives undefined.
    data.servers = undefined as unknown as typeof data.servers;
    render(<McpTab />, { wrapper: Wrapper });

    expect(screen.getByText("No shared MCP servers")).toBeInTheDocument();
  });

  it("keeps the current-page pill single-line inside ToolSourcesOverview", () => {
    data.servers = [];
    data.pluginsEnabled = true;
    render(<McpTab />, { wrapper: Wrapper });

    const pill = screen.getByText("This page");
    expect(pill).toHaveClass("shrink-0", "whitespace-nowrap");
  });
});
