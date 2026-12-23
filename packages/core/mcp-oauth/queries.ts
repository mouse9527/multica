// Added by the mouse9527/multica fork: server-hosted OAuth 2.1 MCP (M-230).
// Modified for the mouse9527/multica fork: OAuth as an auth mode of MCP entries (M-269).
// Modified for the mouse9527/multica fork: the connection state a chat message shows (M-1070).

import { queryOptions, useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError } from "../api";
import {
  connectAgentMcpOAuth,
  connectWorkspaceMcpOAuth,
  disconnectAgentMcpOAuth,
  disconnectWorkspaceMcpOAuth,
  listAgentMcpOAuth,
  listWorkspaceMcpOAuth,
} from "./api";
import { isMcpOAuthHostsChanged, type McpOAuthEndpointHosts } from "./types";

export const mcpOAuthKeys = {
  all: (wsId: string) => ["mcp-oauth", wsId] as const,
  agent: (wsId: string, agentId: string) => [...mcpOAuthKeys.all(wsId), "agent", agentId] as const,
  workspace: (wsId: string) => [...mcpOAuthKeys.all(wsId), "workspace"] as const,
};

/**
 * `version` names what decides which entries use OAuth (the caller's digest
 * of the agent's config and bindings): a new one reads the list again.
 */
export function agentMcpOAuthOptions(wsId: string, agentId: string, enabled = true, version = "") {
  return queryOptions({
    queryKey: [...mcpOAuthKeys.agent(wsId, agentId), version] as const,
    queryFn: () => listAgentMcpOAuth(wsId, agentId),
    enabled: enabled && wsId !== "" && agentId !== "",
  });
}

/**
 * The same list for a chat message naming one of the agent's entries. No
 * event says that a connection changed, and it can change in another tab or
 * browser, so it is read again when the message comes into view or the page
 * does. A refusal (not the owner, no such agent) is an answer, not a failure
 * to retry.
 */
export function agentMcpOAuthStatusOptions(wsId: string, agentId: string) {
  return queryOptions({
    queryKey: [...mcpOAuthKeys.agent(wsId, agentId), "status"] as const,
    queryFn: () => listAgentMcpOAuth(wsId, agentId),
    enabled: wsId !== "" && agentId !== "",
    staleTime: 10_000,
    refetchOnMount: true,
    refetchOnWindowFocus: "always",
    retry: (count, error) => count < 1 && !(error instanceof ApiError && error.status >= 400 && error.status < 500),
  });
}

export function workspaceMcpOAuthOptions(wsId: string, enabled = true, version = "") {
  return queryOptions({
    queryKey: [...mcpOAuthKeys.workspace(wsId), version] as const,
    queryFn: () => listWorkspaceMcpOAuth(wsId),
    enabled: enabled && wsId !== "",
  });
}

/**
 * A disconnect, or an entry saved or removed elsewhere, can change what both
 * the agent and the workspace lists show: one workspace connection is shared
 * by all of a user's agents. So every change refreshes every OAuth list of
 * the workspace.
 */
export function useInvalidateMcpOAuth(wsId: string) {
  const qc = useQueryClient();
  return () => qc.invalidateQueries({ queryKey: mcpOAuthKeys.all(wsId) });
}

export function useDisconnectAgentMcpOAuth(wsId: string, agentId: string) {
  const invalidate = useInvalidateMcpOAuth(wsId);
  return useMutation({
    mutationFn: (name: string) => disconnectAgentMcpOAuth(wsId, agentId, name),
    onSettled: invalidate,
  });
}

export function useDisconnectWorkspaceMcpOAuth(wsId: string) {
  const invalidate = useInvalidateMcpOAuth(wsId);
  return useMutation({
    mutationFn: (serverId: string) => disconnectWorkspaceMcpOAuth(wsId, serverId),
    onSettled: invalidate,
  });
}

/**
 * Starts a connect; resolves with the URL to open. Changes nothing cached,
 * except that a refusal because the entry's hosts changed reads the lists
 * again, so the next attempt shows the new ones.
 */
export function useConnectAgentMcpOAuth(wsId: string, agentId: string) {
  const invalidate = useInvalidateMcpOAuth(wsId);
  return useMutation({
    mutationFn: ({ name, returnTo, confirmedHosts }: { name: string; returnTo: string; confirmedHosts: McpOAuthEndpointHosts | null }) =>
      connectAgentMcpOAuth(wsId, agentId, name, returnTo, confirmedHosts),
    onError: (error) => (isMcpOAuthHostsChanged(error) ? invalidate() : undefined),
  });
}

export function useConnectWorkspaceMcpOAuth(wsId: string) {
  const invalidate = useInvalidateMcpOAuth(wsId);
  return useMutation({
    mutationFn: ({ serverId, returnTo, confirmedHosts }: { serverId: string; returnTo: string; confirmedHosts: McpOAuthEndpointHosts | null }) =>
      connectWorkspaceMcpOAuth(wsId, serverId, returnTo, confirmedHosts),
    onError: (error) => (isMcpOAuthHostsChanged(error) ? invalidate() : undefined),
  });
}
