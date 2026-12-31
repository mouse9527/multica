-- name: HasTaskMessages :one
-- Cancellation only needs to know whether the agent produced anything. A notice
-- is the runtime's own message, so a run with nothing else counts as empty.
-- Model API retry rows (type 'error', tool 'api_retry') are progress, not
-- output either (mouse9527/multica fork, M-312).
SELECT EXISTS (SELECT 1 FROM task_message WHERE task_id = $1 AND type <> 'notice' AND (type <> 'error' OR tool IS DISTINCT FROM 'api_retry'));
