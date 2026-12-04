// Added by the mouse9527/multica fork: read back a workspace MCP entry for editing (M-535).
//
// The workspace MCP list carries names and transports only. Owners and admins
// can read one entry's saved configuration, credentials included, so the edit
// dialog opens on the current values. The result is fetched when the dialog
// opens and not kept in the query cache.

import { queryOptions } from "@tanstack/react-query";
import { z } from "zod";
import { api } from "../api";
import { workspaceKeys } from "./queries";

export const WorkspaceMcpServerConfigSchema = z.object({
  id: z.string().default(""),
  name: z.string().default(""),
  transport: z.string().default("unknown"),
  // No fallback: the dialog saves what it opened on, so an entry it could not
  // read in full must not open at all.
  config: z
    .record(z.string(), z.unknown())
    .refine((config) => Object.keys(config).length > 0),
});

export type WorkspaceMcpServerConfig = z.infer<typeof WorkspaceMcpServerConfigSchema>;

/** The response could not be read as a saved entry. Carries no response data. */
export class WorkspaceMcpServerConfigError extends Error {
  constructor() {
    super("The saved MCP server configuration could not be read");
    this.name = "WorkspaceMcpServerConfigError";
  }
}

/**
 * The saved entry of one library server. Any failure throws, a 404 included,
 * so the caller never opens an editor that would replace the entry with what
 * it failed to read.
 *
 * Deliberately not `parseWithFallback`: that logs the received payload on a
 * validation failure, and this payload holds the entry's credentials.
 */
export async function getWorkspaceMcpServerConfig(
  wsId: string,
  serverId: string,
): Promise<WorkspaceMcpServerConfig> {
  const raw = await api.request(
    `/api/workspaces/${encodeURIComponent(wsId)}/mcp-servers/${encodeURIComponent(serverId)}/config`,
  );
  const parsed = WorkspaceMcpServerConfigSchema.safeParse(raw);
  if (!parsed.success) throw new WorkspaceMcpServerConfigError();
  return parsed.data;
}

/** Always fetched fresh and dropped from the cache once nothing reads it. */
export function workspaceMcpServerConfigOptions(wsId: string, serverId: string) {
  return queryOptions({
    queryKey: [...workspaceKeys.mcpServers(wsId), serverId, "config"] as const,
    queryFn: () => getWorkspaceMcpServerConfig(wsId, serverId),
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}
