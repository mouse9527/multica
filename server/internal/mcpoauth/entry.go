// Added by the mouse9527/multica fork: OAuth as an auth mode of MCP entries (M-269).
// Modified for the mouse9527/multica fork: pre-registered OAuth clients (M-295).
// Modified for the mouse9527/multica fork: manual endpoints, resource and audience (M-295 stage 2).
// Modified for the mouse9527/multica fork: fixed request headers on OAuth entries (M-820).

package mcpoauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// An MCP server entry — a value under mcpServers in an agent's mcp_config, or
// a workspace MCP library entry — uses OAuth when it declares
//
//	"auth": {"type": "oauth", "scope": "optional scopes"}
//
// next to its "url", optionally with a pre-registered client (ClientConfig)
// and fixed "headers" sent with every call. The entry itself holds no OAuth
// credential: the tokens are in mcp_oauth_connection, keyed by the entry's
// ref and the connecting user, and a pre-registered client's secret is in
// mcp_oauth_entry_client. Its fixed headers are plain settings, stored and shown
// as written.
const AuthTypeOAuth = "oauth"

// A ref names the entry a connection belongs to:
//
//	ws:<workspace_mcp_server.id>   a workspace library entry
//	agent:<agent id>:<entry name>  an entry of one agent's own mcp_config
//
// A workspace entry is connected once per user and shared by every agent of
// that user it is bound to; an agent's own entry is connected per agent.
const (
	workspaceRefPrefix = "ws:"
	agentRefPrefix     = "agent:"
)

// entryNamePattern is the name an OAuth entry may have: it becomes part of an
// agent ref and of the daemon's local proxy route.
var entryNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func WorkspaceRef(serverID string) string { return workspaceRefPrefix + serverID }

func AgentRef(agentID, name string) string { return AgentRefPrefix(agentID) + name }

// AgentRefPrefix is what every ref of the agent's own entries starts with.
func AgentRefPrefix(agentID string) string { return agentRefPrefix + agentID + ":" }

// Ref is a parsed ref: exactly one of WorkspaceServerID and AgentID is set.
type Ref struct {
	WorkspaceServerID string
	AgentID           string
	Name              string
}

// ParseRef reads a ref. Ids must be canonical UUID strings, so a ref has one
// spelling and compares as a string.
func ParseRef(ref string) (Ref, bool) {
	if id, ok := strings.CutPrefix(ref, workspaceRefPrefix); ok {
		if !isCanonicalUUID(id) {
			return Ref{}, false
		}
		return Ref{WorkspaceServerID: id}, true
	}
	rest, ok := strings.CutPrefix(ref, agentRefPrefix)
	if !ok {
		return Ref{}, false
	}
	agentID, name, ok := strings.Cut(rest, ":")
	if !ok || !isCanonicalUUID(agentID) || !entryNamePattern.MatchString(name) {
		return Ref{}, false
	}
	return Ref{AgentID: agentID, Name: name}, true
}

// A proxy handle names an entry together with the URL a claim gave a
// daemon's proxy for it: ref + "~" + URLDigest(url). The daemon passes it back
// verbatim when it fetches a token, so the server can refuse a token for any
// URL but the one that proxy sends to — the entry may be edited, and
// reconnected for its new URL, while the task still runs. "~" is unreserved,
// so the handle survives path escaping unchanged.
const proxyHandleSeparator = "~"

// URLDigest identifies an entry URL without spelling it out: hex SHA-256.
func URLDigest(entryURL string) string {
	sum := sha256.Sum256([]byte(entryURL))
	return hex.EncodeToString(sum[:])
}

// ProxyHandle is the handle for ref proxied to entryURL.
func ProxyHandle(ref, entryURL string) string {
	return ref + proxyHandleSeparator + URLDigest(entryURL)
}

// ParseProxyHandle splits a handle into its ref and URL digest.
func ParseProxyHandle(handle string) (ref, digest string, ok bool) {
	ref, digest, found := strings.Cut(handle, proxyHandleSeparator)
	if !found || len(digest) != sha256.Size*2 || strings.Trim(digest, "0123456789abcdef") != "" {
		return "", "", false
	}
	if _, valid := ParseRef(ref); !valid {
		return "", "", false
	}
	return ref, digest, true
}

func isCanonicalUUID(s string) bool {
	parsed, err := uuid.Parse(s)
	return err == nil && parsed.String() == s
}

// Entry is an OAuth MCP entry as a claim or a connect uses it.
type Entry struct {
	URL   string
	Scope string
	// Client is how the connect obtains its OAuth client.
	Client ClientConfig
	// Server overrides what the connect discovers about the authorization
	// server.
	Server ServerConfig
	// Headers are fixed request headers sent with every call to the MCP
	// server, next to the OAuth token. Never Authorization: that one is the
	// token's. Nil when the entry has none.
	Headers map[string]string
	// Disabled is an entry switched off with "enabled": false or
	// "disabled": true; it is not mounted, so it needs no token.
	Disabled bool
}

// IsOAuthEntry reports whether raw asks for OAuth: an "auth" object whose
// type is "oauth" in any letter case. It is deliberately looser than
// ParseEntry, so an entry that only nearly follows the format is still
// treated as OAuth — withheld with a notice — and never mounted as a plain
// unauthenticated server.
func IsOAuthEntry(raw json.RawMessage) bool {
	var entry struct {
		Auth json.RawMessage `json:"auth"`
	}
	if json.Unmarshal(raw, &entry) != nil || !isJSONObject(entry.Auth) {
		return false
	}
	var auth struct {
		Type any `json:"type"`
	}
	if json.Unmarshal(entry.Auth, &auth) != nil {
		return false
	}
	kind, _ := auth.Type.(string)
	return strings.EqualFold(strings.TrimSpace(kind), AuthTypeOAuth)
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// ParseEntry reads an OAuth entry strictly. Every failure wraps
// ErrInvalidInput and its text names the field, never a value: entries can
// carry credentials.
func ParseEntry(raw json.RawMessage) (Entry, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return Entry{}, fmt.Errorf("%w: the entry must be a JSON object", ErrInvalidInput)
	}
	var auth map[string]json.RawMessage
	if err := json.Unmarshal(fields["auth"], &auth); err != nil || auth == nil {
		return Entry{}, fmt.Errorf("%w: auth must be an object", ErrInvalidInput)
	}
	// An entry that declares "auth" asks for a specific mode; without a
	// type it is not something to save and later mount as a plain server.
	if _, ok := auth["type"]; !ok {
		return Entry{}, fmt.Errorf("%w: auth.type must be %q", ErrInvalidInput, AuthTypeOAuth)
	}
	var out Entry
	for key, value := range auth {
		switch key {
		case "type":
			var kind string
			if json.Unmarshal(value, &kind) != nil || kind != AuthTypeOAuth {
				return Entry{}, fmt.Errorf("%w: auth.type must be %q", ErrInvalidInput, AuthTypeOAuth)
			}
		case "scope":
			if json.Unmarshal(value, &out.Scope) != nil {
				return Entry{}, fmt.Errorf("%w: auth.scope must be a string", ErrInvalidInput)
			}
			out.Scope = strings.TrimSpace(out.Scope)
			if err := validateScope(out.Scope); err != nil {
				return Entry{}, err
			}
		default:
			known, err := parseClientField(key, value, &out.Client)
			if err == nil && !known {
				known, err = parseServerField(key, value, &out.Server)
			}
			if err != nil {
				return Entry{}, err
			}
			if !known {
				return Entry{}, fmt.Errorf("%w: auth.%s is not supported", ErrInvalidInput, key)
			}
		}
	}
	if err := validateAuthorization(out.Client, out.Server); err != nil {
		return Entry{}, err
	}
	if _, ok := fields["command"]; ok {
		return Entry{}, fmt.Errorf("%w: OAuth needs a remote (HTTP) MCP server, not a command", ErrInvalidInput)
	}
	if rawType, ok := fields["type"]; ok {
		var kind string
		if json.Unmarshal(rawType, &kind) != nil {
			return Entry{}, fmt.Errorf("%w: type must be a string", ErrInvalidInput)
		}
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "http", "streamable-http":
		default:
			return Entry{}, fmt.Errorf("%w: OAuth needs type \"http\"", ErrInvalidInput)
		}
	}
	if rawHeaders, ok := fields["headers"]; ok {
		headers, err := parseFixedHeaders(rawHeaders)
		if err != nil {
			return Entry{}, err
		}
		out.Headers = headers
	}
	var rawURL string
	if err := json.Unmarshal(fields["url"], &rawURL); err != nil {
		return Entry{}, fmt.Errorf("%w: url is required", ErrInvalidInput)
	}
	u, err := ValidateServerURL(rawURL)
	if err != nil {
		return Entry{}, err
	}
	out.URL = u.String()
	var enabled, disabled bool
	if raw, ok := fields["enabled"]; ok && json.Unmarshal(raw, &enabled) == nil && !enabled {
		out.Disabled = true
	}
	if raw, ok := fields["disabled"]; ok && json.Unmarshal(raw, &disabled) == nil && disabled {
		out.Disabled = true
	}
	return out, nil
}

// oauthHeaderName is the header the OAuth token is sent in; an entry cannot
// set it as a fixed header.
const oauthHeaderName = "Authorization"

// connectionManagedHeaders cannot be fixed headers: the HTTP transport writes
// them from the request itself (Host, Content-Length, the hop-by-hop
// headers), or the runtime's MCP client sets them per call (content
// negotiation, the MCP session and protocol version), so a configured value
// would be dropped or would break the session. Keys are lower case.
var connectionManagedHeaders = map[string]string{
	"host": "Host", "content-length": "Content-Length", "transfer-encoding": "Transfer-Encoding",
	"trailer": "Trailer", "te": "TE", "connection": "Connection", "keep-alive": "Keep-Alive",
	"proxy-connection": "Proxy-Connection", "upgrade": "Upgrade",
	"proxy-authorization": "Proxy-Authorization", "proxy-authenticate": "Proxy-Authenticate",
	"content-type": "Content-Type", "accept": "Accept",
	"mcp-session-id": "Mcp-Session-Id", "mcp-protocol-version": "Mcp-Protocol-Version", "last-event-id": "Last-Event-ID",
}

// ReservedFixedHeader reports whether name cannot be a fixed header of an
// OAuth entry, and the spelling to name it by: Authorization (the token's)
// or a header the connection manages.
func ReservedFixedHeader(name string) (string, bool) {
	folded := strings.ToLower(strings.TrimSpace(name))
	if folded == strings.ToLower(oauthHeaderName) {
		return oauthHeaderName, true
	}
	reserved, ok := connectionManagedHeaders[folded]
	return reserved, ok
}

// parseFixedHeaders reads an OAuth entry's "headers": an object of string
// values whose names are valid HTTP field names, none of them reserved
// (ReservedFixedHeader), and no two the same name in different letter case.
// An empty object is no headers. Errors name the field, never a value.
func parseFixedHeaders(raw json.RawMessage) (map[string]string, error) {
	var headers map[string]string
	if err := json.Unmarshal(raw, &headers); err != nil {
		return nil, fmt.Errorf("%w: headers must be an object of string values", ErrInvalidInput)
	}
	if len(headers) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(headers))
	for name, value := range headers {
		if !validHeaderName(name) {
			return nil, fmt.Errorf("%w: headers: a header name is not a valid HTTP header name", ErrInvalidInput)
		}
		if reserved, ok := ReservedFixedHeader(name); ok {
			if reserved == oauthHeaderName {
				return nil, fmt.Errorf("%w: headers: %s is set by OAuth and cannot be a fixed header", ErrInvalidInput, oauthHeaderName)
			}
			return nil, fmt.Errorf("%w: headers: %s is managed by the HTTP connection and cannot be a fixed header", ErrInvalidInput, reserved)
		}
		folded := strings.ToLower(name)
		if seen[folded] {
			return nil, fmt.Errorf("%w: headers: %q is set more than once", ErrInvalidInput, name)
		}
		seen[folded] = true
		if !validHeaderValue(value) {
			return nil, fmt.Errorf("%w: headers: the value of %q is not a valid HTTP header value", ErrInvalidInput, name)
		}
	}
	return headers, nil
}

// validHeaderName reports whether name is an RFC 9110 field name (a token).
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validHeaderValue reports whether value can be sent as a field value: no
// control characters other than horizontal tab, so no line breaks.
func validHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if c := value[i]; (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

// ValidateEntryForSave checks one entry as it is saved. An entry without an
// "auth" field is not this package's and passes untouched; one with it must
// be a well-formed OAuth entry whose URL passes the address rules that can be
// checked without a DNS lookup (EntryURLAllowed), and so must the issuer of a
// pre-registered client.
func ValidateEntryForSave(ctx context.Context, raw json.RawMessage) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil // not an object: the caller's own validation owns that
	}
	if _, ok := fields["auth"]; !ok {
		return nil
	}
	entry, err := ParseEntry(raw)
	if err != nil {
		return err
	}
	if err := EntryURLAllowed(ctx, entry.URL); err != nil {
		return err
	}
	if entry.Client.Issuer != "" {
		if err := issuerAllowed(ctx, entry.Client.Issuer); err != nil {
			return err
		}
	}
	if entry.Server.ManualEndpoints() {
		if err := endpointAllowed(ctx, "authorization_endpoint", entry.Server.AuthorizationEndpoint); err != nil {
			return err
		}
		return endpointAllowed(ctx, "token_endpoint", entry.Server.TokenEndpoint)
	}
	return nil
}

// ValidateConfigForSave runs ValidateEntryForSave over every entry of an
// agent's mcp_config, in both containers ("mcpServers" and the legacy
// "mcp"). The name of an OAuth entry there becomes part of its ref, so it
// must also match entryNamePattern. A document that does not parse is left to
// the caller.
func ValidateConfigForSave(ctx context.Context, raw json.RawMessage) error {
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	for _, container := range []string{"mcpServers", "mcp"} {
		var servers map[string]json.RawMessage
		if json.Unmarshal(doc[container], &servers) != nil {
			continue
		}
		for name, entry := range servers {
			if err := ValidateEntryForSave(ctx, entry); err != nil {
				return fmt.Errorf("MCP server %q: %w", name, err)
			}
			if IsOAuthEntry(entry) && !ValidEntryName(name) {
				return fmt.Errorf("MCP server %q: %w: the name of an OAuth entry must be 1 to 64 letters, digits, '-' or '_'", name, ErrInvalidInput)
			}
		}
	}
	return nil
}

// ValidEntryName reports whether name can be part of an agent ref.
func ValidEntryName(name string) bool { return entryNamePattern.MatchString(name) }
