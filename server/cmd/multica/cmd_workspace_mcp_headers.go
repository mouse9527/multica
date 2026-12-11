// Added by the mouse9527/multica fork: fixed request headers on OAuth entries (M-820).

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

// workspaceMcpOAuthHeader is the header an OAuth entry's token is sent in. It
// cannot be one of the entry's fixed headers.
const workspaceMcpOAuthHeader = "Authorization"

// addWorkspaceMcpHeaderFlags registers --header on add and update, and
// --remove-header on update.
func addWorkspaceMcpHeaderFlags(cmd *cobra.Command, withRemove bool) {
	cmd.Flags().StringArray("header", nil, `Set a fixed request header on the entry, as "Name: value" (repeatable). On an OAuth entry these are sent next to the OAuth token, and Authorization cannot be set`)
	if withRemove {
		cmd.Flags().StringArray("remove-header", nil, "Remove a fixed request header from the entry by name (repeatable)")
	}
}

// workspaceMcpHeaderChange is what --header and --remove-header ask for.
type workspaceMcpHeaderChange struct {
	set    [][2]string
	remove []string
}

func (c workspaceMcpHeaderChange) empty() bool { return len(c.set) == 0 && len(c.remove) == 0 }

// workspaceMcpHeaderFlags reads --header and, where registered,
// --remove-header. Errors name the flag value's header name, never its value.
func workspaceMcpHeaderFlags(cmd *cobra.Command) (workspaceMcpHeaderChange, error) {
	var change workspaceMcpHeaderChange
	if cmd.Flags().Lookup("header") != nil {
		values, _ := cmd.Flags().GetStringArray("header")
		for _, raw := range values {
			name, value, ok := strings.Cut(raw, ":")
			name = strings.TrimSpace(name)
			if !ok || name == "" {
				return change, errors.New(`--header must be "Name: value"`)
			}
			change.set = append(change.set, [2]string{name, strings.TrimSpace(value)})
		}
	}
	if cmd.Flags().Lookup("remove-header") != nil {
		values, _ := cmd.Flags().GetStringArray("remove-header")
		for _, raw := range values {
			name := strings.TrimSpace(raw)
			if name == "" {
				return change, errors.New("--remove-header needs a header name")
			}
			change.remove = append(change.remove, name)
		}
	}
	return change, nil
}

// applyWorkspaceMcpHeaders applies the change to the entry's "headers": a
// removed name goes in any letter case, a set name replaces the same name in
// any letter case, and an entry left with no headers has no "headers" key.
// On an OAuth entry Authorization is refused, as the server does.
func applyWorkspaceMcpHeaders(entry json.RawMessage, change workspaceMcpHeaderChange) (json.RawMessage, error) {
	if change.empty() {
		return entry, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(entry, &fields); err != nil || fields == nil {
		return nil, errors.New("the server entry must be a JSON object")
	}
	headers := map[string]string{}
	if raw, ok := fields["headers"]; ok {
		if err := json.Unmarshal(raw, &headers); err != nil {
			// Never wrap: the error can echo a header value.
			return nil, errors.New(`the entry's "headers" must be an object of string values`)
		}
		if headers == nil {
			headers = map[string]string{}
		}
	}
	drop := func(name string) {
		for existing := range headers {
			if strings.EqualFold(existing, name) {
				delete(headers, existing)
			}
		}
	}
	for _, name := range change.remove {
		drop(name)
	}
	for _, header := range change.set {
		drop(header[0])
		headers[header[0]] = header[1]
	}
	if workspaceMcpEntryUsesOAuth(fields) {
		for name := range headers {
			if strings.EqualFold(name, workspaceMcpOAuthHeader) {
				return nil, fmt.Errorf("%s is set by OAuth and cannot be a fixed header of an OAuth entry", workspaceMcpOAuthHeader)
			}
		}
	}
	if len(headers) == 0 {
		delete(fields, "headers")
	} else {
		raw, err := json.Marshal(headers)
		if err != nil {
			return nil, err
		}
		fields["headers"] = raw
	}
	return json.Marshal(fields)
}

// workspaceMcpEntryUsesOAuth reports whether the entry asks for OAuth: an
// "auth" object whose type is "oauth" in any letter case.
func workspaceMcpEntryUsesOAuth(fields map[string]json.RawMessage) bool {
	var auth struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(fields["auth"], &auth) != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(auth.Type), "oauth")
}

// fetchWorkspaceMcpServerConfig reads the saved entry of a library server
// (owners and admins only) and its revision, for an update that changes only
// its headers. The update sends the revision back as base_revision, so the
// server refuses it if someone changed the entry in between rather than the
// CLI overwriting their change. The entry is never printed.
func fetchWorkspaceMcpServerConfig(ctx context.Context, client *cli.APIClient, wsID, serverID string) (json.RawMessage, string, error) {
	var saved struct {
		Config   json.RawMessage `json:"config"`
		Revision string          `json:"revision"`
	}
	path := "/api/workspaces/" + wsID + "/mcp-servers/" + url.PathEscape(serverID) + "/config"
	if err := client.GetJSON(ctx, path, &saved); err != nil {
		return nil, "", fmt.Errorf("read workspace mcp server: %w", err)
	}
	if len(saved.Config) == 0 {
		return nil, "", errors.New("read workspace mcp server: the server returned no entry")
	}
	if saved.Revision == "" {
		// Without a revision the write could overwrite a concurrent change.
		return nil, "", errors.New("read workspace mcp server: the server does not support editing headers alone; pass the whole entry with --server-config-file")
	}
	return saved.Config, saved.Revision, nil
}
