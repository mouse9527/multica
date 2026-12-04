// @vitest-environment node
// Added by the mouse9527/multica fork: read back a workspace MCP entry for editing (M-535).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance, setSchemaLogger } from "../api";
import {
  getWorkspaceMcpServerConfig,
  WorkspaceMcpServerConfigError,
} from "./mcp-server-config";

const urls: string[] = [];

function serve(status: number, body: unknown) {
  urls.length = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      urls.push(url);
      return new Response(JSON.stringify(body), {
        status,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
}

beforeEach(() => setApiInstance(new ApiClient("https://api.example.test")));
afterEach(() => vi.unstubAllGlobals());

describe("getWorkspaceMcpServerConfig", () => {
  it("returns the saved entry, credentials included", async () => {
    const config = {
      type: "http",
      url: "https://linear.example/mcp",
      headers: { Authorization: "Bearer sk-live" },
      timeout: 30,
    };
    serve(200, { id: "srv-1", name: "linear", transport: "http", config });

    await expect(getWorkspaceMcpServerConfig("ws-1", "srv-1")).resolves.toEqual({
      id: "srv-1",
      name: "linear",
      transport: "http",
      config,
    });
    expect(urls).toEqual([
      "https://api.example.test/api/workspaces/ws-1/mcp-servers/srv-1/config",
    ]);
  });

  // A 404 is not "start from blank": saving a blank form would replace the
  // entry with whatever was typed into it.
  it.each([404, 403, 500])("throws on HTTP %i", async (status) => {
    serve(status, { error: "nope" });

    await expect(getWorkspaceMcpServerConfig("ws-1", "srv-1")).rejects.toThrow();
  });

  it.each([
    ["a config that is not an object", { config: "oops" }],
    ["an empty config", { config: {} }],
    ["no config", {}],
    ["a mistyped field beside a full config", { transport: 7, config: { url: "https://x", headers: { Authorization: "Bearer sk-live" } } }],
  ])("rejects %s without logging the response", async (_case, body) => {
    const warn = vi.fn();
    setSchemaLogger({ debug: vi.fn(), info: vi.fn(), warn, error: vi.fn() });
    serve(200, { id: "srv-1", name: "linear", ...body });

    const failure = await getWorkspaceMcpServerConfig("ws-1", "srv-1").catch((e: unknown) => e);
    expect(failure).toBeInstanceOf(WorkspaceMcpServerConfigError);
    expect(String((failure as Error).message)).not.toContain("sk-live");
    expect(warn).not.toHaveBeenCalled();
  });
});
