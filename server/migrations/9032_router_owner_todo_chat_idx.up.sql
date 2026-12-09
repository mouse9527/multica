-- Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).
-- Every read and the chat iteration's move select a chat's rows.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_router_owner_todo_chat
    ON router_owner_todo (workspace_id, chat_session_id);
