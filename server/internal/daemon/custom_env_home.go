// This file belongs to the mouse9527/multica fork (not present upstream), M-830.

package daemon

import (
	"log/slog"
	"os"
	"sort"
	"strings"
)

// customEnvHomeDir resolves the home directory custom_env values expand
// against. A variable so tests can pin it; production reads the daemon's own
// home (HOME on Unix, USERPROFILE on Windows).
var customEnvHomeDir = os.UserHomeDir

// expandCustomEnvHome returns a copy of agent whose CustomEnv values have
// $HOME, ${HOME}, and a leading ~ or ~/ replaced with the home directory of
// the machine the daemon runs on, so one agent configuration works on every
// runtime (a Mac and a container have different homes).
//
// The expansion is deliberately narrow: any other $NAME, a $HOME that is the
// prefix of a longer name ($HOMEDIR), and a ~ anywhere but the start are kept
// verbatim, so values that merely contain $ or ~ (API keys, passwords) pass
// through untouched. When the home cannot be resolved, values stay as they
// were and one warning names the affected keys (never their values); the
// task still runs.
//
// The agent passed in is never mutated: it may be shared with other code that
// still reads the claim as received.
func expandCustomEnvHome(agent *AgentData, logger *slog.Logger) *AgentData {
	if agent == nil || len(agent.CustomEnv) == 0 {
		return agent
	}
	var pending []string
	for k, v := range agent.CustomEnv {
		if customEnvValueUsesHome(v) {
			pending = append(pending, k)
		}
	}
	if len(pending) == 0 {
		return agent
	}
	home, err := customEnvHomeDir()
	if err != nil || home == "" {
		if logger != nil {
			sort.Strings(pending)
			logger.Warn("custom_env: home directory unavailable, $HOME / ~ left unexpanded", "keys", pending, "error", err)
		}
		return agent
	}
	env := make(map[string]string, len(agent.CustomEnv))
	for k, v := range agent.CustomEnv {
		env[k] = expandHomeInValue(v, home)
	}
	out := *agent
	out.CustomEnv = env
	return &out
}

// customEnvValueUsesHome reports whether expandHomeInValue would change v for
// a non-empty home.
func customEnvValueUsesHome(v string) bool {
	return expandHomeInValue(v, "\x00") != v
}

// expandHomeInValue applies the narrow $HOME / ~ expansion to one value. The
// home itself is inserted verbatim and never re-scanned.
func expandHomeInValue(v, home string) string {
	var b strings.Builder
	switch {
	case v == "~":
		return home
	case strings.HasPrefix(v, "~/"):
		b.WriteString(home)
		v = v[1:]
	}
	if !strings.Contains(v, "$") {
		if b.Len() == 0 {
			return v
		}
		b.WriteString(v)
		return b.String()
	}
	for i := 0; i < len(v); {
		if v[i] == '$' {
			rest := v[i+1:]
			if strings.HasPrefix(rest, "{HOME}") {
				b.WriteString(home)
				i += len("${HOME}")
				continue
			}
			if strings.HasPrefix(rest, "HOME") && (len(rest) == len("HOME") || !isEnvNameByte(rest[len("HOME")])) {
				b.WriteString(home)
				i += len("$HOME")
				continue
			}
		}
		b.WriteByte(v[i])
		i++
	}
	return b.String()
}

func isEnvNameByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
