// Added by the mouse9527/multica fork: sign in to an MCP server from a chat (M-1070).

// Package mcpsignin is what an agent is told about an OAuth MCP server whose
// sign-in is missing or no longer valid, and the link it passes on.
//
// The link names an entry of an agent's MCP config, nothing else: no URL, no
// token. A Multica chat shows it as a line with a sign-in button, whose state
// and permission come from the server's existing connection endpoints
// (/api/agents/{id}/mcp-oauth); every other surface shows its label as text.
// The server (the claim, the Super Agent note) and the daemon (the prompt, the
// OAuth proxy) share this package, so it imports neither.
package mcpsignin

import (
	"fmt"
	"net/url"
	"strings"
)

// States of a server that needs signing in.
const (
	// StateNotConnected: the agent's owner has never signed in to it.
	StateNotConnected = "not_connected"
	// StateNeedsReconnect: the sign-in expired, was revoked, or no longer
	// matches the entry.
	StateNeedsReconnect = "needs_reconnect"
)

// Server is one OAuth MCP server left out of a run until the agent's owner
// signs in.
type Server struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// Href is the link target for the entry the agent runs with under name. The
// web and desktop chats read it back in
// packages/views/mcp-oauth/mcp-sign-in-href.ts.
func Href(agentID, name string) string {
	return "mention://mcp/" + url.PathEscape(agentID) + "/" + url.PathEscape(name)
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`)

// Link is the Markdown link an agent copies. Its label is a sentence, because
// it is all that a surface without the button shows.
func Link(agentID string, server Server) string {
	label := server.Name + " needs signing in again"
	if server.State == StateNotConnected {
		label = server.Name + " needs signing in"
	}
	return "[" + labelEscaper.Replace(label) + "](" + Href(agentID, server.Name) + ")"
}

// Surface is where the run's reply is read.
type Surface int

const (
	// SurfaceOther is an issue, a doc or anything else that shows the link as
	// text.
	SurfaceOther Surface = iota
	// SurfaceChat is a chat in Multica, which shows the button.
	SurfaceChat
	// SurfaceChannel is a chat carried by another app, where the link leads
	// nowhere.
	SurfaceChannel
)

// PromptBlock tells a run which MCP servers it is missing for want of a
// sign-in, and how to say so. It is "" when there are none.
func PromptBlock(agentID string, servers []Server, surface Surface) string {
	if len(servers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## MCP servers that need signing in\n\n")
	b.WriteString("These MCP servers were left out of this run, so their tools are missing from your tool list: ")
	b.WriteString("the sign-in they run on is missing or no longer valid. ")
	b.WriteString("Only this agent's owner can sign in, in person; retrying or looking for the tools elsewhere will not help. This is about this run only.\n\n")
	for _, server := range servers {
		reason := "the sign-in expired, was revoked, or no longer matches its settings"
		if server.State == StateNotConnected {
			reason = "nobody has signed in to it yet"
		}
		fmt.Fprintf(&b, "- %q: %s.", server.Name, reason)
		if surface != SurfaceChannel {
			fmt.Fprintf(&b, " Link: %s", Link(agentID, server))
		}
		b.WriteString("\n")
	}
	b.WriteString("\nMention one only when it matters to what you were asked. ")
	switch surface {
	case SurfaceChat:
		b.WriteString("Then put its link on a line of its own in your reply: this chat shows it as a line with a sign-in button, which changes to connected once they have signed in, so do not send them to the settings. ")
		b.WriteString(linkRules)
	case SurfaceChannel:
		b.WriteString("Then ask for the sign-in in words: it is done in Multica, under Settings, MCP servers.")
	default:
		b.WriteString("Then say in words what you could not do and why, and include its link: here it shows as text, but an agent that tells the owner in a chat can copy it, and the chat shows a sign-in button. ")
		b.WriteString(linkRules)
	}
	b.WriteString("\n\n")
	return b.String()
}

const linkRules = "You may translate the link's label; copy its target exactly, and never put it in code. The link carries no credential."

// RelayNote tells a Super Agent to pass on the link another run reported.
const RelayNote = "When an issue reports an MCP server that needs signing in and the owner has to do it, " +
	"copy its `mention://mcp/...` link, target unchanged, onto a line of its own in your reply here: this chat shows it as a sign-in button. " +
	"A to-do shows it only as text, so if you add one, still put the link in the reply. " +
	"With no link in the report, build it as `references/mentions.md` in the `multica-platform` skill says.\n"

// ToolError is what a tool call gets when the sign-in stopped working during
// the run.
func ToolError(agentID, name string) string {
	return fmt.Sprintf("MCP server %q needs signing in again: its sign-in expired or was revoked during this run. "+
		"Only this agent's owner can do it, so retrying will not help. "+
		"If it matters to what you were asked, tell them with this link on a line of its own, target unchanged; a Multica chat shows it as a sign-in button: %s",
		name, Link(agentID, Server{Name: name, State: StateNeedsReconnect}))
}
