// This file belongs to the mouse9527/multica fork (not present upstream): M-274.

package cli

// forbiddenWithServerReason renders a 403 whose body carries a recognizable
// server message as the generic "no access" line followed by that message.
//
// The generic copy alone cannot tell a refusal about the calling run apart
// from a missing grant: an issue wakeup is refused with "a human originator is
// required" when the run has no human originator, and the generic line sent
// the reader looking for workspace access instead. The server already chose
// what to put in the body; this only stops the CLI from hiding it.
//
// ok is false for anything else, including a 403 whose body has no message
// (an HTML proxy page, an empty body), which keeps the generic copy alone.
// Commands that wrap a 403 with WithUserMessage still take precedence.
func forbiddenWithServerReason(httpErr *HTTPError, lang Language) (msg string, ok bool) {
	if httpErr.Kind() != KindForbidden {
		return "", false
	}
	reason := extractServerMessage(httpErr.Body)
	if reason == "" {
		return "", false
	}
	if lang == LangZH {
		return messageFor(KindForbidden, lang) + " 服务端原因：" + reason, true
	}
	return messageFor(KindForbidden, lang) + " Server reason: " + reason, true
}
