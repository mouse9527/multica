// This file belongs to the mouse9527/multica fork (not present upstream): M-274.

package cli

import "errors"

// WithForbiddenServerMessage lets a command opt its 403 refusals out of the
// generic "no access" copy when the server explained the refusal.
//
// FormatError keeps every 403 vague on purpose, and that stays the default.
// Some refusals, though, are about the calling run rather than the resource:
// an issue wakeup is refused when the run has no human originator, and the
// generic copy then sends the reader looking for a missing workspace grant.
// For such a command this keeps the generic line and appends the server's own
// reason, plus hint when one is given.
//
// Anything else is returned unchanged: a non-403 error, or a 403 whose body
// carries no recognizable message (an HTML proxy page, an empty body), which
// still renders as the generic copy alone. The wrapper preserves Unwrap(), so
// ExitCodeFor still reports ExitAuth and --debug still shows the raw chain.
func WithForbiddenServerMessage(err error, hint string) error {
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Kind() != KindForbidden {
		return err
	}
	reason := extractServerMessage(httpErr.Body)
	if reason == "" {
		return err
	}
	lang := DetectLanguage()
	msg := messageFor(KindForbidden, lang)
	if lang == LangZH {
		msg += " 服务端原因：" + reason
	} else {
		msg += " Server reason: " + reason
	}
	if hint != "" {
		msg += " " + hint
	}
	return WithUserMessage(msg, err)
}
