// Added by the mouse9527/multica fork: the first reply of a continued chat (M-498).

package protocol

// ChatMessageKindChatIterationHandoff is the server-written, hidden input that
// asks the agent of a continued chat (chat iteration, M-353) for its first
// reply to the owner. It is a user-role row owned by the turn that answers it;
// user-facing message lists and the chat list leave it out. It lives here, not
// beside the upstream kinds in messages.go, so the service and handler
// packages can name it without importing chatiterate.
const ChatMessageKindChatIterationHandoff = "chat_iteration_handoff"
