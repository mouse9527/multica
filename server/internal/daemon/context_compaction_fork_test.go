// Added by the mouse9527/multica fork: tell the server whether a run's context was compacted (M-1113).

package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/pkg/agent"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func TestContextCompactionReport(t *testing.T) {
	for _, tc := range []struct {
		provider  string
		compacted bool
		want      string
	}{
		{"claude", false, protocol.ContextNotCompacted},
		{"codex", false, protocol.ContextNotCompacted},
		{"claude", true, protocol.ContextCompacted},
		{"opencode", false, ""}, // its adapter never says
	} {
		if got := contextCompactionReport(tc.provider, tc.compacted); got != tc.want {
			t.Errorf("%s compacted=%v: %q, want %q", tc.provider, tc.compacted, got, tc.want)
		}
	}
	merged, _ := mergeWorktreeRepairResult(agent.Result{Status: "completed", SessionID: "s"}, 1,
		agent.Result{Status: "completed", SessionID: "s", ContextCompacted: true}, 1, nil)
	if !merged.ContextCompacted {
		t.Error("a compaction in the repair turn is lost")
	}
}

func TestCompletedReportCarriesContextCompaction(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	d := &Daemon{client: NewClient(srv.URL)}
	for _, want := range []string{protocol.ContextNotCompacted, ""} {
		report := terminalTaskReport{kind: terminalTaskReportComplete, taskID: "task-1", output: "done", contextCompaction: want}
		if err := d.sendTerminalTaskReport(context.Background(), report, defaultTerminalRetrySchedule); err != nil {
			t.Fatal(err)
		}
		if got, present := body["context_compaction"]; present != (want != "") || (present && got != want) {
			t.Errorf("context_compaction = %v (present %v), want %q", got, present, want)
		}
	}
}

// A refused resume starts a new session, inside the backend
// (FreshFallbackPrompt) or by the daemon's own retry: both get the whole batch.
func TestRefusedResumeGetsTheWholeBatch(t *testing.T) {
	// Without it the server never shortens a batch for codex and hermes.
	for _, advertised := range []string{daemonClientCapabilities(), daemonHTTPClientCapabilities()} {
		if !strings.Contains(advertised, protocol.DaemonCapabilityFreshThreadWholeInputV1) {
			t.Errorf("capabilities %q lack %q", advertised, protocol.DaemonCapabilityFreshThreadWholeInputV1)
		}
	}
	slim := "SHORT batch"
	task := Task{ChatSessionID: "chat", PriorSessionID: "session", ChatMessage: "WHOLE batch", ChatResumeMessage: &slim}
	if p := buildChatPrompt(task); !strings.Contains(p, "SHORT batch") || strings.Contains(p, "WHOLE batch") {
		t.Errorf("resumed prompt:\n%s", p)
	}
	if p := BuildPrompt(task, "codex", WithFreshFallbackContext()); !strings.Contains(p, "WHOLE batch") || strings.Contains(p, "SHORT batch") {
		t.Errorf("fallback prompt for a new thread:\n%s", p)
	}
	task.PriorSessionID = ""
	if p := BuildPrompt(task, "claude"); !strings.Contains(p, "WHOLE batch") || strings.Contains(p, "SHORT batch") {
		t.Errorf("fresh retry prompt:\n%s", p)
	}
}
