// Added by the mouse9527/multica fork: refresh token lifetimes stated by the token response (M-1063).

package remotemcp

import (
	"encoding/json"
	"testing"
)

// The lifetime fields are read next to the standard ones; a field that is
// there but is not a number keeps its name and loses its value.
func TestOAuthLifetimesFromATokenResponse(t *testing.T) {
	seconds := func(n int64) *int64 { return &n }
	for name, test := range map[string]struct {
		body string
		want map[string]*int64
	}{
		"none stated":  {`{"access_token":"at"}`, nil},
		"null":         {`{"refresh_token_timeout":null}`, nil},
		"draft fields": {`{"refresh_token_timeout":28800,"authorization_expires_in":604800}`, map[string]*int64{"refresh_token_timeout": seconds(28800), "authorization_expires_in": seconds(604800)}},
		"in use without a standard": {`{"refresh_token_expires_in":15897600,"refresh_expires_in":1800}`,
			map[string]*int64{"refresh_token_expires_in": seconds(15897600), "refresh_expires_in": seconds(1800)}},
		"a number in a string": {`{"refresh_expires_in":" 1800 "}`, map[string]*int64{"refresh_expires_in": seconds(1800)}},
		"a fraction":           {`{"refresh_expires_in":1800.9}`, map[string]*int64{"refresh_expires_in": seconds(1800)}},
		"zero and negative":    {`{"refresh_expires_in":0,"refresh_token_timeout":-1}`, map[string]*int64{"refresh_expires_in": seconds(0), "refresh_token_timeout": seconds(-1)}},
		"not a number": {`{"refresh_expires_in":"leaked-token","refresh_token_timeout":{"a":1},"refresh_token_expires_in":true,"authorization_expires_in":1e300}`,
			map[string]*int64{"refresh_expires_in": nil, "refresh_token_timeout": nil, "refresh_token_expires_in": nil, "authorization_expires_in": nil}},
	} {
		t.Run(name, func(t *testing.T) {
			var response struct {
				AccessToken string `json:"access_token"`
				oauthLifetimeFields
			}
			if err := json.Unmarshal([]byte(test.body), &response); err != nil {
				t.Fatal(err)
			}
			got := response.lifetimes()
			if len(got) != len(test.want) {
				t.Fatalf("lifetimes = %v, want %v", got, test.want)
			}
			for field, want := range test.want {
				value, ok := got[field]
				if !ok || (value == nil) != (want == nil) || (want != nil && *value != *want) {
					t.Errorf("%s = %v (present %v), want %v", field, value, ok, want)
				}
			}
		})
	}
}
