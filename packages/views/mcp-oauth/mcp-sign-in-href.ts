// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

/** The entry of an agent's MCP config that a sign-in link names. */
export interface McpSignInTarget {
  agentId: string;
  name: string;
}

const HREF = /^mention:\/\/mcp\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\/([^/?#]+)$/i;

/**
 * Reads the link an agent copies into its reply (server: mcpsignin.Href). It
 * names an agent and an entry and nothing else; anything that does not is
 * not a sign-in link.
 */
export function parseMcpSignInHref(href: string | undefined): McpSignInTarget | null {
  const match = href?.match(HREF);
  if (!match?.[1] || !match[2]) return null;
  try {
    return { agentId: match[1].toLowerCase(), name: decodeURIComponent(match[2]) };
  } catch {
    return null;
  }
}
