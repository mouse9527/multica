-- Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).
-- Drops the idle limits set per MCP entry and the refresh records. Entries and
-- connections are in other tables and are not affected.
DROP TABLE IF EXISTS mcp_oauth_keepalive;
