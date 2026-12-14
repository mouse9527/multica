// Added by the mouse9527/multica fork: generic OpenID Connect web sign-in
// (M-881). See docs/oidc-login.md.

// Package oidcauth signs web users in through one OpenID Connect provider:
// discovery from the issuer, Authorization Code with PKCE (S256), state and
// nonce, and ID Token verification. It only proves an email address; the
// handler maps that address to a Multica account.
package oidcauth

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Environment variables. Every one is empty by default, which leaves the
// feature off.
const (
	EnvEnabled      = "MULTICA_OIDC_ENABLED"
	EnvIssuer       = "MULTICA_OIDC_ISSUER"
	EnvClientID     = "MULTICA_OIDC_CLIENT_ID"
	EnvClientSecret = "MULTICA_OIDC_CLIENT_SECRET"
	EnvRedirectURI  = "MULTICA_OIDC_REDIRECT_URI"
	EnvScopes       = "MULTICA_OIDC_SCOPES"
	EnvButtonLabel  = "MULTICA_OIDC_BUTTON_LABEL"
)

const (
	defaultScopes      = "openid email profile"
	defaultButtonLabel = "SSO"
	maxButtonLabelRune = 64
)

// Config is the operator's provider configuration.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// RedirectURI is the web page the provider sends the browser back to,
	// normally https://<multica-host>/login/oidc. It must be registered with
	// the provider exactly.
	RedirectURI string
	Scopes      []string
	ButtonLabel string
}

// ErrIncomplete reports that the switch is on but required settings are
// missing or malformed.
var ErrIncomplete = errors.New("oidcauth: incomplete configuration")

// ConfigFromEnv reads the configuration. enabled is false unless
// MULTICA_OIDC_ENABLED is "true" or "1"; an enabled but unusable
// configuration returns enabled=true with an error, so the caller can log it
// and keep the feature off.
func ConfigFromEnv(getenv func(string) string) (cfg Config, enabled bool, err error) {
	switch strings.ToLower(strings.TrimSpace(getenv(EnvEnabled))) {
	case "true", "1":
	default:
		return Config{}, false, nil
	}

	cfg = Config{
		Issuer:       strings.TrimSpace(getenv(EnvIssuer)),
		ClientID:     strings.TrimSpace(getenv(EnvClientID)),
		ClientSecret: getenv(EnvClientSecret),
		RedirectURI:  strings.TrimSpace(getenv(EnvRedirectURI)),
		Scopes:       parseScopes(getenv(EnvScopes)),
		ButtonLabel:  parseButtonLabel(getenv(EnvButtonLabel)),
	}

	var missing []string
	for _, f := range []struct{ name, value string }{
		{EnvIssuer, cfg.Issuer},
		{EnvClientID, cfg.ClientID},
		{EnvClientSecret, cfg.ClientSecret},
		{EnvRedirectURI, cfg.RedirectURI},
	} {
		if f.value == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return Config{}, true, fmt.Errorf("%w: %s not set", ErrIncomplete, strings.Join(missing, ", "))
	}
	if !isHTTPURL(cfg.Issuer) {
		return Config{}, true, fmt.Errorf("%w: %s must be an http(s) URL", ErrIncomplete, EnvIssuer)
	}
	if !isHTTPURL(cfg.RedirectURI) {
		return Config{}, true, fmt.Errorf("%w: %s must be an absolute http(s) URL", ErrIncomplete, EnvRedirectURI)
	}
	return cfg, true, nil
}

// parseScopes splits on spaces or commas and always includes openid, without
// which the provider returns no ID Token.
func parseScopes(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		raw = defaultScopes
	}
	fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' })
	scopes := []string{"openid"}
	seen := map[string]bool{"openid": true}
	for _, s := range fields {
		if !seen[s] {
			seen[s] = true
			scopes = append(scopes, s)
		}
	}
	return scopes
}

func parseButtonLabel(raw string) string {
	label := strings.TrimSpace(raw)
	if label == "" {
		return defaultButtonLabel
	}
	if utf8.RuneCountInString(label) > maxButtonLabelRune {
		label = string([]rune(label)[:maxButtonLabelRune])
	}
	return label
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}
