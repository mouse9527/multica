// Added by the mouse9527/multica fork: pre-registered OAuth clients for MCP entries (M-295).
// Modified for the mouse9527/multica fork: the write is shared with the idle limit (M-1063).
//
// The client secret of an entry that names a pre-registered OAuth client is
// not part of the entry: the entry dialog saves it through its own endpoint
// once the entry is saved, and the lists only say whether one is set. These
// hooks give the two MCP pages what the dialog needs for that.

import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  deleteAgentMcpOAuthClientSecret,
  deleteWorkspaceMcpOAuthClientSecret,
  setAgentMcpOAuthClientSecret,
  setWorkspaceMcpOAuthClientSecret,
  useInvalidateMcpOAuth,
} from "@multica/core/mcp-oauth";
import type { Agent } from "@multica/core/types";
import { workspaceMcpServersOptions } from "@multica/core/workspace/queries";
import { useT } from "../i18n";
import { useAgentMcpOAuthList, useWorkspaceMcpOAuthList } from "./mcp-oauth-rows";

/**
 * Runs the write of a setting kept outside the entry (its client secret, its
 * idle limit). A failure is shown here, as `failed` words it, and rethrown;
 * the dialog then stays open with what was typed and retries only that, since
 * the entry itself is already saved.
 */
export function useMcpOAuthEntryWrite(wsId: string, failed: (error: string) => string) {
  const { t } = useT("mcpoauth");
  const invalidate = useInvalidateMcpOAuth(wsId);
  return async (write: () => Promise<void>) => {
    try {
      await write();
    } catch (error) {
      toast.error(failed(error instanceof Error && error.message ? error.message : t(($) => $.action_failed)));
      throw error;
    } finally {
      await invalidate();
    }
  };
}

function useSecretWrite(wsId: string) {
  const { t } = useT("mcpoauth");
  return useMcpOAuthEntryWrite(wsId, (error) => t(($) => $.client.secret_save_failed, { error }));
}

/** Finds a workspace library entry by name, read afresh: it may have just been created. */
export async function workspaceMcpServerIdByName(qc: QueryClient, wsId: string, name: string): Promise<string> {
  const library = await qc.fetchQuery({ ...workspaceMcpServersOptions(wsId), staleTime: 0 });
  const server = library.find((item) => item.name === name);
  if (!server) throw new Error(`MCP server "${name}" not found`);
  return server.id;
}

export interface McpOAuthClientSecretControls {
  /** Whether the saved entry under `name` has a client secret. */
  isSet: (name: string | undefined) => boolean;
  /** Saves (or, with null, removes) the client secret of the entry under `name`. */
  save: (name: string, clientSecret: string | null) => Promise<void>;
}

/** For the agent's own entries, on its MCP tab. */
export function useAgentMcpOAuthClientSecret(agent: Agent, enabled: boolean): McpOAuthClientSecretControls {
  const wsId = agent.workspace_id ?? "";
  const list = useAgentMcpOAuthList(agent, enabled);
  const run = useSecretWrite(wsId);
  return {
    isSet: (name) =>
      name !== undefined &&
      (list.data?.servers?.some((entry) => entry.source !== "workspace" && entry.name === name && entry.client_secret_set) ??
        false),
    save: (name, clientSecret) =>
      run(() =>
        clientSecret === null
          ? deleteAgentMcpOAuthClientSecret(wsId, agent.id, name)
          : setAgentMcpOAuthClientSecret(wsId, agent.id, name, clientSecret),
      ),
  };
}

/** For the workspace MCP library. The entry is found by name: it may have just been created. */
export function useWorkspaceMcpOAuthClientSecret(wsId: string, enabled: boolean): McpOAuthClientSecretControls {
  const qc = useQueryClient();
  const list = useWorkspaceMcpOAuthList(wsId, enabled);
  const run = useSecretWrite(wsId);
  return {
    isSet: (name) =>
      name !== undefined && (list.data?.servers?.some((entry) => entry.name === name && entry.client_secret_set) ?? false),
    save: (name, clientSecret) =>
      run(async () => {
        const serverId = await workspaceMcpServerIdByName(qc, wsId, name);
        if (clientSecret === null) await deleteWorkspaceMcpOAuthClientSecret(wsId, serverId);
        else await setWorkspaceMcpOAuthClientSecret(wsId, serverId, clientSecret);
      }),
  };
}
