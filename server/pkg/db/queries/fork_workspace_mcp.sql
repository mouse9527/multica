-- Added by the mouse9527/multica fork: OAuth MCP (M-230, M-295) reads one
-- library entry by id. Upstream dropped its own copy of this query once
-- nothing upstream called it (multica-ai/multica#12205). Callers read the
-- config through the handler's codec helpers (agent_secrets.go).

-- name: GetWorkspaceMcpServer :one
SELECT * FROM workspace_mcp_server
WHERE id = $1 AND workspace_id = $2;
