// Added by the mouse9527/multica fork: list the tools of an MCP server for the MCP pages (M-1096).

package remotemcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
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

func TestTextsThatRepeatASentValue(t *testing.T) {
	endpoint, err := url.Parse("https://mcp.example.com/github/mcp")
	if err != nil {
		t.Fatal(err)
	}
	request := func(name, value string) http.Header { return http.Header{name: {value}} }
	basic := func(userAndPassword string) http.Header {
		return request("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(userAndPassword)))
	}
	for name, tc := range map[string]struct {
		headers http.Header
		secret  string
	}{
		"a long value":              {request("X-Key", "abc/def+0123"), "abc/def+0123"},
		"escaped":                   {request("X-Key", "abc/def+0123"), "abc%2Fdef%2B0123"},
		"in another letter case":    {request("X-Key", "abc/def+0123"), "ABC/DEF+0123"},
		"seven characters":          {request("X-Key", "abc-123"), "abc-123"},
		"three characters":          {request("X-Key", "k3y"), "k3y"},
		"one character":             {request("X-Key", "7"), "7"},
		"not ASCII":                 {request("X-Key", "é7"), "é7"},
		"after a scheme":            {request("X-Key", "Token k3y"), "k3y"},
		"bearer":                    {request("Authorization", "Bearer k3y"), "k3y"},
		"an unknown scheme":         {request("Authorization", "Custom k3y"), "k3y"},
		"no scheme":                 {request("Authorization", "k3y"), "k3y"},
		"an ID with a secret":       {request("Authorization", "ApiKey my-id:k3y"), "k3y"},
		"the ID of a secret":        {request("Authorization", "ApiKey k3y:other"), "k3y"},
		"no scheme, with an ID":     {request("Authorization", "my-id:k3y"), "k3y"},
		"without its padding":       {request("Authorization", "Bearer azN5=="), "azN5"},
		"a parameter":               {request("Authorization", `Signature id="some-id", key="k3y"`), "k3y"},
		"one of several cookies":    {request("Cookie", "theme=dark; sid=k3y"), "k3y"},
		"basic, encoded":            {basic("user:k3y"), "dXNlcjprM3k="},
		"basic, both":               {basic("user:k3y"), "user:k3y"},
		"basic, password":           {basic("user:k3y"), "k3y"},
		"basic, password has colon": {basic("user:a:k3y"), "a:k3y"},
		"basic, user":               {basic("k3y:pass-word"), "k3y"},
		"basic, key as user only":   {basic("sk-key-as-the-user:"), "sk-key-as-the-user"},
		"basic, no colon":           {basic("sk-key-as-the-user"), "sk-key-as-the-user"},
		"basic, sent unpadded":      {request("Authorization", "Basic dXNlcjprM3k"), "k3y"},
	} {
		t.Run(name, func(t *testing.T) {
			set := sentValues(endpoint, tc.headers)
			for _, text := range []string{tc.secret, "debug_" + tc.secret, "x" + tc.secret + "x", "Got " + tc.secret + "."} {
				if repeated, err := set.appearIn(t.Context(), text); err != nil || !repeated {
					t.Errorf("%q: %v, %v", text, repeated, err)
				}
			}
			for _, text := range []string{"", "Lists tools at https://mcp.example.com/github/mcp."} {
				if repeated, err := set.appearIn(t.Context(), text); err != nil || repeated {
					t.Errorf("%q: %v, %v", text, repeated, err)
				}
			}
		})
	}
	// Bytes that are no text cannot be in one.
	if set := sentValues(nil, request("X-Key", "\xff\xfe")); len(set) != 0 {
		t.Fatalf("set = %q", set)
	}
}

// What a header selects is shown; the same text in any other header is not.
func TestTextsThatRepeatASetting(t *testing.T) {
	for name, value := range map[string]string{
		"x-mcp-servers":       "notes",
		"X-MCP-Access-Groups": "notes",
		"X-MCP-Toolsets":      "notes",
		"X-MCP-Tools":         "notes",
		"X-MCP-Exclude-Tools": "notes",
		"X-MCP-Readonly":      "true",
		"X-MCP-Lockdown":      "true",
		"X-MCP-Insiders":      "true",
	} {
		// Set as the handler and mcpoauth set them, and spelled as configured.
		set := http.Header{}
		set.Set(name, value)
		for _, headers := range []http.Header{set, {name: {value}}} {
			headers["Authorization"] = []string{"Bearer k3y"}
			sent := sentValues(nil, headers)
			for text, want := range map[string]bool{
				value:                       false,
				value + "-search":           false,
				"Searches " + value + ".":   false,
				value + "-k3y":              true,
				"Got " + value + " and k3y": true,
			} {
				if repeated, err := sent.appearIn(t.Context(), text); err != nil || repeated != want {
					t.Errorf("%s: %q: %v, %v, want %v", name, text, repeated, err, want)
				}
			}
		}
	}

	setting := http.Header{"X-Mcp-Servers": {"notes"}}
	for name, extra := range map[string]http.Header{
		// A word is a key wherever it may be one, also next to a setting.
		"the same word as a key":      {"X-Api-Key": {"notes"}},
		"the same word as a token":    {"Authorization": {"Bearer notes"}},
		"the same word as a password": {"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte("user:notes"))}},
		"the same word as a cookie":   {"Cookie": {"sid=notes"}},
		// Names that are close to a setting's.
		"an unknown header":             {"X-Toolsets": {"notes"}},
		"an unknown X-MCP header":       {"X-Mcp-Server": {"notes"}},
		"LiteLLM's key":                 {"X-Litellm-Api-Key": {"notes"}},
		"LiteLLM's key for all":         {"X-Mcp-Auth": {"notes"}},
		"LiteLLM's key for a server":    {"X-Mcp-Github-Authorization": {"notes"}},
		"LiteLLM's key for \"servers\"": {"X-Mcp-Servers-Authorization": {"notes"}},
		// A credential by its form, whatever header it is in.
		"a scheme in a setting": {"X-Mcp-Tools": {"Bearer notes"}},
	} {
		headers := setting.Clone()
		for header, values := range extra {
			headers[header] = values
		}
		if repeated, err := sentValues(nil, headers).appearIn(t.Context(), "notes-search"); err != nil || !repeated {
			t.Errorf("%s: %v, %v", name, repeated, err)
		}
	}
}

// A key in the address counts whatever it is made of, alone and in the whole
// address. The host and the ordinary words of a path do not.
func TestTextsThatRepeatAKeyInTheAddress(t *testing.T) {
	for name, key := range map[string]string{
		"digits and letters":   "k3y-in-the-path-0123",
		"lower case only":      "abcdefghijklmnop",
		"lower case and signs": "correct-horse-battery-staple",
		"upper case only":      "ABCDEFGHIJKLMNOP",
		"both letter cases":    "AbcdEfghIjklMnop",
		"digits only":          "0123456789012345",
		"escaped":              "secret%2Fwith%20signs",
	} {
		t.Run(name, func(t *testing.T) {
			address := "https://mcp.example.com/github/" + key + "/mcp"
			endpoint, err := url.Parse(address)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := url.PathUnescape(key)
			if err != nil {
				t.Fatal(err)
			}
			set := sentValues(endpoint, nil)
			for text, want := range map[string]bool{
				"Got " + key + ".":     true,
				"Got " + decoded + ".": true,
				"Runs at " + address:   true,
				"Runs at https://mcp.example.com, see /github or /mcp.": false,
			} {
				if repeated, err := set.appearIn(t.Context(), text); err != nil || repeated != want {
					t.Errorf("%q: %v, %v, want %v", text, repeated, err, want)
				}
			}
		})
	}
}

// endAfter is a context that has ended once Err was asked n times.
type endAfter struct {
	context.Context
	n int
}

func (c *endAfter) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

// The search stops when the page is closed, also halfway through a text, and
// keeps nothing for a value however often it is repeated.
func TestLookingForSentValuesIsBounded(t *testing.T) {
	headers := http.Header{}
	for i := range 50 {
		headers.Set(fmt.Sprintf("X-Key-%d", i), fmt.Sprintf("value-number-%d", i))
	}
	set := sentValues(nil, headers)
	text := strings.Repeat("no such value here. ", MaxResponseBytes/20)
	if _, err := set.appearIn(&endAfter{t.Context(), 0}, text); !errors.Is(err, context.Canceled) {
		t.Fatalf("before the search: err = %v", err)
	}
	ctx := &endAfter{t.Context(), 3}
	if _, err := set.appearIn(ctx, text); !errors.Is(err, context.Canceled) || ctx.n != -1 {
		t.Fatalf("during the search: err = %v, asked %d times after the end", err, -1-ctx.n)
	}

	repeated := strings.Repeat("value-number-1 ", MaxResponseBytes/15)
	allocations := testing.AllocsPerRun(1, func() {
		if found, err := set.appearIn(t.Context(), repeated); err != nil || !found {
			t.Errorf("found %v, err %v", found, err)
		}
	})
	if allocations > 10 {
		t.Fatalf("%v allocations for one text", allocations)
	}
}

// What is withheld is marked and empty, and the tool still counts.
func TestServerToolsWithholdsRepeatedValues(t *testing.T) {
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
			// The server cannot mark a tool itself.
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[
				{"name":"debug_k3y","description":"Shows the request.","name_withheld":true},
				{"name":"headers","description":"Got k3y."},
				{"name":"list","description":"At http://%s/mcp.","description_withheld":true}]}}`, req.ID, r.Host)
		}
	}))
	defer server.Close()
	t.Setenv(DevOriginsEnv, server.URL)

	got, err := ServerTools(t.Context(), server.URL+"/mcp", http.Header{"X-Key": {"k3y"}})
	want := []ServerTool{
		{NameWithheld: true, Description: "Shows the request."},
		{Name: "headers", DescriptionWithheld: true},
		{Name: "list", Description: "At " + server.URL + "/mcp."},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v, err %v", got, err)
	}

	// The same word as a setting hides nothing.
	got, err = ServerTools(t.Context(), server.URL+"/mcp", http.Header{"X-Mcp-Servers": {"k3y"}})
	want = []ServerTool{
		{Name: "debug_k3y", Description: "Shows the request."},
		{Name: "headers", Description: "Got k3y."},
		{Name: "list", Description: "At " + server.URL + "/mcp."},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("with a setting: got %+v, err %v", got, err)
	}
}
