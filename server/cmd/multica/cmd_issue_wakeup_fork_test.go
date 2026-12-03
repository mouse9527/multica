// This file belongs to the mouse9527/multica fork (not present upstream): M-274.

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/cli"
)

func runIssueWakeupCreateAgainst(t *testing.T, status int, body string) error {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "en_US.UTF-8")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("MULTICA_SERVER_URL", srv.URL)
	t.Setenv("MULTICA_WORKSPACE_ID", "ws-1")
	t.Setenv("MULTICA_TOKEN", "test-token")
	cmd := newIssueWakeupCommand()
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"create", "a57c0511-1ebc-471d-a314-438ca16cc75d", "--kind", "at", "--after", "10m", "--instruction", "check"})
	return cmd.Execute()
}

func TestIssueWakeupCreateForbiddenShowsServerReason(t *testing.T) {
	err := runIssueWakeupCreateAgainst(t, http.StatusForbidden, `{"error":"a human originator is required"}`)
	if err == nil {
		t.Fatal("create succeeded, want the server's refusal")
	}
	got := cli.FormatError(err, false)
	for _, sub := range []string{"do not have permission", "a human originator is required", "multica issue wakeup create --help"} {
		if !strings.Contains(got, sub) {
			t.Errorf("output = %q, missing %q", got, sub)
		}
	}
	if code := cli.ExitCodeFor(err); code != cli.ExitAuth {
		t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, cli.ExitAuth)
	}
}

func TestIssueWakeupCreateForbiddenUnrecognizedBodyKeepsGenericCopy(t *testing.T) {
	err := runIssueWakeupCreateAgainst(t, http.StatusForbidden, "<html>403 Forbidden</html>")
	if err == nil {
		t.Fatal("create succeeded, want the server's refusal")
	}
	got := cli.FormatError(err, false)
	if !strings.Contains(got, "do not have permission") || strings.Contains(got, "Server reason") || strings.Contains(got, "<html>") {
		t.Errorf("output = %q, want only the generic 403 copy", got)
	}
	if code := cli.ExitCodeFor(err); code != cli.ExitAuth {
		t.Errorf("ExitCodeFor = %d, want ExitAuth(%d)", code, cli.ExitAuth)
	}
}

func TestIssueWakeupCreateHelpNamesOriginatorRequirement(t *testing.T) {
	wake := newIssueWakeupCommand()
	for _, name := range []string{"create", "update"} {
		c, _, err := wake.Find([]string{name})
		if err != nil || c.Name() != name {
			t.Fatalf("find %s: %v", name, err)
		}
		for _, sub := range []string{"human originator", "Super Agent event batch", "multica chat wakeup create --at"} {
			if !strings.Contains(c.Long, sub) {
				t.Errorf("%s help missing %q", name, sub)
			}
		}
	}
}
