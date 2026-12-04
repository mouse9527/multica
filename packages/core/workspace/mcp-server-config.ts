// Added by the mouse9527/multica fork: read back a workspace MCP entry for editing (M-535).
//
// The workspace MCP list carries names and transports only. Owners and admins
// can read one entry's saved configuration, credentials included, so the edit
// dialog opens on the current values. The result is fetched when the dialog
// opens and not kept in the query cache.

import { queryOptions } from "@tanstack/react-query";
import { z } from "zod";
import { api, ApiError, parseWithFallback } from "../api";
import { workspaceKeys } from "./queries";

export const WorkspaceMcpServerConfigSchema = z.object({
  id: z.string().default(""),
  name: z.string().default(""),
  transport: z.string().default("unknown"),
  config: z.record(z.string(), z.unknown()).catch({}),
});

export type WorkspaceMcpServerConfig = z.infer<typeof WorkspaceMcpServerConfigSchema>;

/**
 * The saved entry of one library server, or null when the backend has no
 * endpoint for it (a server older than M-535 answers 404 for every id; the
 * caller then falls back to replacing the entry from a blank form).
 */
export async function getWorkspaceMcpServerConfig(
  wsId: string,
  serverId: string,
): Promise<WorkspaceMcpServerConfig | null> {
  let raw: unknown;
  try {
    raw = await api.request(
      `/api/workspaces/${encodeURIComponent(wsId)}/mcp-servers/${encodeURIComponent(serverId)}/config`,
    );
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return null;
    throw err;
  }
  return parseWithFallback(
    raw,
    WorkspaceMcpServerConfigSchema,
    { id: serverId, name: "", transport: "unknown", config: {} },
    { endpoint: "GET /api/workspaces/{id}/mcp-servers/{serverId}/config" },
  );
}

/** Always fetched fresh and dropped from the cache once nothing reads it. */
export function workspaceMcpServerConfigOptions(wsId: string, serverId: string) {
  return queryOptions({
    queryKey: [...workspaceKeys.mcpServers(wsId), serverId, "config"] as const,
    queryFn: () => getWorkspaceMcpServerConfig(wsId, serverId),
    staleTime: 0,
    gcTime: 0,
  });
}
