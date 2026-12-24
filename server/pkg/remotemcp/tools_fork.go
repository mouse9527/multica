// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package remotemcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// maxListedTools bounds how many tools one ServerTools answer has. Session's
// page and response limits apply first; this one is about what a page can show.
const maxListedTools = 1000

// ErrEndpointNotAllowed: the endpoint fails ValidatePublicHTTPSEndpoint, so
// nothing was sent to it.
var ErrEndpointNotAllowed = errors.New("remote MCP endpoint is not an allowed address")

// ServerTool is what a person is shown about a tool: the server's own text. A
// text that repeats what the server was sent (sentValues) is withheld: it is
// empty and marked. The whole text goes, not just the value, because around a
// gap a short value could be told from the rest.
type ServerTool struct {
	Name                string `json:"name"`
	NameWithheld        bool   `json:"name_withheld,omitempty"`
	Description         string `json:"description"`
	DescriptionWithheld bool   `json:"description_withheld,omitempty"`
}

// ServerTools returns the tools the server at rawEndpoint lists, in its order.
// It sends initialize, notifications/initialized and tools/list, and never
// calls a tool. The endpoint rules and limits are OpenSession's and ListTools';
// more than maxListedTools tools, or more than MaxResponseBytes of names and
// descriptions, is ErrResponseTooLarge.
//
// Whoever sees the tools may not be allowed to see the headers; see ServerTool
// for what is withheld.
//
// Other errors can quote the server; they are for classifying, not for showing
// or logging.
func ServerTools(ctx context.Context, rawEndpoint string, headers http.Header) ([]ServerTool, error) {
	if _, err := ValidatePublicHTTPSEndpoint(ctx, rawEndpoint, nil, nil); err != nil {
		// A name that does not resolve says nothing about whether the address
		// is allowed.
		var lookup *net.DNSError
		if ctx.Err() != nil || errors.As(err, &lookup) {
			return nil, err
		}
		return nil, ErrEndpointNotAllowed
	}
	session, err := OpenSession(ctx, rawEndpoint, headers)
	if err != nil {
		return nil, err
	}
	defer session.client.CloseIdleConnections()
	listed, err := session.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	tools := make([]ServerTool, 0, min(len(listed), maxListedTools))
	size := 0
	for _, raw := range listed {
		var received struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal(raw, &received); err != nil {
			return nil, fmt.Errorf("decode tool: %w", err)
		}
		if strings.TrimSpace(received.Name) == "" {
			continue
		}
		size += len(received.Name) + len(received.Description)
		if len(tools) == maxListedTools || size > MaxResponseBytes {
			return nil, ErrResponseTooLarge
		}
		tools = append(tools, ServerTool{Name: received.Name, Description: received.Description})
	}
	if selectsServer(headers.Values(serversHeader), tools) {
		headers = headers.Clone()
		headers.Del(serversHeader)
	}
	sent := sentValues(session.endpoint, headers)
	for i := range tools {
		tool := &tools[i]
		if tool.NameWithheld, err = sent.appearIn(ctx, tool.Name); err != nil {
			return nil, err
		}
		if tool.DescriptionWithheld, err = sent.appearIn(ctx, tool.Description); err != nil {
			return nil, err
		}
		if tool.NameWithheld {
			tool.Name = ""
		}
		if tool.DescriptionWithheld {
			tool.Description = ""
		}
	}
	return tools, nil
}

// serversHeader names the server a client wants from a LiteLLM gateway, which
// then puts that name and a "-" in front of the name of every tool:
// https://docs.litellm.ai/docs/mcp
const serversHeader = "X-Mcp-Servers"

// selectsServer reports whether the values of serversHeader are the name of a
// server and no credential, so that tools may repeat it. The header's name does
// not settle that, since another server may read a key from it. That each tool
// has the value as its prefix does: the server uses it as a name.
//
// Other settings count as credentials, because nothing in the answer tells them
// apart. LiteLLM reads any other X-Mcp-{server}-{header} as a header for one of
// its servers, so what is a setting to one server (X-Mcp-Exclude-Tools to
// GitHub's) can be a key to another.
func selectsServer(values []string, tools []ServerTool) bool {
	// Only a value of one word: "Bearer x" is a credential, and LiteLLM's
	// prefix has no spaces.
	if len(values) != 1 || len(strings.Fields(values[0])) != 1 {
		return false
	}
	for _, tool := range tools {
		prefix, _, found := strings.Cut(tool.Name, "-")
		if !found || !strings.EqualFold(prefix, strings.TrimSpace(values[0])) {
			return false
		}
	}
	return true
}

// sentValueSet are texts, in lower case, that must not come back.
type sentValueSet []string

// minKeySegment is how long a segment of the endpoint's path is to count as a key.
const minKeySegment = 16

// sentValues are the texts of a request to endpoint with headers that a server
// may not pass on to whoever reads its tools, whatever their length:
//
//   - every header value, since any of them can be a key (ServerTools leaves
//     out a header that selectsServer);
//   - the credential after a scheme ("Bearer x"), with and without padding;
//   - both halves of a Basic credential or of an "id:secret";
//   - the values of Authorization parameters and of cookies;
//   - every segment of the endpoint's path of minKeySegment characters or more,
//     whatever it looks like. The host, and shorter segments such as "mcp" or
//     "github", are no credential, and a description may well mention them.
//
// This is against a server that repeats what it got, say in a diagnostic tool.
// One that wants to give a credential away can always disguise it.
func sentValues(endpoint *url.URL, headers http.Header) sentValueSet {
	var set sentValueSet
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || !utf8.ValidString(text) {
			return
		}
		set = append(set, strings.ToLower(text), strings.ToLower(url.QueryEscape(text)))
	}
	// addPair adds a credential and, if it is "id:secret", both: services put
	// the key in either.
	addPair := func(credential string) {
		id, secret, _ := strings.Cut(credential, ":")
		add(credential)
		add(id)
		add(secret)
	}
	// addParameters adds the values of name=value pairs. The "=" that pads
	// base64 is not one.
	addParameters := func(pairs, separators string) {
		for _, pair := range strings.FieldsFunc(pairs, func(r rune) bool { return strings.ContainsRune(separators, r) }) {
			if _, value, ok := strings.Cut(pair, "="); ok && strings.Trim(value, "= ") != "" {
				add(strings.Trim(value, `" `))
			}
		}
	}
	for name, values := range headers {
		name = http.CanonicalHeaderKey(name)
		for _, value := range values {
			value = strings.TrimSpace(value)
			add(value)
			scheme, credential, found := strings.Cut(value, " ")
			scheme = strings.ToLower(scheme)
			switch {
			case name == "Authorization" && !found:
				addPair(value)
			case name == "Authorization", slices.Contains([]string{"basic", "bearer", "token", "apikey", "api-key", "key"}, scheme):
				credential = strings.TrimSpace(credential)
				unpadded := strings.TrimRight(credential, "=")
				addPair(credential)
				add(unpadded)
				if scheme != "basic" {
					break
				}
				for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
					if decoded, err := encoding.DecodeString(unpadded); err == nil {
						addPair(string(decoded))
					}
				}
			}
			switch name {
			case "Authorization":
				addParameters(value, " ,;")
			case "Cookie":
				addParameters(value, ";")
			}
		}
	}
	if endpoint != nil {
		for _, escaped := range strings.Split(endpoint.EscapedPath(), "/") {
			if len(escaped) < minKeySegment {
				continue
			}
			add(escaped)
			if segment, err := url.PathUnescape(escaped); err == nil {
				add(segment)
			}
		}
	}
	slices.Sort(set)
	return slices.Compact(set)
}

// appearIn reports whether text has any of the set's values, in any letter
// case. It reads text at most once for each value, stops at the first one found
// and between two values when ctx has ended, and collects nothing.
func (set sentValueSet) appearIn(ctx context.Context, text string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	text = strings.ToLower(text)
	for _, value := range set {
		if strings.Contains(text, value) {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	return false, nil
}
