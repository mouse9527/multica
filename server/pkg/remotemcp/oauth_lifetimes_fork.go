// Added by the mouse9527/multica fork: refresh token lifetimes stated by the token response (M-1063).

package remotemcp

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// Token response fields that say how long the refresh token or the whole
// authorization lasts. RFC 6749 has none:
//   - refresh_token_timeout and authorization_expires_in are from
//     draft-ietf-oauth-refresh-token-expiration;
//   - refresh_token_expires_in (GitHub) and refresh_expires_in (Keycloak) are
//     in use without a standard. Either may be the idle limit or what is left
//     of the total lifetime.
const (
	FieldRefreshTokenTimeout    = "refresh_token_timeout"
	FieldRefreshTokenExpiresIn  = "refresh_token_expires_in"
	FieldRefreshExpiresIn       = "refresh_expires_in"
	FieldAuthorizationExpiresIn = "authorization_expires_in"
)

// OAuthLifetimes are the lifetime fields a token response had, in seconds as
// stated, by field name. A field that was there but is not a number is nil,
// so its name can be reported without its value.
type OAuthLifetimes map[string]*int64

// oauthLifetimeFields is embedded in the token response requestOAuthToken
// decodes.
type oauthLifetimeFields struct {
	RefreshTokenTimeout    json.RawMessage `json:"refresh_token_timeout"`
	RefreshTokenExpiresIn  json.RawMessage `json:"refresh_token_expires_in"`
	RefreshExpiresIn       json.RawMessage `json:"refresh_expires_in"`
	AuthorizationExpiresIn json.RawMessage `json:"authorization_expires_in"`
}

func (f oauthLifetimeFields) lifetimes() OAuthLifetimes {
	out := OAuthLifetimes{}
	for name, raw := range map[string]json.RawMessage{
		FieldRefreshTokenTimeout:    f.RefreshTokenTimeout,
		FieldRefreshTokenExpiresIn:  f.RefreshTokenExpiresIn,
		FieldRefreshExpiresIn:       f.RefreshExpiresIn,
		FieldAuthorizationExpiresIn: f.AuthorizationExpiresIn,
	} {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		out[name] = lifetimeSeconds(raw)
	}
	return out
}

// lifetimeSeconds reads a JSON number, or a string holding one as some
// servers send expires_in; nil for anything else.
func lifetimeSeconds(raw json.RawMessage) *int64 {
	text := string(raw)
	var quoted string
	if json.Unmarshal(raw, &quoted) == nil {
		text = strings.TrimSpace(quoted)
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(number) || math.Abs(number) > 1<<53 {
		return nil
	}
	seconds := int64(number)
	return &seconds
}
