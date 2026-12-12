// This file belongs to the mouse9527/multica fork (not present upstream), M-830.

package daemon

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func pinCustomEnvHome(t *testing.T, home string, err error) {
	t.Helper()
	prev := customEnvHomeDir
	customEnvHomeDir = func() (string, error) { return home, err }
	t.Cleanup(func() { customEnvHomeDir = prev })
}

func TestExpandHomeInValue(t *testing.T) {
	const home = "/home/runner"
	cases := []struct {
		name, in, want string
	}{
		{"dollar HOME", "$HOME/.pi/agent", "/home/runner/.pi/agent"},
		{"braced HOME", "${HOME}/.pi/agent", "/home/runner/.pi/agent"},
		{"bare HOME", "$HOME", "/home/runner"},
		{"HOME twice", "$HOME:${HOME}/bin", "/home/runner:/home/runner/bin"},
		{"bare tilde", "~", "/home/runner"},
		{"tilde slash", "~/", "/home/runner/"},
		{"tilde path", "~/x", "/home/runner/x"},
		{"tilde then HOME", "~/$HOME", "/home/runner//home/runner"},
		{"tilde in middle", "/opt/~/x", "/opt/~/x"},
		{"tilde suffix", "abc~", "abc~"},
		{"tilde user", "~alice/x", "~alice/x"},
		{"other var", "$USER/x", "$USER/x"},
		{"other braced var", "${PATH}:/x", "${PATH}:/x"},
		{"HOME prefix of longer name", "$HOMEDIR/x", "$HOMEDIR/x"},
		{"HOME prefix with underscore", "$HOME_X", "$HOME_X"},
		{"braced longer name", "${HOMEDIR}", "${HOMEDIR}"},
		{"secret with dollars", "pa$$w0rd$", "pa$$w0rd$"},
		{"secret ending with dollar HOME-like", "k$HOMEx", "k$HOMEx"},
		{"lone dollar", "$", "$"},
		{"unterminated brace", "${HOME", "${HOME"},
		{"plain", "/usr/local/bin", "/usr/local/bin"},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := expandHomeInValue(tc.in, home); got != tc.want {
				t.Fatalf("expandHomeInValue(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExpandHomeInValueDoesNotRescanHome(t *testing.T) {
	if got := expandHomeInValue("~/a", "/srv/$HOME"); got != "/srv/$HOME/a" {
		t.Fatalf("got %q", got)
	}
	if got := expandHomeInValue("$HOME/a", "/srv/$HOME"); got != "/srv/$HOME/a" {
		t.Fatalf("got %q", got)
	}
}

func TestExpandCustomEnvHome(t *testing.T) {
	pinCustomEnvHome(t, "/home/runner", nil)
	in := &AgentData{
		ID: "agent-1",
		CustomEnv: map[string]string{
			"PI_CODING_AGENT_DIR": "$HOME/.pi/agent-multica",
			"TOOL_HOME":           "~/tool",
			"API_KEY":             "sk-$abc~def",
			"OTHER":               "$USER",
		},
	}
	out := expandCustomEnvHome(in, nil)
	want := map[string]string{
		"PI_CODING_AGENT_DIR": "/home/runner/.pi/agent-multica",
		"TOOL_HOME":           "/home/runner/tool",
		"API_KEY":             "sk-$abc~def",
		"OTHER":               "$USER",
	}
	for k, v := range want {
		if out.CustomEnv[k] != v {
			t.Errorf("%s = %q, want %q", k, out.CustomEnv[k], v)
		}
	}
	if out.ID != "agent-1" {
		t.Errorf("other fields not carried over: ID = %q", out.ID)
	}
	if in.CustomEnv["PI_CODING_AGENT_DIR"] != "$HOME/.pi/agent-multica" {
		t.Errorf("input agent was mutated: %q", in.CustomEnv["PI_CODING_AGENT_DIR"])
	}
}

func TestExpandCustomEnvHomeUnchangedWithoutHomeForms(t *testing.T) {
	pinCustomEnvHome(t, "", errors.New("must not be called"))
	in := &AgentData{CustomEnv: map[string]string{"A": "plain", "B": "pa$$word", "C": "x~y"}}
	if out := expandCustomEnvHome(in, nil); out != in {
		t.Fatal("agent without $HOME / ~ forms should be returned as is")
	}
	if out := expandCustomEnvHome(nil, nil); out != nil {
		t.Fatal("nil agent should stay nil")
	}
	empty := &AgentData{}
	if out := expandCustomEnvHome(empty, nil); out != empty {
		t.Fatal("agent without custom_env should be returned as is")
	}
}

func TestExpandCustomEnvHomeEmptyHomeKeepsValuesAndWarns(t *testing.T) {
	for _, tc := range []struct {
		name string
		home string
		err  error
	}{
		{"empty home", "", nil},
		{"lookup error", "", errors.New("$HOME is not defined")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinCustomEnvHome(t, tc.home, tc.err)
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, nil))
			in := &AgentData{CustomEnv: map[string]string{
				"PI_CODING_AGENT_DIR": "$HOME/.pi/agent-multica",
				"TOOL_HOME":           "~/tool",
				"PLAIN":               "x",
			}}
			out := expandCustomEnvHome(in, logger)
			if out.CustomEnv["PI_CODING_AGENT_DIR"] != "$HOME/.pi/agent-multica" || out.CustomEnv["TOOL_HOME"] != "~/tool" || out.CustomEnv["PLAIN"] != "x" {
				t.Fatalf("values changed without a home: %v", out.CustomEnv)
			}
			logged := buf.String()
			if strings.Count(logged, "\n") != 1 || !strings.Contains(logged, "level=WARN") {
				t.Fatalf("want exactly one warning line, got %q", logged)
			}
			if !strings.Contains(logged, "PI_CODING_AGENT_DIR") || !strings.Contains(logged, "TOOL_HOME") || strings.Contains(logged, "PLAIN") {
				t.Fatalf("warning should name only the affected keys: %q", logged)
			}
			if strings.Contains(logged, ".pi/agent-multica") || strings.Contains(logged, "~/tool") {
				t.Fatalf("warning must not include values: %q", logged)
			}
		})
	}
}
