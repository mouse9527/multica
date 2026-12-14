-- Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's user id (M-891).
-- One subject per user and issuer: a second provider user with the same email
-- cannot bind to an account that is already bound. Also the lookup account
-- deletion uses (the rows of one user).
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS idx_user_oidc_identity_user
    ON user_oidc_identity (user_id, issuer);
