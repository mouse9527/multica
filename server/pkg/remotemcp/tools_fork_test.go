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
	headers := http.Header{
		"Authorization": {"Basic dXNlcjpwYXNzLXdvcmQh"}, // user:pass-word!
		"X-Token":       {"Token abc/def+0123"},
		"Cookie":        {"sid=cookie-value-1; theme=dark"},
		"X-Team":        {"blue"},
		"X-Version":     {"1"},
		"X-Binary":      {"\xff\xfe\xfd\xfc"},
	}
	set := sentValues(endpoint, headers)
	for text, want := range map[string]string{
		"Lists at most 1 page of teams.":                           "Lists at most 1 page of teams.",
		"Authorization: Basic dXNlcjpwYXNzLXdvcmQh.":               "Authorization: [redacted].",
		"only dXNlcjpwYXNzLXdvcmQh":                                "only [redacted]",
		"signed in as user:pass-word!":                             "signed in as [redacted]",
		"the password is pass-word!":                               "the password is [redacted]",
		"token abc/def+0123, or abc%2Fdef%2B0123 encoded":          "[redacted], or [redacted] encoded",
		"in capitals ABC/DEF+0123":                                 "in capitals [redacted]",
		"cookie-value-1 twice: cookie-value-1":                     "[redacted] twice: [redacted]",
		"team=blue, not blueprints":                                "team=[redacted], not blueprints",
		"POST https://mcp.example.com/v1/key-in-the-path-0123/mcp": "POST [redacted]",
		"key-in-the-path-0123 at mcp.example.com":                  "[redacted] at mcp.example.com",
		"": "",
	} {
		if got := set.mask(text); got != want {
			t.Errorf("mask(%q) = %q, want %q", text, got, want)
		}
	}
}
