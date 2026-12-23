// Added by the mouse9527/multica fork: background refresh of idle OAuth MCP connections (M-1063).

package mcpoauth

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/pkg/remotemcp"
)

func lifetimesOf(pairs ...any) remotemcp.OAuthLifetimes {
	out := remotemcp.OAuthLifetimes{}
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] == nil {
			out[pairs[i].(string)] = nil
			continue
		}
		seconds := int64(pairs[i+1].(int))
		out[pairs[i].(string)] = &seconds
	}
	return out
}

func TestReportedIdleLimit(t *testing.T) {
	for name, test := range map[string]struct {
		lifetimes remotemcp.OAuthLifetimes
		want      time.Duration
	}{
		"nothing stated":               {nil, 0},
		"the draft's field":            {lifetimesOf("refresh_token_timeout", 28800), 8 * time.Hour},
		"GitHub's field":               {lifetimesOf("refresh_token_expires_in", 7200), 2 * time.Hour},
		"Keycloak's field":             {lifetimesOf("refresh_expires_in", 1800), 30 * time.Minute},
		"the smallest of several":      {lifetimesOf("refresh_token_timeout", 28800, "refresh_expires_in", 3600), time.Hour},
		"zero is not stated":           {lifetimesOf("refresh_expires_in", 0), 0},
		"negative is not stated":       {lifetimesOf("refresh_expires_in", -5), 0},
		"not a number is not stated":   {lifetimesOf("refresh_expires_in", nil), 0},
		"an unusable one is passed by": {lifetimesOf("refresh_expires_in", 0, "refresh_token_timeout", 3600), time.Hour},
		"the total is not an idle limit": {
			lifetimesOf("authorization_expires_in", 600), 0},
		"a huge one does not overflow": {lifetimesOf("refresh_token_timeout", 1<<53), MaxIdleLimit},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ReportedIdleLimit(test.lifetimes); got != test.want {
				t.Fatalf("limit = %v, want %v", got, test.want)
			}
		})
	}
}

// The smaller of what the server stated and what was set; the only one known;
// eight hours when neither is.
func TestIdleLimitSources(t *testing.T) {
	for name, test := range map[string]struct{ reported, configured, want time.Duration }{
		"neither":            {0, 0, 8 * time.Hour},
		"only stated":        {time.Hour, 0, time.Hour},
		"only set":           {0, 72 * time.Hour, 72 * time.Hour},
		"stated is smaller":  {time.Hour, 2 * time.Hour, time.Hour},
		"set is smaller":     {8 * time.Hour, 2 * time.Hour, 2 * time.Hour},
		"stated above eight": {24 * time.Hour, 0, 24 * time.Hour},
	} {
		if got := IdleLimit(test.reported, test.configured); got != test.want {
			t.Errorf("%s: limit = %v, want %v", name, got, test.want)
		}
	}
}

func TestKeepAliveDueSchedule(t *testing.T) {
	issued := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	after := func(d time.Duration) *time.Time { t := issued.Add(d); return &t }
	const half = 4 * time.Hour
	for name, test := range map[string]struct {
		now          time.Duration
		failedAt     *time.Time
		failingSince *time.Time
		retrySoon    bool
		want         time.Duration
		never        bool
	}{
		"never tried":                          {now: 0, want: half},
		"long after, never tried":              {now: 60 * time.Hour, want: half},
		"failed":                               {now: half, failedAt: after(half), failingSince: after(half), want: half + 15*time.Minute},
		"failed, quick retry":                  {now: half, failedAt: after(half), failingSince: after(half), retrySoon: true, want: half + 30*time.Second},
		"failed on use before half":            {now: time.Hour, failedAt: after(time.Hour), failingSince: after(time.Hour), want: half},
		"lost on use before half":              {now: time.Hour, failedAt: after(time.Hour), failingSince: after(time.Hour), retrySoon: true, want: time.Hour + 30*time.Second},
		"failing for almost a day":             {now: 27 * time.Hour, failedAt: after(26 * time.Hour), failingSince: after(half), want: 26*time.Hour + 15*time.Minute},
		"failing for a day":                    {now: 28 * time.Hour, failedAt: after(27 * time.Hour), failingSince: after(half), never: true},
		"a failure from before the last token": {now: half, failedAt: after(-time.Minute), failingSince: after(-48 * time.Hour), retrySoon: true, want: half},
	} {
		d := KeepAliveDue{IssuedAt: issued, Limit: 2 * half, failedAt: test.failedAt, failingSince: test.failingSince, retrySoon: test.retrySoon}
		at, ok := d.dueAt(issued.Add(test.now))
		if ok == test.never || (ok && !at.Equal(issued.Add(test.want))) {
			t.Errorf("%s: due at %v (%v), want %v (never %v)", name, at.Sub(issued), ok, test.want, test.never)
		}
	}
}

func TestQuickRetryPending(t *testing.T) {
	issued := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	failed, before := issued.Add(time.Hour), issued.Add(-time.Second)
	for name, test := range map[string]struct {
		failedAt  *time.Time
		retrySoon bool
		after     time.Duration
		want      bool
	}{
		"never failed":               {nil, false, 0, false},
		"just failed":                {&failed, true, 0, true},
		"due":                        {&failed, true, DefaultRetryAfterFailure, true},
		"long over":                  {&failed, true, KeepAliveRetryEvery, false},
		"an ordinary retry":          {&failed, false, 0, false},
		"failed with an older token": {&before, true, 0, false},
	} {
		d := KeepAliveDue{IssuedAt: issued, Limit: DefaultIdleLimit, failedAt: test.failedAt, retrySoon: test.retrySoon}
		if got := d.QuickRetryPending(failed.Add(test.after)); got != test.want {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}

// Only a failure that a second try can fix is worth a quick one.
func TestMayPass(t *testing.T) {
	for name, test := range map[string]struct {
		code   string
		status int
		want   bool
	}{
		"no answer":               {"other", 0, true},
		"request timeout":         {"other", 408, true},
		"too many requests":       {"other", 429, true},
		"server error":            {"other", 503, true},
		"server_error":            {"server_error", 400, true},
		"temporarily_unavailable": {"temporarily_unavailable", 400, true},
		"invalid_client":          {"invalid_client", 401, false},
		"unauthorized_client":     {"unauthorized_client", 400, false},
		"invalid_scope":           {"invalid_scope", 400, false},
		"a bare 401":              {"other", 401, false},
	} {
		if got := mayPass(test.code, test.status); got != test.want {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}

// Only codes from the fixed list are kept; anything else a server sends is
// "other".
func TestFailureCode(t *testing.T) {
	for name, test := range map[string]struct {
		err    error
		code   string
		status int
	}{
		"invalid_grant":      {&remotemcp.OAuthError{Status: 400, Code: "invalid_grant"}, "invalid_grant", 400},
		"wrapped":            {fmt.Errorf("%w: %w", ErrGrantRejected, &remotemcp.OAuthError{Status: 401, Code: "invalid_client"}), "invalid_client", 401},
		"text from a server": {&remotemcp.OAuthError{Status: 400, Code: "rt-secret-value"}, "other", 400},
		"no code":            {&remotemcp.OAuthError{Status: 503}, "other", 503},
		"no answer":          {errors.New("dial tcp: rt-secret-value"), "other", 0},
	} {
		if code, status := failureCode(test.err); code != test.code || status != test.status {
			t.Errorf("%s: %q %d, want %q %d", name, code, status, test.code, test.status)
		}
	}
}

func TestValidateIdleLimit(t *testing.T) {
	for seconds, valid := range map[int64]bool{
		-1: false, 0: false, 1799: false, 1800: true, 28800: true, 365 * 24 * 3600: true, 365*24*3600 + 1: false,
	} {
		if err := ValidateIdleLimit(seconds); (err == nil) != valid || (err != nil && !errors.Is(err, ErrInvalidInput)) {
			t.Errorf("%d: err = %v, want valid %v", seconds, err, valid)
		}
	}
}
