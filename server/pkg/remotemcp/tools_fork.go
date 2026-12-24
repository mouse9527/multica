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
	"unicode"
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
	size := 0
	sent := sentValues(session.endpoint, headers)
	for _, raw := range listed {
		var tool ServerTool
		if err := json.Unmarshal(raw, &tool); err != nil {
			return nil, fmt.Errorf("decode tool: %w", err)
		}
		if strings.TrimSpace(tool.Name) == "" {
			continue
		}
		size += len(tool.Name) + len(tool.Description)
		if len(tools) == maxListedTools || size > MaxResponseBytes {
			return nil, ErrResponseTooLarge
		}
		tools = append(tools, ServerTool{Name: sent.mask(tool.Name), Description: sent.mask(tool.Description)})
	}
	return tools, nil
}

const (
	sentValuePlaceholder = "[redacted]"
	// A header value shorter than minSentValue ("1", "en") is no credential,
	// and masking it would garble ordinary text.
	minSentValue = 4
	// A value shorter than wholeWordBelow is only masked as a word of its own.
	wholeWordBelow = 8
	// minSentSegment is how long a path segment is that may be a key; "mcp" and
	// "v1" are not.
	minSentSegment = 16
)

// sentValue is one text that must not come back.
type sentValue struct {
	re        *regexp.Regexp
	wholeWord bool
}

type sentValueSet []sentValue

// sentValues are the texts of a request to endpoint with headers that a server
// may not pass on to whoever reads its tools: every header value, since any of
// them can be a key, the credentials within one ("Bearer x", Basic, cookies),
// the endpoint and any key in its path.
//
// This is against a server that repeats what it got, say in a diagnostic tool.
// One that wants to give a credential away can always disguise it.
func sentValues(endpoint *url.URL, headers http.Header) sentValueSet {
	texts := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if !utf8.ValidString(text) || utf8.RuneCountInString(text) < minSentValue {
			return
		}
		texts[text] = true
		texts[url.QueryEscape(text)] = true
	}
	for name, values := range headers {
		for _, value := range values {
			value = strings.TrimSpace(value)
			add(value)
			scheme, rest, _ := strings.Cut(value, " ")
			switch strings.ToLower(scheme) {
			case "basic":
				add(rest)
				if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rest)); err == nil {
					_, password, _ := strings.Cut(string(decoded), ":")
					add(string(decoded))
					add(password)
				}
			case "bearer", "token", "apikey", "api-key", "key":
				add(rest)
			}
			// Both can hold several, as name=value.
			if name := http.CanonicalHeaderKey(name); name == "Authorization" || name == "Cookie" {
				for _, piece := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(" \t;,=:\"'", r) }) {
					if len(piece) >= wholeWordBelow {
						add(piece)
					}
				}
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

	// The longest first: masking a part would leave the rest of the whole.
	ordered := make([]string, 0, len(texts))
	for text := range texts {
		ordered = append(ordered, text)
	}
	slices.SortFunc(ordered, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	set := make(sentValueSet, 0, len(ordered))
	for _, text := range ordered {
		set = append(set, sentValue{
			re:        regexp.MustCompile(`(?i)` + regexp.QuoteMeta(text)),
			wholeWord: utf8.RuneCountInString(text) < wholeWordBelow,
		})
	}
	return set
}

func (set sentValueSet) mask(text string) string {
	for _, value := range set {
		found := value.re.FindAllStringIndex(text, -1)
		if len(found) == 0 {
			continue
		}
		var out strings.Builder
		end := 0
		for _, at := range found {
			if value.wholeWord && !isWholeWord(text, at[0], at[1]) {
				continue
			}
			out.WriteString(text[end:at[0]])
			out.WriteString(sentValuePlaceholder)
			end = at[1]
		}
		out.WriteString(text[end:])
		text = out.String()
	}
	return text
}

func isWholeWord(text string, start, end int) bool {
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	after, _ := utf8.DecodeRuneInString(text[end:])
	return !inWord(before) && !inWord(after)
}
