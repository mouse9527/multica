// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package remotemcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestServerToolsLimits(t *testing.T) {
	var tools string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-03-26"}}`, req.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[%s]}}`, req.ID, tools)
		default:
			t.Errorf("unexpected method %q", req.Method)
		}
	}))
	defer server.Close()
	t.Setenv(DevOriginsEnv, server.URL)

	list := func(n int) string {
		return strings.TrimSuffix(strings.Repeat(`{"name":"a"},`, n), ",")
	}
	tools = list(maxListedTools)
	if got, err := ServerTools(t.Context(), server.URL, nil); err != nil || len(got) != maxListedTools {
		t.Fatalf("%d tools, err %v", len(got), err)
	}
	tools = list(maxListedTools + 1)
	if _, err := ServerTools(t.Context(), server.URL, nil); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
	tools = `{"name":7}`
	if _, err := ServerTools(t.Context(), server.URL, nil); err == nil {
		t.Fatal("a tool whose name is not text was accepted")
	}
}

func TestServerToolsRefusesAddressesThatAreNotAllowed(t *testing.T) {
	for _, endpoint := range []string{"http://mcp.example.com/mcp", "https://127.0.0.1/mcp", "https://localhost/mcp", "https://mcp.example.com/mcp?token=x", "not a url"} {
		if _, err := ServerTools(t.Context(), endpoint, nil); !errors.Is(err, ErrEndpointNotAllowed) {
			t.Errorf("%s: err = %v, want ErrEndpointNotAllowed", endpoint, err)
		}
	}
}

func TestSentValuesAreMasked(t *testing.T) {
	endpoint, err := url.Parse("https://mcp.example.com/v1/key-in-the-path-0123/mcp")
	if err != nil {
		t.Fatal(err)
	}
	set := sentValues(endpoint, http.Header{
		"Authorization": {"Basic dXNlcjpwYXNzLXdvcmQh"}, // user:pass-word!
		"X-Token":       {"Token abc/def+0123"},
		"Cookie":        {"sid=cookie-value-1; theme=dark-theme"},
		"X-First":       {"overlap-one-two"},
		"X-Second":      {"two-and-three"},
		"X-Binary":      {"\xff\xfe\xfd\xfc"},
	})
	for text, want := range map[string]string{
		"Lists at most 1 page of teams.":                           "Lists at most 1 page of teams.",
		"Authorization: Basic dXNlcjpwYXNzLXdvcmQh.":               "Authorization: [redacted].",
		"only dXNlcjpwYXNzLXdvcmQh":                                "only [redacted]",
		"signed in as user:pass-word!":                             "signed in as [redacted]",
		"the password is pass-word!":                               "the password is [redacted]",
		"token abc/def+0123, or abc%2Fdef%2B0123 encoded":          "[redacted], or [redacted] encoded",
		"in capitals ABC/DEF+0123":                                 "in capitals [redacted]",
		"cookie-value-1 twice: cookie-value-1":                     "[redacted] twice: [redacted]",
		"overlap-one-two-and-three.":                               "[redacted].",
		"POST https://mcp.example.com/v1/key-in-the-path-0123/mcp": "POST [redacted]",
		"key-in-the-path-0123 at mcp.example.com":                  "[redacted] at mcp.example.com",
		"": "",
	} {
		if got, ok := set.mask(text, MaxResponseBytes); !ok || got != want {
			t.Errorf("mask(%q) = %q, %v, want %q", text, got, ok, want)
		}
	}
}

// A short value is a credential like any other, wherever it stands: a text
// that has it is replaced as a whole, and other texts are untouched.
func TestShortSentValuesReplaceTheText(t *testing.T) {
	for name, tc := range map[string]struct{ header, value, secret string }{
		"one character":          {"X-Key", "7", "7"},
		"three characters":       {"X-Key", "k3y", "k3y"},
		"seven characters":       {"X-Key", "abc-123", "abc-123"},
		"after a scheme":         {"X-Key", "Token k3y", "k3y"},
		"bearer":                 {"Authorization", "Bearer k3y", "k3y"},
		"an unknown scheme":      {"Authorization", "Custom k3y", "k3y"},
		"without a scheme":       {"Authorization", "k3y", "k3y"},
		"padded":                 {"Authorization", "Bearer azN5==", "azN5"},
		"a parameter":            {"Authorization", `Signature id="long-enough-id", key="k3y"`, "k3y"},
		"a basic password":       {"Authorization", "Basic dXNlcjprM3k=", "k3y"}, // user:k3y
		"one of several cookies": {"Cookie", "theme=long-enough; sid=k3y", "k3y"},
		"a value to be escaped":  {"X-Key", "a/b", "a%2Fb"},
		"not ASCII":              {"X-Key", "é7", "é7"},
	} {
		t.Run(name, func(t *testing.T) {
			set := sentValues(nil, http.Header{tc.header: {tc.value}})
			for _, text := range []string{tc.secret, "debug_" + tc.secret, "x" + tc.secret + "x", "Got " + tc.secret + "."} {
				if got, ok := set.mask(text, MaxResponseBytes); !ok || got != sentValuePlaceholder {
					t.Errorf("mask(%q) = %q, %v", text, got, ok)
				}
			}
			if got, ok := set.mask("Lists teams.", MaxResponseBytes); !ok || got != "Lists teams." {
				t.Errorf("a text without it became %q, %v", got, ok)
			}
		})
	}
}

// Masking makes a text longer when the value is shorter than the placeholder.
// The limit holds for the result, and to the byte.
func TestMaskingKeepsTheLimit(t *testing.T) {
	const value = "8-chars!"
	set := sentValues(nil, http.Header{"X-Key": {value}})
	text := strings.Repeat(value+" ", 100)
	masked := strings.Repeat(sentValuePlaceholder+" ", 100)
	if got, ok := set.mask(text, len(masked)); !ok || got != masked {
		t.Fatalf("at the limit: %d bytes, %v", len(got), ok)
	}
	if got, ok := set.mask(text, len(masked)-1); ok || got != "" {
		t.Fatalf("over the limit: %d bytes, %v", len(got), ok)
	}
	short := sentValues(nil, http.Header{"X-Key": {"k3y"}})
	if _, ok := short.mask("k3y", len(sentValuePlaceholder)-1); ok {
		t.Fatal("a replaced text went over the limit")
	}
}

// The same through a whole answer: one that fits as it was received, and no
// longer once masked, is refused, also when it is spread over several tools.
func TestServerToolsLimitTheMaskedAnswer(t *testing.T) {
	const value = "8-chars!"
	perTool := MaxResponseBytes / 4 / (len(value) + 1)
	description := strings.Repeat(value+" ", perTool-1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Cursor string `json:"cursor"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "initialize":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-03-26"}}`, req.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			next := `,"nextCursor":"` + req.Params.Cursor + `x"`
			if len(req.Params.Cursor) == 3 {
				next = ""
			}
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"a","description":%q}]%s}}`, req.ID, description, next)
		}
	}))
	defer server.Close()
	t.Setenv(DevOriginsEnv, server.URL)

	if tools, err := ServerTools(t.Context(), server.URL, nil); err != nil || len(tools) != 4 {
		t.Fatalf("without the value: %d tools, err %v", len(tools), err)
	}
	if _, err := ServerTools(t.Context(), server.URL, http.Header{"X-Key": {value}}); !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
}
