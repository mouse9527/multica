// Added by the mouse9527/multica fork: tell the server whether a run's context was compacted (M-1113).

package daemon

import "github.com/multica-ai/multica/server/pkg/protocol"

// contextCompactionReport is a run's context_compaction for the server:
// whether its provider session was compacted while it ran. It is "" for a
// runtime whose adapter never sets agent.Result.ContextCompacted, where false
// proves nothing.
func contextCompactionReport(provider string, compacted bool) string {
	if compacted {
		return protocol.ContextCompacted
	}
	switch provider {
	case "claude", "codex", "zcode":
		return protocol.ContextNotCompacted
	}
	return ""
}
