// Added by the mouse9527/multica fork: iterate a chat into a new chat (M-353).

package chatiterate

import (
	"os"
	"strconv"
	"strings"

	"github.com/multica-ai/multica/server/pkg/taskfailure"
)

// Default thresholds, in estimated context tokens, above which a chat is
// iterated automatically. A Super Agent chat (one a Router subscription is
// bound to) takes a batch every few minutes, so it is moved on before an
// ordinary chat. A fresh Super Agent chat already starts at tens of thousands
// of tokens (system prompt, tool definitions, the carryover), so the limit
// leaves room for a long working day after that.
const (
	DefaultSuperAgentThreshold int64 = 300_000
	DefaultChatThreshold       int64 = 400_000
)

// Environment overrides for the thresholds. A missing, non-numeric or
// non-positive value keeps the default.
const (
	EnvSuperAgentThreshold = "MULTICA_CHAT_ITERATE_SUPER_AGENT_TOKENS"
	EnvChatThreshold       = "MULTICA_CHAT_ITERATE_CHAT_TOKENS"
)

// Thresholds are the automatic-iteration limits.
type Thresholds struct {
	SuperAgent int64
	Chat       int64
}

// ThresholdsFromEnv reads the thresholds from the environment.
func ThresholdsFromEnv() Thresholds {
	return Thresholds{
		SuperAgent: envTokens(EnvSuperAgentThreshold, DefaultSuperAgentThreshold),
		Chat:       envTokens(EnvChatThreshold, DefaultChatThreshold),
	}
}

func envTokens(name string, fallback int64) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(os.Getenv(name)), 10, 64)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}

// For returns the threshold of a chat.
func (t Thresholds) For(superAgent bool) int64 {
	if superAgent {
		return t.SuperAgent
	}
	return t.Chat
}

// Usage is one run's token usage summed over its models, and the number of
// model requests it made.
type Usage struct {
	Input      int64
	CacheRead  int64
	CacheWrite int64
	// Requests is the number of model requests of the run: one, plus one for
	// every time the model was called again after tool results came back
	// (see requestCountSQL). A response may ask for several tools at once, so
	// this is not the number of tool calls.
	Requests int64
}

// EstimateContextTokens estimates how large the conversation's context was in
// a run. Usage sums input, cache-read and cache-write tokens over every model
// request of the run, and each request resends the whole context, so dividing
// by the request count gives the run's average context. The average is at most
// the run's final context, and the next run's first request resends at least
// that much, so a chat that grew past the threshold within a run is caught by
// the next run at the latest; a short chat that made many requests is never
// mistaken for a large one.
func EstimateContextTokens(u Usage) int64 {
	total := u.Input + u.CacheRead + u.CacheWrite
	if total <= 0 {
		return 0
	}
	requests := u.Requests
	if requests < 1 {
		requests = 1
	}
	return total / requests
}

// Triggers: why a chat was iterated.
const (
	TriggerManual        = "manual"
	TriggerThreshold     = "threshold"
	TriggerProviderError = "provider_error"
	// TriggerLeftBehind: a turn claimed in a chat that was already iterated.
	TriggerLeftBehind = "left_behind"
)

// Finished is a chat run that just ended, as the automatic trigger sees it.
type Finished struct {
	Status        string
	FailureReason string
	// PreviousFailureReason is the failure reason of the chat's previous
	// finished run, "" when it did not fail.
	PreviousFailureReason string
	// EstimatedTokens is the context estimate of the chat's latest run that
	// reported usage (this run when it reported any).
	EstimatedTokens int64
	Threshold       int64
}

// AutoTrigger decides whether a finished run iterates its chat. A completed
// run whose context passed the threshold does. So does a run that failed on a
// provider server error right after another one did, when the last context
// the chat reported was past the threshold: that is a chat whose prompt cache
// is gone and whose every turn now times out resending it.
func AutoTrigger(f Finished) (string, bool) {
	if f.Threshold <= 0 || f.EstimatedTokens <= f.Threshold {
		return "", false
	}
	switch f.Status {
	case "completed":
		return TriggerThreshold, true
	case "failed":
		if isProviderServerError(f.FailureReason) && isProviderServerError(f.PreviousFailureReason) {
			return TriggerProviderError, true
		}
	}
	return "", false
}

func isProviderServerError(reason string) bool {
	return reason == string(taskfailure.ReasonAgentProviderServerError)
}
