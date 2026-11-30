// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"testing"

	"github.com/multica-ai/multica/server/pkg/taskfailure"
)

func TestThresholdsFromEnv(t *testing.T) {
	t.Setenv(EnvSuperAgentThreshold, "")
	t.Setenv(EnvChatThreshold, "")
	if got := ThresholdsFromEnv(); got.SuperAgent != 150_000 || got.Chat != 400_000 {
		t.Fatalf("defaults = %+v, want 150000 / 400000", got)
	}
	t.Setenv(EnvSuperAgentThreshold, "90000")
	t.Setenv(EnvChatThreshold, "250000")
	if got := ThresholdsFromEnv(); got.SuperAgent != 90_000 || got.Chat != 250_000 {
		t.Fatalf("overrides = %+v", got)
	}
	for _, bad := range []string{"-1", "0", "lots"} {
		t.Setenv(EnvChatThreshold, bad)
		if got := ThresholdsFromEnv().Chat; got != DefaultChatThreshold {
			t.Errorf("%s=%q read as %d, want the default", EnvChatThreshold, bad, got)
		}
	}
	th := Thresholds{SuperAgent: 1, Chat: 2}
	if th.For(true) != 1 || th.For(false) != 2 {
		t.Fatalf("For picks the wrong threshold: %+v", th)
	}
}

func TestEstimateContextTokens(t *testing.T) {
	for name, tc := range map[string]struct {
		u    Usage
		want int64
	}{
		"no usage":                         {Usage{}, 0},
		"no request count is one request":  {Usage{Input: 10, CacheRead: 900_000, CacheWrite: 5_000}, 905_010},
		"each request resends the context": {Usage{CacheRead: 9_000_000, CacheWrite: 900_000, Requests: 11}, 900_000},
		"many requests on a short chat":    {Usage{CacheRead: 600_000, Requests: 30}, 20_000},
		// Ten tools asked for in one response are still two requests.
		"a batch of tool calls": {Usage{CacheRead: 1_000_000, Requests: 2}, 500_000},
	} {
		if got := EstimateContextTokens(tc.u); got != tc.want {
			t.Errorf("%s: estimate = %d, want %d", name, got, tc.want)
		}
	}
}

func TestAutoTrigger(t *testing.T) {
	provider := string(taskfailure.ReasonAgentProviderServerError)
	for name, tc := range map[string]struct {
		f       Finished
		trigger string
	}{
		"completed below the threshold":   {Finished{Status: "completed", EstimatedTokens: 400_000, Threshold: 400_000}, ""},
		"completed above the threshold":   {Finished{Status: "completed", EstimatedTokens: 400_001, Threshold: 400_000}, TriggerThreshold},
		"no threshold never triggers":     {Finished{Status: "completed", EstimatedTokens: 1 << 40}, ""},
		"one provider error":              {Finished{Status: "failed", FailureReason: provider, EstimatedTokens: 900_000, Threshold: 150_000}, ""},
		"provider errors in a row":        {Finished{Status: "failed", FailureReason: provider, PreviousFailureReason: provider, EstimatedTokens: 900_000, Threshold: 150_000}, TriggerProviderError},
		"provider errors on a small chat": {Finished{Status: "failed", FailureReason: provider, PreviousFailureReason: provider, EstimatedTokens: 90_000, Threshold: 150_000}, ""},
		"another failure":                 {Finished{Status: "failed", FailureReason: "agent_error.timeout", PreviousFailureReason: provider, EstimatedTokens: 900_000, Threshold: 150_000}, ""},
		"cancelled":                       {Finished{Status: "cancelled", EstimatedTokens: 900_000, Threshold: 150_000}, ""},
	} {
		got, ok := AutoTrigger(tc.f)
		if got != tc.trigger || ok != (tc.trigger != "") {
			t.Errorf("%s: AutoTrigger = %q, %v; want %q", name, got, ok, tc.trigger)
		}
	}
}
