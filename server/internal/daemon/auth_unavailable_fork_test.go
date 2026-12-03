// This file belongs to the mouse9527/multica fork (not present upstream), M-244.
package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// authUnavailableBody is what DaemonAuth answers when it could not look the
// token up (middleware.rejectDaemonTokenLookupError).
const authUnavailableBody = `{"error":"auth backend unavailable"}`

// TestAuthBackendUnavailableIsRetryable pins how the daemon reads the 503
// DaemonAuth returns when the database is unreachable: a transient error it
// retries, not the 401 that makes it tell the user to log in again.
func TestAuthBackendUnavailableIsRetryable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(authUnavailableBody))
	}))
	defer srv.Close()

	c := NewClient(srv.URL)
	c.SetToken("mdt_test")
	_, err := c.RenewToken(context.Background())
	if err == nil {
		t.Fatal("expected an error for a 503 response")
	}
	if !isTransientError(err) {
		t.Fatalf("isTransientError(%v) = false, want true", err)
	}
	if isUnauthorizedError(err) {
		t.Fatalf("isUnauthorizedError(%v) = true, want false: a 503 must not read as a rejected token", err)
	}
}

// TestAuthBackendUnavailableRetriedUntilRecovered drives the retrying POST
// helper against a server whose auth backend is down for the first attempt:
// the daemon retries and succeeds once the lookup works again. A 401 stops
// at the first attempt, as before.
func TestAuthBackendUnavailableRetriedUntilRecovered(t *testing.T) {
	defer noSleepRetry(t)()

	t.Run("503 then 200 is retried", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte(authUnavailableBody))
				return
			}
			w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		c := NewClient(srv.URL)
		c.SetToken("mdt_test")
		err := c.postJSONWithRetry(context.Background(), "/api/daemon/heartbeat", map[string]any{}, nil, []time.Duration{time.Millisecond})
		if err != nil {
			t.Fatalf("postJSONWithRetry: %v", err)
		}
		if got := hits.Load(); got != 2 {
			t.Fatalf("server hits = %d, want 2", got)
		}
	})

	t.Run("401 is not retried", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"invalid daemon token"}`))
		}))
		defer srv.Close()

		c := NewClient(srv.URL)
		c.SetToken("mdt_test")
		err := c.postJSONWithRetry(context.Background(), "/api/daemon/heartbeat", map[string]any{}, nil, []time.Duration{time.Millisecond})
		if !isUnauthorizedError(err) {
			t.Fatalf("err = %v, want a 401", err)
		}
		if got := hits.Load(); got != 1 {
			t.Fatalf("server hits = %d, want 1", got)
		}
	})
}
