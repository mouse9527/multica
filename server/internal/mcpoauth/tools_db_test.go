// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package mcpoauth

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// stored is the whole connection row, to tell whether anything was written.
func (h *tokenHarness) stored(t *testing.T) string {
	t.Helper()
	var row string
	if err := h.pool.QueryRow(context.Background(), `
		SELECT to_jsonb(c)::text FROM mcp_oauth_connection c WHERE server_ref = $1 AND user_id = $2::uuid`,
		h.target.Ref, h.f.ownerID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	return row
}

func (h *tokenHarness) view(t *testing.T, want string, wantErr error) {
	t.Helper()
	c, err := h.source.ViewCredential(context.Background(), h.target, h.f.ownerID)
	if !errors.Is(err, wantErr) || c.AccessToken.Reveal() != want {
		t.Fatalf("got token %q, err %v; want %q, %v", c.AccessToken.Reveal(), err, want, wantErr)
	}
}

// A connection that is fine, or that only its user can bring back, is read and
// not written, also where a use would drop its tokens.
func TestViewCredentialLeavesTheConnection(t *testing.T) {
	for name, tc := range map[string]struct {
		refreshToken string
		prepare      func(h *tokenHarness)
		want         string
		wantErr      error
	}{
		"current token": {refreshToken: "rt-1", want: "at-1"},
		"about to expire, no refresh token": {
			prepare: func(h *tokenHarness) { h.clock.Advance(time.Hour - time.Minute) }, want: "at-1",
		},
		"expired, no refresh token": {
			prepare: func(h *tokenHarness) { h.clock.Advance(2 * time.Hour) }, wantErr: ErrNeedsReconnect,
		},
		"the entry has another URL": {
			refreshToken: "rt-1", prepare: func(h *tokenHarness) { h.target.URL = "https://moved.example.com/mcp" }, wantErr: ErrNeedsReconnect,
		},
		"the entry has another client": {
			refreshToken: "rt-1", prepare: func(h *tokenHarness) {
				h.target.Client = ClientConfig{ID: "client-2", Issuer: "https://auth.example.com"}
			}, wantErr: ErrNeedsReconnect,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTokenHarness(t, time.Hour, tc.refreshToken)
			if tc.prepare != nil {
				tc.prepare(h)
			}
			before := h.stored(t)
			h.view(t, tc.want, tc.wantErr)
			if after := h.stored(t); after != before {
				t.Fatalf("the connection changed:\n%s\n%s", before, after)
			}
			if n := h.auth.calls.Load(); n != 0 {
				t.Fatalf("%d refreshes, want none", n)
			}
		})
	}

	t.Run("sealed under another key", func(t *testing.T) {
		h := newTokenHarness(t, time.Hour, "rt-1")
		other, err := NewStore(h.pool, newBox(t))
		if err != nil {
			t.Fatal(err)
		}
		other.now = h.clock.Now
		h.source = NewTokenSource(other, h.auth.refresh, slog.New(slog.DiscardHandler))
		before := h.stored(t)
		h.view(t, "", ErrNeedsReconnect)
		if h.stored(t) != before {
			t.Fatal("the connection changed")
		}
	})

	t.Run("not connected", func(t *testing.T) {
		h := newTokenHarness(t, time.Hour, "rt-1")
		h.target = h.f.target("another")
		h.view(t, "", ErrNotConnected)
	})
}

// An expired token is refreshed, and what the server gave is saved: the next
// use needs the rotated refresh token.
func TestViewCredentialRefreshesAnExpiredToken(t *testing.T) {
	h := newTokenHarness(t, time.Hour, "rt-1")
	h.clock.Advance(2 * time.Hour)
	h.view(t, "at-2", nil)
	h.mustToken(t, "at-2")
	if n := h.auth.calls.Load(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	h.clock.Advance(2 * time.Hour)
	h.mustToken(t, "at-3")
}

// Looks and uses at the same moment use a refresh token once.
func TestViewCredentialAndUsesRefreshOnce(t *testing.T) {
	h := newTokenHarness(t, time.Hour, "rt-1")
	h.clock.Advance(2 * time.Hour)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			read := h.source.ViewCredential
			if i%2 == 0 {
				read = h.source.Credential
			}
			if c, err := read(context.Background(), h.target, h.f.ownerID); err != nil || c.AccessToken.Reveal() != "at-2" {
				t.Errorf("token %q, err %v", c.AccessToken.Reveal(), err)
			}
		})
	}
	wg.Wait()
	if n := h.auth.calls.Load(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
}

// Someone who closes the list does not lose the rotated refresh token.
func TestViewCredentialCancelledStillSavesTheRefresh(t *testing.T) {
	h := newTokenHarness(t, time.Hour, "rt-1")
	h.auth.gate = make(chan struct{})
	h.clock.Advance(2 * time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for h.auth.calls.Load() == 0 {
			time.Sleep(time.Millisecond)
		}
		cancel()
	}()
	if _, err := h.source.ViewCredential(ctx, h.target, h.f.ownerID); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	close(h.auth.gate)
	// Waits for the row lock the refresh holds until it is saved.
	h.mustToken(t, "at-2")
	if n := h.auth.calls.Load(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
}

// Only invalid_grant ends the connection. After any other failure the grant is
// kept and works again later.
func TestViewCredentialRefreshFailures(t *testing.T) {
	for name, failure := range map[string]error{
		"invalid_client": oauthRejection(401, "invalid_client"),
		"a bare 400":     oauthRejection(400, ""),
		"no answer":      errors.New("connection reset"),
	} {
		t.Run(name, func(t *testing.T) {
			h := newTokenHarness(t, time.Hour, "rt-1")
			h.auth.fail = failure
			h.clock.Advance(time.Hour - time.Minute)
			h.view(t, "at-1", nil) // still valid
			h.clock.Advance(time.Hour)
			h.view(t, "", ErrUnavailable)
			h.view(t, "", ErrUnavailable)
			if n := h.auth.calls.Load(); n != 2 {
				t.Fatalf("%d refreshes, want 2: none right after a failure", n)
			}
			if status := h.status(t); status.Status != StatusConnected {
				t.Fatalf("status = %+v", status)
			}
			h.auth.fail = nil
			h.clock.Advance(DefaultRetryAfterFailure)
			h.mustToken(t, "at-2")
		})
	}

	h := newTokenHarness(t, time.Hour, "rt-1")
	h.auth.fail = oauthRejection(400, "invalid_grant")
	h.clock.Advance(2 * time.Hour)
	h.view(t, "", ErrNeedsReconnect)
	if status := h.status(t); status.Status != StatusNeedsReconnect || status.LastError != ReasonRefreshRejected {
		t.Fatalf("status = %+v", status)
	}
}
