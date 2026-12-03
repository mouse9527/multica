// This file belongs to the mouse9527/multica fork (not present upstream): M-274.

package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestWithForbiddenServerMessageShowsServerReason(t *testing.T) {
	const reason = "a human originator is required"
	const hint = "See --help."
	httpErr := &HTTPError{Method: "POST", Path: "/api/issues/x/wakeups", StatusCode: 403, Body: `{"error":"` + reason + `"}`}
	err := WithForbiddenServerMessage(fmt.Errorf("create wakeup: %w", httpErr), hint)

	withLang(t, "en_US.UTF-8")
	en := FormatError(err, false)
	for _, sub := range []string{messageFor(KindForbidden, LangEN), "Server reason: " + reason, hint} {
		if !strings.Contains(en, sub) {
			t.Errorf("EN %q missing %q", en, sub)
		}
	}

	withLang(t, "zh_CN.UTF-8")
	zh := FormatError(err, false)
	for _, sub := range []string{messageFor(KindForbidden, LangZH), "服务端原因：" + reason} {
		if !strings.Contains(zh, sub) {
			t.Errorf("ZH %q missing %q", zh, sub)
		}
	}

	if code := ExitCodeFor(err); code != ExitAuth {
		t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, ExitAuth)
	}
	if dbg := FormatError(err, true); !strings.Contains(dbg, "/api/issues/x/wakeups") {
		t.Errorf("debug output lost the raw chain: %q", dbg)
	}
}

func TestWithForbiddenServerMessageKeepsGenericCopyForUnrecognizedBody(t *testing.T) {
	withLang(t, "en_US.UTF-8")
	generic := messageFor(KindForbidden, LangEN)
	for name, body := range map[string]string{
		"empty":          "",
		"html":           "<html><body>403 Forbidden</body></html>",
		"plain text":     "forbidden",
		"malformed json": `{"error":`,
		"no message":     `{"status":403}`,
	} {
		t.Run(name, func(t *testing.T) {
			httpErr := &HTTPError{Method: "POST", Path: "/x", StatusCode: 403, Body: body}
			err := WithForbiddenServerMessage(httpErr, "See --help.")
			if err != error(httpErr) {
				t.Errorf("err was wrapped: %v", err)
			}
			if got := FormatError(err, false); got != generic {
				t.Errorf("FormatError = %q, want the generic copy %q", got, generic)
			}
			if code := ExitCodeFor(err); code != ExitAuth {
				t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, ExitAuth)
			}
		})
	}
}

func TestWithForbiddenServerMessageLeavesOtherErrorsAlone(t *testing.T) {
	conflict := &HTTPError{StatusCode: 409, Body: `{"error":"busy"}`}
	if got := WithForbiddenServerMessage(conflict, "hint"); got != error(conflict) {
		t.Errorf("a 409 was wrapped: %v", got)
	}
	local := errors.New("local failure")
	if got := WithForbiddenServerMessage(local, "hint"); got != local {
		t.Errorf("a local error was wrapped: %v", got)
	}
	if WithForbiddenServerMessage(nil, "hint") != nil {
		t.Error("nil should stay nil")
	}
}
