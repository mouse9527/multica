-- Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's user id (M-891).
-- Drops the bindings with the table; the next OIDC sign-in matches by email again.
DROP TABLE IF EXISTS user_oidc_identity;
