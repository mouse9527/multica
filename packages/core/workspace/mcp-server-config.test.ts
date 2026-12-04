// @vitest-environment node
// Added by the mouse9527/multica fork: read back a workspace MCP entry for editing (M-535).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import { getWorkspaceMcpServerConfig } from "./mcp-server-config";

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

  it("answers null when the backend has no such endpoint", async () => {
    serve(404, { error: "not found" });

    await expect(getWorkspaceMcpServerConfig("ws-1", "srv-1")).resolves.toBeNull();
  });

  it("rethrows any other failure", async () => {
    serve(403, { error: "insufficient permissions" });

    await expect(getWorkspaceMcpServerConfig("ws-1", "srv-1")).rejects.toThrow();
  });

  it("falls back to an empty config when the payload is malformed", async () => {
    serve(200, { id: "srv-1", name: "linear", transport: "http", config: "oops" });

    const result = await getWorkspaceMcpServerConfig("ws-1", "srv-1");
    expect(result?.config).toEqual({});
  });
});
