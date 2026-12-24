// @vitest-environment jsdom
// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ApiClient, setApiInstance } from "@multica/core/api";
import { I18nProvider } from "@multica/core/i18n/react";
import type { Agent, AgentRuntime } from "@multica/core/types";
import enAgents from "../locales/en/agents.json";
import enCommon from "../locales/en/common.json";
import enMcpOAuth from "../locales/en/mcpoauth.json";
import enSettings from "../locales/en/settings.json";
import { McpConfigTab } from "../agents/components/tabs/mcp-config-tab";
import { McpTab } from "../settings/components/mcp-tab";
import { McpServerTools } from "./mcp-server-tools";

vi.mock("@multica/core/paths", async () => ({
  ...(await vi.importActual<typeof import("@multica/core/paths")>("@multica/core/paths")),
  useCurrentWorkspace: () => ({ id: "ws-1", name: "Acme", slug: "acme" }),
}));
vi.mock("@multica/core/permissions", async () => ({
  ...(await vi.importActual<typeof import("@multica/core/permissions")>("@multica/core/permissions")),
  useCurrentMember: () => ({ role: "member", isLoading: false }),
}));
vi.mock("@multica/core/runtimes", async () => ({
  ...(await vi.importActual<typeof import("@multica/core/runtimes")>("@multica/core/runtimes")),
  runtimeCapabilitiesOptions: (runtimeId: string | null) => ({
    queryKey: ["runtime-capabilities", runtimeId],
    queryFn: () => ({ mcpSupported: true, mcpServers: [{ name: "on-machine", transport: "http", enabled: true }] }),
    enabled: Boolean(runtimeId),
  }),
}));

const LIBRARY = "/api/workspaces/ws-1/mcp-servers/srv-1/tools";
const OWN = "/api/agents/agent-1/mcp-tools?name=own";

/** What each path answers; a function is called per request. */
let answers: Record<string, unknown>;
let asked: string[];

const toolRequests = () => asked.filter((path) => path.includes("tools"));

function Shell({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  return (
    <I18nProvider
      locale="en"
      resources={{ en: { agents: enAgents, common: enCommon, mcpoauth: enMcpOAuth, settings: enSettings } }}
    >
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    </I18nProvider>
  );
}

const libraryEntry = { wsId: "ws-1", serverId: "srv-1", version: "v1" };
const renderLibrary = () => render(<McpServerTools name="linear" entry={libraryEntry} />, { wrapper: Shell });
const viewTools = (name: string) => screen.findByRole("button", { name: `View tools: ${name}` });

beforeEach(() => {
  asked = [];
  answers = {};
  setApiInstance(new ApiClient("https://api.example.test"));
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      const path = url.replace("https://api.example.test", "");
      asked.push(path);
      const answer = answers[path];
      const body = typeof answer === "function" ? await answer() : answer;
      return body === undefined ? Response.json({ error: "not found" }, { status: 404 }) : Response.json(body);
    }),
  );
});
afterEach(() => vi.unstubAllGlobals());

describe("McpServerTools", () => {
  it("reads the list only when it is opened, and shows names and descriptions as text", async () => {
    const user = userEvent.setup();
    answers[LIBRARY] = {
      tools: [
        { name: "search", description: "Find <b>things</b> and [links](https://evil.example)" },
        { name: "search", description: "" },
      ],
    };
    renderLibrary();
    const trigger = await viewTools("linear");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(asked).toEqual([]);

    await user.click(trigger);
    expect(await screen.findByText("2 tools")).toBeVisible();
    expect(screen.getAllByText("search")).toHaveLength(2);
    expect(screen.getByText("Find <b>things</b> and [links](https://evil.example)")).toBeVisible();
    expect(screen.queryByRole("link")).toBeNull();
    expect(asked).toEqual([LIBRARY]);
  });

  it("says which texts are hidden, and still counts their tools", async () => {
    answers[LIBRARY] = {
      tools: [
        { name: "", name_withheld: true, description: "Shows the request." },
        { name: "headers", description: "", description_withheld: true },
      ],
    };
    renderLibrary();
    await userEvent.click(await viewTools("linear"));
    expect(await screen.findByText("2 tools")).toBeVisible();
    expect(screen.getByText(enMcpOAuth.tools.name_withheld)).toBeVisible();
    expect(screen.getByText("Shows the request.")).toBeVisible();
    expect(screen.getByText("headers")).toBeVisible();
    expect(screen.getByText(enMcpOAuth.tools.description_withheld)).toBeVisible();
  });

  it("says so when the server has no tools", async () => {
    answers[LIBRARY] = { tools: [] };
    renderLibrary();
    await userEvent.click(await viewTools("linear"));
    expect(await screen.findByText("This server has no tools.")).toBeVisible();
  });

  it("says when the list was read with the viewer's own sign-in", async () => {
    answers[LIBRARY] = { tools: [{ name: "search" }], own_sign_in: true };
    renderLibrary();
    await userEvent.click(await viewTools("linear"));
    expect(await screen.findByText("1 tool · Read with your own sign-in")).toBeVisible();
  });

  it.each(Object.entries(enMcpOAuth.tools.problem).filter(([code]) => code !== "runtime_config"))(
    "explains %s",
    async (code, text) => {
      answers[LIBRARY] = { tools: [], problem: code };
      renderLibrary();
      await userEvent.click(await viewTools("linear"));
      expect(await screen.findByText(text)).toBeVisible();
      expect(screen.queryByText("This server has no tools.")).toBeNull();
    },
  );

  it("has a general text for a reason it does not know, and for a failed request", async () => {
    answers[LIBRARY] = { tools: [], problem: "from_a_newer_server" };
    const { unmount } = renderLibrary();
    await userEvent.click(await viewTools("linear"));
    expect(await screen.findByText(enMcpOAuth.tools.problem.unknown)).toBeVisible();
    unmount();

    answers = {};
    renderLibrary();
    await userEvent.click(await viewTools("linear"));
    expect(await screen.findByText(enMcpOAuth.tools.problem.unknown)).toBeVisible();
  });

  it("reads the list again on Refresh", async () => {
    const user = userEvent.setup();
    answers[LIBRARY] = { tools: [{ name: "search" }] };
    renderLibrary();
    await user.click(await viewTools("linear"));
    await screen.findByText("1 tool");

    answers[LIBRARY] = { tools: [{ name: "search" }, { name: "write" }] };
    await user.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByText("2 tools")).toBeVisible();
    expect(screen.getByText("write")).toBeVisible();
    expect(asked).toEqual([LIBRARY, LIBRARY]);
  });

  it("keeps a list it has read, and tries again after a problem", async () => {
    const user = userEvent.setup();
    answers[LIBRARY] = { tools: [], problem: "unreachable" };
    renderLibrary();
    const trigger = await viewTools("linear");
    const reopen = async (shown: string) => {
      await user.click(trigger);
      await waitFor(() => expect(screen.queryByText(shown)).toBeNull());
      await user.click(trigger);
    };
    await user.click(trigger);
    await screen.findByText(enMcpOAuth.tools.problem.unreachable);

    answers[LIBRARY] = { tools: [{ name: "search" }] };
    await reopen(enMcpOAuth.tools.problem.unreachable);
    await screen.findByText("1 tool");
    expect(asked).toHaveLength(2);

    await reopen("1 tool");
    await screen.findByText("1 tool");
    expect(asked).toHaveLength(2);
  });
});

const server = { id: "srv-1", workspace_id: "ws-1", transport: "http", created_at: "", updated_at: "v1" };

describe("the MCP pages", () => {
  it("offers the tools of each workspace server to a member", async () => {
    answers["/api/workspaces/ws-1/mcp-servers"] = [
      { ...server, name: "linear" },
      { ...server, id: "srv-2", name: "local-tool", transport: "stdio" },
    ];
    answers[LIBRARY] = { tools: [{ name: "search" }] };
    render(<McpTab />, { wrapper: Shell });

    expect(await viewTools("local-tool")).toBeVisible();
    expect(toolRequests()).toEqual([]);
    await userEvent.click(await viewTools("linear"));
    expect(await screen.findByText("search")).toBeVisible();
    expect(toolRequests()).toEqual([LIBRARY]);
  });

  it("offers the tools of an agent's own and assigned servers, and says why not for the machine's", async () => {
    const user = userEvent.setup();
    answers["/api/agents/agent-1/mcp-servers"] = [{ ...server, name: "shared", enabled: true }];
    answers["/api/workspaces/ws-1/mcp-servers"] = [];
    answers[LIBRARY] = { tools: [{ name: "from-shared" }] };
    answers[OWN] = { tools: [{ name: "from-own" }] };
    const agent = {
      id: "agent-1",
      workspace_id: "ws-1",
      name: "Agent",
      owner_id: "user-1",
      mcp_config: { mcpServers: { own: { url: "https://mcp.example.com/mcp" } } },
    } as unknown as Agent;
    const runtime = {
      id: "runtime-1",
      workspace_id: "ws-1",
      name: "Mac",
      runtime_mode: "local",
      provider: "claude",
      status: "online",
      owner_id: "user-1",
      visibility: "private",
    } as unknown as AgentRuntime;
    render(<McpConfigTab agent={agent} runtime={runtime} currentUserId="user-1" onSave={vi.fn()} />, {
      wrapper: Shell,
    });

    await user.click(await viewTools("own"));
    expect(await screen.findByText("from-own")).toBeVisible();
    await user.click(await viewTools("shared"));
    expect(await screen.findByText("from-shared")).toBeVisible();
    const machine = (await screen.findByText("on-machine")).closest("li")!;
    await user.click(within(machine).getByRole("button", { name: "View tools: on-machine" }));
    expect(within(machine).getByText(enMcpOAuth.tools.problem.runtime_config)).toBeVisible();
    expect(toolRequests()).toEqual([OWN, LIBRARY]);
  });
});
