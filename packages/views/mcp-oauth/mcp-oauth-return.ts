// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).
//
// On the web a connect leaves the page in the same tab. When it fails, the
// server's answer does not say where it started, so this tab remembers it and
// the callback page can lead back there to try again. Only a path is kept,
// and the callback page checks it is one of this app's before following it.

const KEY = "multica:mcp-oauth-return";

export function rememberMcpOAuthReturn(path: string): void {
  try {
    window.sessionStorage.setItem(KEY, path);
  } catch {
    // Storage can be blocked; the callback page then leads to the app's start.
  }
}

export function readMcpOAuthReturn(): string {
  try {
    return window.sessionStorage.getItem(KEY) ?? "";
  } catch {
    return "";
  }
}

export function forgetMcpOAuthReturn(): void {
  try {
    window.sessionStorage.removeItem(KEY);
  } catch {
    // As above.
  }
}
