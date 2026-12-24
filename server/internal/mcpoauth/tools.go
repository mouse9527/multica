// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package mcpoauth

import (
	"context"
	"errors"
	"net/http"

	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

// ServerTools lists the tools of an OAuth entry's MCP server with credential;
// name is what the entry is called. The request carries what a run's does: the
// entry's fixed headers and the token. Like this package's other calls, it may
// go to an origin the operator allowed (AllowedOriginsEnv).
func ServerTools(ctx context.Context, name string, entry Entry, credential Credential) ([]remotemcp.ServerTool, error) {
	headers := http.Header{}
	for name, value := range entry.Headers {
		headers.Set(name, value)
	}
	for name, value := range credential.Headers() {
		headers.Set(name, value)
	}
	return remotemcp.ServerTools(withAllowedOrigins(ctx), name, entry.URL, headers)
}

// ViewCredential is Credential for someone looking at the entry, whose look
// must not cost the agents their connection. It writes to the connection in
// one case only: the access token has expired, or is about to, and there is a
// refresh token. Then it is refreshed under the same row lock as on use, and
// the result saved, or a rotated refresh token would be lost. As in the
// background refresh, only invalid_grant ends the connection.
//
// Everything Credential would mark as needing a reconnect (another URL or
// client, tokens that cannot be opened, an expired token without a refresh
// token) is only answered with ErrNeedsReconnect here; the next use marks it.
// The other errors are Credential's.
func (s *TokenSource) ViewCredential(ctx context.Context, target Target, userID string) (Credential, error) {
	row, err := loadConnection(ctx, s.store.db, target, userID, false)
	if err != nil {
		return Credential{}, err
	}
	if view := s.view(target, row); !view.refresh {
		return view.credential, view.err
	}
	// Detached, as in credentialReplacing: the caller waits only as long as
	// its own context allows.
	done := make(chan refreshResult, 1)
	go func() {
		credential, err := s.refreshForView(ctx, target, userID)
		done <- refreshResult{credential, err}
	}()
	select {
	case result := <-done:
		return result.credential, result.err
	case <-ctx.Done():
		return Credential{}, ErrUnavailable
	}
}

// connectionView is what a stored connection has to offer a viewer.
type connectionView struct {
	credential Credential
	err        error
	// refresh: the token is to be refreshed first, with refreshToken.
	refresh      bool
	refreshToken string
}

// view reads row and writes nothing.
func (s *TokenSource) view(target Target, row connectionRow) connectionView {
	now := s.store.now()
	if row.status != StatusConnected || row.serverURL != target.URL ||
		grantMismatch(target.Client, target.Server, row.clientID, row.authMethod, row.tokenEndpoint, row.resource) != "" {
		return connectionView{err: ErrNeedsReconnect}
	}
	credential, err := s.viewAccess(row)
	if err != nil || row.usable(now, s.Margin) {
		return connectionView{credential: credential, err: err}
	}
	refreshToken, err := s.store.open(row.refresh)
	refreshable := err == nil && refreshToken != ""
	switch {
	case refreshable && !row.recentlyFailed(now, s.RetryAfterFailure):
		return connectionView{refresh: true, refreshToken: refreshToken}
	case row.stillValid(now):
		return connectionView{credential: credential}
	case refreshable:
		return connectionView{err: ErrUnavailable}
	default:
		return connectionView{err: ErrNeedsReconnect}
	}
}

func (s *TokenSource) viewAccess(row connectionRow) (Credential, error) {
	access, err := s.store.open(row.access)
	if err != nil || access == "" {
		return Credential{}, ErrNeedsReconnect
	}
	out := Credential{AccessToken: NewSecret(access)}
	if row.expiresAt != nil {
		out.ExpiresAt = *row.expiresAt
	}
	return out, nil
}

// refreshForView is refreshLocked under ViewCredential's rules.
func (s *TokenSource) refreshForView(ctx context.Context, target Target, userID string) (Credential, error) {
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.LockTimeout+s.RefreshTimeout+commitReserve)
	defer cancel()
	tx, err := s.store.db.Begin(work)
	if err != nil {
		return Credential{}, err
	}
	defer func() { _ = tx.Rollback(work) }()
	row, err := s.lockConnection(work, tx, target, userID)
	if err != nil {
		return Credential{}, s.unavailableOnLockTimeout(err)
	}
	// Someone else may have refreshed it, or failed to, during the wait.
	view := s.view(target, row)
	if !view.refresh {
		return view.credential, view.err
	}
	clientSecret, err := s.store.open(row.clientSecret)
	if err != nil {
		return Credential{}, ErrNeedsReconnect
	}
	next, err := s.exchange(work, tx, target, userID, row, s.store.now(), view.refreshToken, clientSecret, true)
	var failed *refreshFailedError
	switch {
	case errors.As(err, &failed):
		if row.stillValid(failed.at) {
			return s.viewAccess(row)
		}
		return Credential{}, ErrUnavailable
	case err != nil:
		return Credential{}, err
	}
	return s.viewAccess(next)
}
