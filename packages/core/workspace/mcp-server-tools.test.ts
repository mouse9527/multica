// @vitest-environment node
// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { mcpOAuthKeys } from "../mcp-oauth";
import { listMcpServerTools, mcpServerToolsOptions } from "./mcp-server-tools";

const calls: { url: string; headers: unknown }[] = [];

function serve(status: number, body: unknown) {
  calls.length = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      calls.push({ url, headers: init.headers });
      return Response.json(body, { status });
    }),
  );
}

const library = { wsId: "ws-1", serverId: "srv-1", version: "v1" };
const own = { wsId: "ws-1", agentId: "agent-1", name: "old name", version: "v1" };

beforeEach(() => setApiInstance(new ApiClient("https://api.example.test")));
afterEach(() => vi.unstubAllGlobals());

describe("listMcpServerTools", () => {
  it("reads a library entry's tools", async () => {
    serve(200, {
      tools: [
        { name: "search", description: "Find things" },
        { name: "", name_withheld: true, description: "", description_withheld: true },
      ],
      own_sign_in: true,
    });

    await expect(listMcpServerTools(library)).resolves.toEqual({
      tools: [
        { name: "search", name_withheld: false, description: "Find things", description_withheld: false },
        { name: "", name_withheld: true, description: "", description_withheld: true },
      ],
      problem: "",
      own_sign_in: true,
    });
    expect(calls).toEqual([
      {
        url: "https://api.example.test/api/workspaces/ws-1/mcp-servers/srv-1/tools",
        headers: expect.objectContaining({ "X-Workspace-ID": "ws-1" }),
      },
    ]);
  });

  it("names an agent's own entry in the query", async () => {
    serve(200, { tools: [], problem: "owner_only" });

    await expect(listMcpServerTools(own)).resolves.toEqual({ tools: [], problem: "owner_only", own_sign_in: false });
    expect(calls[0]?.url).toBe("https://api.example.test/api/agents/agent-1/mcp-tools?name=old%20name");
  });

  it.each([
    ["no tools field", {}],
    ["tools that are not a list", { tools: "search" }],
    ["a tool without a name", { tools: [{ description: "x" }] }],
    ["null", null],
  ])("does not take %s for a server without tools", async (_case, body) => {
    serve(200, body);
    await expect(listMcpServerTools(library)).resolves.toMatchObject({ tools: [], problem: "unknown" });
  });

  it("throws on an HTTP error", async () => {
    serve(404, { error: "MCP server not found" });
    await expect(listMcpServerTools(library)).rejects.toThrow();
  });
});

describe("mcpServerToolsOptions", () => {
  // Connecting and disconnecting invalidate the OAuth keys.
  it("is keyed under the OAuth connections, per entry and version", () => {
    const keys = [library, { ...library, version: "v2" }, own, { ...own, name: "other" }].map(
      (entry) => mcpServerToolsOptions(entry).queryKey,
    );
    for (const key of keys) expect(key.slice(0, 2)).toEqual(mcpOAuthKeys.all("ws-1"));
    expect(new Set(keys.map((key) => JSON.stringify(key))).size).toBe(keys.length);
  });
});
