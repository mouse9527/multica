// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).
//
// The server asks the MCP server when this is called, so it is only called for
// a list someone opened. An entry that uses OAuth is asked with the caller's
// own connection.

import { queryOptions } from "@tanstack/react-query";
import { z } from "zod";
import { api, parseWithFallback } from "../api";
import { scoped } from "../mcp-oauth/api";
import { mcpOAuthKeys } from "../mcp-oauth/queries";

const flag = z.boolean().optional().catch(undefined).transform((v) => v ?? false);
const optionalText = z.string().optional().catch(undefined).transform((v) => v ?? "");

export const McpServerToolsSchema = z.object({
  // The names and descriptions are the MCP server's own text. One that repeats
  // the entry's credentials is withheld: empty, and marked.
  tools: z.array(
    z.object({ name: z.string(), name_withheld: flag, description: optionalText, description_withheld: flag }),
  ),
  /** Why the tools could not be listed (server: mcpTools* codes); empty when they were. */
  problem: optionalText,
  /** Listed with the caller's own OAuth connection. */
  own_sign_in: flag,
});

export type McpServerTools = z.infer<typeof McpServerToolsSchema>;

/**
 * An MCP entry: one of the workspace library, or one of an agent's own.
 * `version` changes when the entry does. It becomes part of a cache key, so it
 * must not hold the entry itself, which can contain secrets.
 */
export type McpServerToolsEntry =
  | { wsId: string; serverId: string; version: string }
  | { wsId: string; agentId: string; name: string; version: string };

/** An answer that cannot be read is a problem, never "no tools". */
const UNREADABLE: McpServerTools = { tools: [], problem: "unknown", own_sign_in: false };

export async function listMcpServerTools(entry: McpServerToolsEntry, signal?: AbortSignal): Promise<McpServerTools> {
  const path =
    "serverId" in entry
      ? `/api/workspaces/${encodeURIComponent(entry.wsId)}/mcp-servers/${encodeURIComponent(entry.serverId)}/tools`
      : `/api/agents/${encodeURIComponent(entry.agentId)}/mcp-tools?name=${encodeURIComponent(entry.name)}`;
  const raw = await api.request(path, scoped(entry.wsId, { signal }));
  return parseWithFallback(raw, McpServerToolsSchema, UNREADABLE, { endpoint: "GET mcp tools" });
}

/**
 * Under the OAuth connections' key, so that connecting and disconnecting also
 * reads an open list again. A list is kept for five minutes; a problem is not,
 * since it may be solved by the time the list is opened again.
 */
export function mcpServerToolsOptions(entry: McpServerToolsEntry) {
  const id = "serverId" in entry ? ["workspace", entry.serverId] : ["agent", entry.agentId, entry.name];
  return queryOptions({
    queryKey: [...mcpOAuthKeys.all(entry.wsId), "tools", ...id, entry.version] as const,
    queryFn: ({ signal }) => listMcpServerTools(entry, signal),
    staleTime: (query) => (query.state.data?.problem === "" ? 5 * 60_000 : 0),
    refetchOnReconnect: false,
    retry: false,
  });
}
