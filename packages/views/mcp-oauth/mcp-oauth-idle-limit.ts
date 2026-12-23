// Added by the mouse9527/multica fork: idle limit of an OAuth MCP entry (M-1063).
//
// How long the authorization server lets a refresh token go unused. The
// server refreshes an idle connection before that. The limit is not part of
// the entry: the entry dialog saves it through its own endpoint once the
// entry is saved, as it does the client secret. These hooks give the two MCP
// pages what the dialog needs for that, or undefined while
// mcp_oauth_keepalive_v1 is off.

import { useQueryClient } from "@tanstack/react-query";
import { useFeatureEnabled } from "@multica/core/config";
import {
  MCP_OAUTH_KEEPALIVE_FLAG,
  saveAgentMcpOAuthIdleLimit,
  saveWorkspaceMcpOAuthIdleLimit,
} from "@multica/core/mcp-oauth";
import type { Agent } from "@multica/core/types";
import { useT } from "../i18n";
import { useMcpOAuthEntryWrite, workspaceMcpServerIdByName } from "./mcp-oauth-client-secret";
import { useAgentMcpOAuthList, useWorkspaceMcpOAuthList } from "./mcp-oauth-rows";

export interface McpOAuthIdleLimitControls {
  /** The limit set for the edited entry, in seconds, or null. */
  saved: number | null;
  /** Saves (or, with null, clears) the limit of the entry under `name`. */
  save: (name: string, seconds: number | null) => Promise<void>;
}

function useIdleLimitWrite(wsId: string) {
  const { t } = useT("mcpoauth");
  return useMcpOAuthEntryWrite(wsId, (error) => t(($) => $.advanced.idle_limit_save_failed, { error }));
}

/** For the agent's own entries, on its MCP tab. `name` is the entry being edited. */
export function useAgentMcpOAuthIdleLimit(
  agent: Agent,
  canEdit: boolean,
  name: string | undefined,
): McpOAuthIdleLimitControls | undefined {
  const enabled = useFeatureEnabled(MCP_OAUTH_KEEPALIVE_FLAG, false) && canEdit;
  const wsId = agent.workspace_id ?? "";
  const list = useAgentMcpOAuthList(agent, enabled);
  const run = useIdleLimitWrite(wsId);
  if (!enabled) return undefined;
  const entry = list.data?.servers?.find((server) => server.source !== "workspace" && server.name === name);
  return {
    saved: entry?.idle_limit_seconds ?? null,
    save: (entryName, seconds) => run(() => saveAgentMcpOAuthIdleLimit(wsId, agent.id, entryName, seconds)),
  };
}

/** For the workspace MCP library. */
export function useWorkspaceMcpOAuthIdleLimit(
  wsId: string,
  canEdit: boolean,
  name: string | undefined,
): McpOAuthIdleLimitControls | undefined {
  const enabled = useFeatureEnabled(MCP_OAUTH_KEEPALIVE_FLAG, false) && canEdit;
  const qc = useQueryClient();
  const list = useWorkspaceMcpOAuthList(wsId, enabled);
  const run = useIdleLimitWrite(wsId);
  if (!enabled) return undefined;
  const entry = list.data?.servers?.find((server) => server.name === name);
  return {
    saved: entry?.idle_limit_seconds ?? null,
    save: (entryName, seconds) =>
      run(async () => saveWorkspaceMcpOAuthIdleLimit(wsId, await workspaceMcpServerIdByName(qc, wsId, entryName), seconds)),
  };
}
