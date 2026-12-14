-- Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's user id (M-891).
DROP INDEX CONCURRENTLY IF EXISTS idx_user_oidc_identity_user;
