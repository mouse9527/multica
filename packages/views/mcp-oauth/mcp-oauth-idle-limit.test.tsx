// @vitest-environment jsdom
// Added by the mouse9527/multica fork: idle limit of an OAuth MCP entry (M-1063).

import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { toast } from "sonner";
import { configStore } from "@multica/core/config";
import type { Agent } from "@multica/core/types";
import { I18nProvider } from "@multica/core/i18n/react";
import enMcpOAuth from "../locales/en/mcpoauth.json";
import { useAgentMcpOAuthIdleLimit, useWorkspaceMcpOAuthIdleLimit } from "./mcp-oauth-idle-limit";

const saveAgent = vi.hoisted(() => vi.fn());
const saveWorkspace = vi.hoisted(() => vi.fn());

vi.mock("@multica/core/mcp-oauth", async () => {
  const actual = await vi.importActual<typeof import("@multica/core/mcp-oauth")>("@multica/core/mcp-oauth");
  return {
    ...actual,
    agentMcpOAuthOptions: (wsId: string, agentId: string, enabled: boolean, version: string) => ({
      queryKey: ["mcp-oauth", wsId, "agent", agentId, version],
      queryFn: () =>
        Promise.resolve({
          available: true,
          can_connect: true,
          servers: [
            // A bound workspace entry of the same name is not the agent's own.
            { name: "gateway", source: "workspace", idle_limit_seconds: 3600 },
            { name: "gateway", source: "agent", idle_limit_seconds: 28800 },
          ],
        }),
      enabled,
    }),
    workspaceMcpOAuthOptions: (wsId: string, enabled: boolean, version: string) => ({
      queryKey: ["mcp-oauth", wsId, "workspace", version],
      queryFn: () =>
        Promise.resolve({ available: true, servers: [{ server_id: "srv-1", name: "shared", idle_limit_seconds: 7200 }] }),
      enabled,
    }),
    saveAgentMcpOAuthIdleLimit: saveAgent,
    saveWorkspaceMcpOAuthIdleLimit: saveWorkspace,
  };
});

vi.mock("@multica/core/workspace/queries", () => ({
  agentMcpServersOptions: (agentId: string) => ({
    queryKey: ["agents", agentId, "mcp-servers"],
    queryFn: () => Promise.resolve([]),
  }),
  workspaceMcpServersOptions: (wsId: string) => ({
    queryKey: ["workspaces", wsId, "mcp-servers"],
    queryFn: () => Promise.resolve([{ id: "srv-1", name: "shared" }]),
  }),
}));

vi.mock("sonner", () => ({ toast: { error: vi.fn(), success: vi.fn(), message: vi.fn() } }));

const agent = { id: "agent-1", workspace_id: "ws-1", name: "Helper", mcp_config: {} } as unknown as Agent;

function wrapper({ children }: { children: ReactNode }) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return (
    <I18nProvider locale="en" resources={{ en: { mcpoauth: enMcpOAuth } }}>
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    </I18nProvider>
  );
}

beforeEach(() => {
  vi.clearAllMocks();
  configStore.getState().setFeatureFlags({ mcp_oauth_v1: true, mcp_oauth_keepalive_v1: true });
  saveAgent.mockResolvedValue(undefined);
  saveWorkspace.mockResolvedValue(undefined);
});

describe("idle limit controls", () => {
  it("are absent while the feature is off or the viewer cannot edit", () => {
    expect(renderHook(() => useAgentMcpOAuthIdleLimit(agent, false, "gateway"), { wrapper }).result.current).toBeUndefined();
    configStore.getState().setFeatureFlags({ mcp_oauth_v1: true });
    expect(renderHook(() => useAgentMcpOAuthIdleLimit(agent, true, "gateway"), { wrapper }).result.current).toBeUndefined();
    expect(renderHook(() => useWorkspaceMcpOAuthIdleLimit("ws-1", true, "shared"), { wrapper }).result.current).toBeUndefined();
  });

  it("read and save the limit of the agent's own entry", async () => {
    const { result } = renderHook(() => useAgentMcpOAuthIdleLimit(agent, true, "gateway"), { wrapper });
    await waitFor(() => expect(result.current?.saved).toBe(28800));
    await result.current!.save("gateway", null);
    expect(saveAgent).toHaveBeenCalledWith("ws-1", "agent-1", "gateway", null);
  });

  it("find a workspace entry by name to save it", async () => {
    const { result } = renderHook(() => useWorkspaceMcpOAuthIdleLimit("ws-1", true, "shared"), { wrapper });
    await waitFor(() => expect(result.current?.saved).toBe(7200));
    await result.current!.save("shared", 1800);
    expect(saveWorkspace).toHaveBeenCalledWith("ws-1", "srv-1", 1800);
  });

  it("say when the limit was not saved, and rethrow", async () => {
    saveAgent.mockRejectedValue(new Error("offline"));
    const { result } = renderHook(() => useAgentMcpOAuthIdleLimit(agent, true, "new"), { wrapper });
    expect(result.current?.saved).toBeNull();
    await expect(result.current!.save("new", 1800)).rejects.toThrow("offline");
    expect(toast.error).toHaveBeenCalledWith("The server was saved, but the refresh token idle limit was not: offline");
  });
});
