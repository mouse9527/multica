// This file belongs to the mouse9527/multica fork (not present upstream): M-274.

package cli

import (
	"fmt"
	"strings"
	"testing"
)

func TestFormatErrorForbiddenShowsServerReason(t *testing.T) {
	const reason = "a human originator is required"
	newErr := func() error {
		httpErr := &HTTPError{Method: "POST", Path: "/api/issues/x/wakeups", StatusCode: 403, Body: `{"error":"` + reason + `"}`}
		return fmt.Errorf("create wakeup: %w", httpErr)
	}

	withLang(t, "en_US.UTF-8")
	en := newErr()
	if got, want := FormatError(en, false), messageFor(KindForbidden, LangEN)+" Server reason: "+reason; got != want {
		t.Errorf("EN FormatError = %q, want %q", got, want)
	}
	if code := ExitCodeFor(en); code != ExitAuth {
		t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, ExitAuth)
	}
	if dbg := FormatError(en, true); !strings.Contains(dbg, "/api/issues/x/wakeups") {
		t.Errorf("debug output lost the raw chain: %q", dbg)
	}

	withLang(t, "zh_CN.UTF-8")
	zh := newErr()
	if got, want := FormatError(zh, false), messageFor(KindForbidden, LangZH)+" 服务端原因："+reason; got != want {
		t.Errorf("ZH FormatError = %q, want %q", got, want)
	}
	if code := ExitCodeFor(zh); code != ExitAuth {
		t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, ExitAuth)
	}
}

func TestFormatErrorForbiddenUnrecognizedBodyKeepsGenericCopy(t *testing.T) {
	for name, body := range map[string]string{
		"empty":          "",
		"html":           "<html><body>403 Forbidden</body></html>",
		"plain text":     "forbidden",
		"malformed json": `{"error":`,
		"no message":     `{"status":403}`,
		"blank message":  `{"error":"  "}`,
	} {
		t.Run(name, func(t *testing.T) {
			withLang(t, "en_US.UTF-8")
			err := &HTTPError{Method: "POST", Path: "/x", StatusCode: 403, Body: body}
			if got, want := FormatError(err, false), messageFor(KindForbidden, LangEN); got != want {
				t.Errorf("FormatError = %q, want the generic copy %q", got, want)
			}
			if code := ExitCodeFor(err); code != ExitAuth {
				t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, ExitAuth)
			}
		})
	}
}

// A command-supplied message still wins over the server reason.
func TestFormatErrorForbiddenUserMessageStillWins(t *testing.T) {
	withLang(t, "en_US.UTF-8")
	err := WithUserMessage("custom refusal", &HTTPError{StatusCode: 403, Body: `{"error":"server reason"}`})
	if got := FormatError(err, false); got != "custom refusal" {
		t.Errorf("FormatError = %q, want the command's message", got)
	}
}
