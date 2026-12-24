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
	"regexp"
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

// ServerTool is what a person is shown about a tool. Both fields are the
// server's own text, without the credentials it was sent.
type ServerTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ServerTools returns the tools the server at rawEndpoint lists, in its order.
// It sends initialize, notifications/initialized and tools/list, and never
// calls a tool. The endpoint rules and limits are OpenSession's and ListTools';
// more than maxListedTools tools, or more than MaxResponseBytes of names and
// descriptions, is ErrResponseTooLarge.
//
// Whoever sees the tools may not be allowed to see the headers, so what was sent
// is masked where a server repeats it (sentValues).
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
	size, returned := 0, 0
	sent := sentValues(session.endpoint, headers)
	for _, raw := range listed {
		var tool ServerTool
		if err := json.Unmarshal(raw, &tool); err != nil {
			return nil, fmt.Errorf("decode tool: %w", err)
		}
		if strings.TrimSpace(tool.Name) == "" {
			continue
		}
		// Counted as received and as returned: masking can make a text longer.
		size += len(tool.Name) + len(tool.Description)
		if len(tools) == maxListedTools || size > MaxResponseBytes {
			return nil, ErrResponseTooLarge
		}
		for _, text := range []*string{&tool.Name, &tool.Description} {
			masked, ok := sent.mask(*text, MaxResponseBytes-returned)
			if !ok {
				return nil, ErrResponseTooLarge
			}
			returned += len(masked)
			*text = masked
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

const (
	sentValuePlaceholder = "[redacted]"
	// Below shortSentValue characters a value cannot be cut out of a text: what
	// is left around the gaps would tell it. Then the whole text is replaced.
	shortSentValue = 8
	// minSentSegment is how long a path segment is that may be a key; "mcp" and
	// "github" are not.
	minSentSegment = 16
)

// sentValueSet are texts that must not come back.
type sentValueSet struct {
	long  []*regexp.Regexp
	short []string
}

// sentValues are the texts of a request to endpoint with headers that a server
// may not pass on to whoever reads its tools: every header value, whatever its
// length, since any of them can be a key; the credentials within one ("Bearer
// x", Basic, parameters, cookies); the endpoint and any key in its path.
//
// This is against a server that repeats what it got, say in a diagnostic tool.
// One that wants to give a credential away can always disguise it.
func sentValues(endpoint *url.URL, headers http.Header) sentValueSet {
	texts := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || !utf8.ValidString(text) {
			return
		}
		texts[text] = true
		texts[url.QueryEscape(text)] = true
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
			scheme, rest, _ := strings.Cut(value, " ")
			scheme, rest = strings.ToLower(scheme), strings.TrimSpace(rest)
			if name == "Authorization" || slices.Contains([]string{"basic", "bearer", "token", "apikey", "api-key", "key"}, scheme) {
				add(rest)
				add(strings.TrimRight(rest, "="))
			}
			if scheme == "basic" {
				if decoded, err := base64.StdEncoding.DecodeString(rest); err == nil {
					_, password, _ := strings.Cut(string(decoded), ":")
					add(string(decoded))
					add(password)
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
		add(endpoint.String())
		for _, path := range []string{endpoint.Path, endpoint.EscapedPath()} {
			for _, segment := range strings.Split(path, "/") {
				if len(segment) >= minSentSegment {
					add(segment)
				}
			}
		}
	}

	var set sentValueSet
	for text := range texts {
		if utf8.RuneCountInString(text) < shortSentValue {
			set.short = append(set.short, text)
		} else {
			set.long = append(set.long, regexp.MustCompile(`(?i)`+regexp.QuoteMeta(text)))
		}
	}
	return set
}

// mask returns text without the set's values, or false when that would be
// longer than limit bytes; it stops there rather than building it.
func (set sentValueSet) mask(text string, limit int) (string, bool) {
	for _, value := range set.short {
		if strings.Contains(text, value) {
			return sentValuePlaceholder, len(sentValuePlaceholder) <= limit
		}
	}
	// All are looked up in the text as it came, so that one that overlaps
	// another is not missed and a placeholder is never searched.
	var found [][]int
	for _, value := range set.long {
		found = append(found, value.FindAllStringIndex(text, -1)...)
	}
	slices.SortFunc(found, func(a, b []int) int { return a[0] - b[0] })

	var out strings.Builder
	write := func(part string) bool {
		if out.Len()+len(part) > limit {
			return false
		}
		out.WriteString(part)
		return true
	}
	end := 0
	for i := 0; i < len(found); {
		start, stop := found[i][0], found[i][1]
		for i++; i < len(found) && found[i][0] < stop; i++ {
			stop = max(stop, found[i][1])
		}
		if !write(text[end:start]) || !write(sentValuePlaceholder) {
			return "", false
		}
		end = stop
	}
	if !write(text[end:]) {
		return "", false
	}
	return out.String(), true
}
