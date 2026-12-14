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
	"net"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/multica-ai/multica/server/internal/auth"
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
	// AllowLoopbackHTTP lets the issuer, redirect URI and provider endpoints
	// use plain http on a loopback host. ConfigFromEnv sets it only when
	// APP_ENV is a development or test environment.
	AllowLoopbackHTTP bool
}

// Configuration errors of an enabled switch. They are distinct so the
// startup log tells a missing setting from a URL that is not https.
var (
	// ErrIncomplete: a required setting is missing.
	ErrIncomplete = errors.New("oidcauth: incomplete configuration")
	// ErrInsecureURL: the issuer or redirect URI is not an absolute https URL
	// (loopback http is allowed only in development and tests).
	ErrInsecureURL = errors.New("oidcauth: issuer or redirect URI is not https")
)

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
		// Same development/test allowlist as the other unsafe dev fallbacks;
		// an empty or unknown APP_ENV counts as production.
		AllowLoopbackHTTP: auth.IsDevEnv(getenv("APP_ENV")),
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
	if !IsSecureURL(cfg.Issuer, cfg.AllowLoopbackHTTP) {
		return Config{}, true, fmt.Errorf("%w: %s must be an https URL%s", ErrInsecureURL, EnvIssuer, loopbackHint)
	}
	if !IsSecureURL(cfg.RedirectURI, cfg.AllowLoopbackHTTP) {
		return Config{}, true, fmt.Errorf("%w: %s must be an absolute https URL%s", ErrInsecureURL, EnvRedirectURI, loopbackHint)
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

const loopbackHint = " (http on a loopback host only when APP_ENV is development or test)"

// IsSecureURL reports whether raw is an absolute https URL, or, when
// allowLoopbackHTTP, an http URL on a loopback host. Discovery, keys, the
// token exchange (which carries the client secret) and the redirect all need
// transport authentication outside local development and tests.
func IsSecureURL(raw string, allowLoopbackHTTP bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return allowLoopbackHTTP && isLoopbackHost(u.Hostname())
	default:
		return false
	}
}

func isHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https"
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
