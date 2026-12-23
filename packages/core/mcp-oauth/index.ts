// Added by the mouse9527/multica fork: server-hosted OAuth 2.1 MCP (M-230).
// Modified for the mouse9527/multica fork: OAuth as an auth mode of MCP entries (M-269).
// Modified for the mouse9527/multica fork: pre-registered OAuth clients (M-295).
// Modified for the mouse9527/multica fork: extra authorization parameters (M-295 stage 3).
// Modified for the mouse9527/multica fork: idle limit of an entry (M-1063).
// Modified for the mouse9527/multica fork: the connection state a chat message shows (M-1070).

export * from "./types";
export {
  completeMcpOAuth,
  connectAgentMcpOAuth,
  connectWorkspaceMcpOAuth,
  deleteAgentMcpOAuthClientSecret,
  deleteWorkspaceMcpOAuthClientSecret,
  disconnectAgentMcpOAuth,
  disconnectWorkspaceMcpOAuth,
  listAgentMcpOAuth,
  listWorkspaceMcpOAuth,
  saveAgentMcpOAuthIdleLimit,
  saveWorkspaceMcpOAuthIdleLimit,
  setAgentMcpOAuthClientSecret,
  setWorkspaceMcpOAuthClientSecret,
} from "./api";
export {
  agentMcpOAuthOptions,
  agentMcpOAuthStatusOptions,
  mcpOAuthKeys,
  useConnectAgentMcpOAuth,
  useConnectWorkspaceMcpOAuth,
  useDisconnectAgentMcpOAuth,
  useDisconnectWorkspaceMcpOAuth,
  useInvalidateMcpOAuth,
  workspaceMcpOAuthOptions,
} from "./queries";

/** Frontend flag: the server's mcp_oauth_v1. */
export const MCP_OAUTH_FLAG = "mcp_oauth_v1";

/** Frontend flag: the server's mcp_oauth_keepalive_v1, on only together with mcp_oauth_v1. */
export const MCP_OAUTH_KEEPALIVE_FLAG = "mcp_oauth_keepalive_v1";

/** The idle limits that can be set for an entry, in seconds (server: mcpoauth.MinIdleLimit, MaxIdleLimit). */
export const MCP_OAUTH_IDLE_LIMIT_SECONDS = { min: 1800, max: 365 * 24 * 3600 } as const;

/** The app page the authorization server returns to (server: mcpoauth.CallbackPath). */
export const MCP_OAUTH_CALLBACK_PATH = "/oauth/mcp";

/** The value of an MCP entry's `auth.type` that asks for OAuth (server: mcpoauth.AuthTypeOAuth). */
export const MCP_OAUTH_AUTH_TYPE = "oauth";

/** Token endpoint auth methods an entry may ask for (server: mcpoauth.AuthMethod*). */
export const MCP_OAUTH_TOKEN_AUTH_METHODS = ["client_secret_basic", "client_secret_post", "none"] as const;
export type McpOAuthTokenAuthMethod = (typeof MCP_OAUTH_TOKEN_AUTH_METHODS)[number];

/**
 * The extra authorization request parameters an entry may set in
 * `auth.authorization_params` (server: mcpoauth.AuthorizationParams). Any
 * other key is refused when the entry is saved.
 */
export const MCP_OAUTH_AUTHORIZATION_PARAMS = ["prompt", "access_type", "login_hint", "display", "ui_locales", "hd"] as const;
export type McpOAuthAuthorizationParam = (typeof MCP_OAUTH_AUTHORIZATION_PARAMS)[number];
