// Added by the mouse9527/multica fork: OIDC sign-in bound to the provider's user id (M-891).

package main

// oidcAuthConcurrentIndexCleanups lists the fork's OIDC sign-in migrations
// that build an index concurrently. Like mcpOAuthConcurrentIndexCleanups,
// they stay out of the upstream concurrentIndexCleanups literal so upstream
// syncs do not conflict on it; init merges them in.
var oidcAuthConcurrentIndexCleanups = map[string]string{
	"9038_oidc_identity_user_idx": "idx_user_oidc_identity_user",
}

func init() {
	for version, index := range oidcAuthConcurrentIndexCleanups {
		concurrentIndexCleanups[version] = index
		preMigrationHooks[version] = cleanupInvalidConcurrentIndexHook(index)
	}
}
