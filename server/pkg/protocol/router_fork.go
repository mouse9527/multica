// Added by the mouse9527/multica fork: Router v6, slice 1 (M-96).

package protocol

// ChatMessageKindRouterBatch is a batch of issue events the server wrote
// into a Router chat as a user-role input (role 'user', not said by the
// session's creator). It lives in its own file, not beside the upstream
// kinds in messages.go, so a kind upstream adds there does not collide with
// it (M-141).
const ChatMessageKindRouterBatch = "router_batch"

// DaemonCapabilityFreshThreadWholeInputV1 advertises that when a runtime
// adapter opens a new thread itself after a refused resume, the daemon gives
// that thread chat_message and not chat_resume_message. An older daemon gives
// it the short one (M-1113).
const DaemonCapabilityFreshThreadWholeInputV1 = "fresh-thread-whole-input-v1"

// What a daemon reports in a completed run's context_compaction (M-1113). A
// run without either (an older daemon, a runtime that does not say) is taken
// as not compacted.
const (
	ContextNotCompacted = "none"
	ContextCompacted    = "compacted"
)
