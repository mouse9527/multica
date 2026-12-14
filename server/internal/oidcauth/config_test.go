package oidcauth

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func fullEnv() map[string]string {
	return map[string]string{
		EnvEnabled:      "true",
		EnvIssuer:       "https://idp.example.test/application/o/multica/",
		EnvClientID:     "client",
		EnvClientSecret: "fake-secret",
		EnvRedirectURI:  "https://app.example.test/login/oidc",
	}
}

func TestConfigFromEnvOffByDefault(t *testing.T) {
	for _, v := range []string{"", "false", "0", "yes", "on"} {
		env := fullEnv()
		env[EnvEnabled] = v
		_, enabled, err := ConfigFromEnv(envMap(env))
		if enabled || err != nil {
			t.Fatalf("%s=%q: enabled=%v err=%v, want off", EnvEnabled, v, enabled, err)
		}
	}
}

func TestConfigFromEnvComplete(t *testing.T) {
	for _, v := range []string{"true", "1", "TRUE"} {
		env := fullEnv()
		env[EnvEnabled] = v
		cfg, enabled, err := ConfigFromEnv(envMap(env))
		if !enabled || err != nil {
			t.Fatalf("%s=%q: enabled=%v err=%v", EnvEnabled, v, enabled, err)
		}
		if cfg.Issuer != env[EnvIssuer] || cfg.ClientID != "client" || cfg.ClientSecret != "fake-secret" || cfg.RedirectURI != env[EnvRedirectURI] {
			t.Fatalf("unexpected config %+v", cfg)
		}
		if !reflect.DeepEqual(cfg.Scopes, []string{"openid", "email", "profile"}) {
			t.Fatalf("default scopes = %v", cfg.Scopes)
		}
		if cfg.ButtonLabel != "SSO" {
			t.Fatalf("default label = %q", cfg.ButtonLabel)
		}
	}
}

func TestConfigFromEnvIncomplete(t *testing.T) {
	for _, key := range []string{EnvIssuer, EnvClientID, EnvClientSecret, EnvRedirectURI} {
		env := fullEnv()
		delete(env, key)
		_, enabled, err := ConfigFromEnv(envMap(env))
		if !enabled || !errors.Is(err, ErrIncomplete) || !strings.Contains(err.Error(), key) {
			t.Fatalf("without %s: enabled=%v err=%v", key, enabled, err)
		}
	}
	for _, key := range []string{EnvIssuer, EnvRedirectURI} {
		for _, bad := range []string{"/login/oidc", "ftp://host/x", "not a url", "http://idp.example.test/x", "http://10.0.0.1/x"} {
			env := fullEnv()
			env[key] = bad
			if _, _, err := ConfigFromEnv(envMap(env)); !errors.Is(err, ErrIncomplete) {
				t.Fatalf("%s=%q: err=%v, want ErrIncomplete", key, bad, err)
			}
		}
	}
}

func TestIsSecureURL(t *testing.T) {
	cases := map[string]bool{
		"https://idp.example.test/application/o/multica/": true,
		"http://localhost:3000/login/oidc":                true,
		"http://127.0.0.1:9000":                           true,
		"http://[::1]:9000":                               true,
		"http://idp.example.test":                         false,
		"http://localhost.example.test":                   false,
		"https://":                                        false,
		"ftp://idp.example.test":                          false,
	}
	for in, want := range cases {
		if got := IsSecureURL(in); got != want {
			t.Errorf("IsSecureURL(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestConfigFromEnvSecretNotLogged(t *testing.T) {
	env := fullEnv()
	delete(env, EnvIssuer)
	_, _, err := ConfigFromEnv(envMap(env))
	if err == nil || strings.Contains(err.Error(), "fake-secret") {
		t.Fatalf("error must name the missing setting without the secret: %v", err)
	}
}

func TestParseScopes(t *testing.T) {
	cases := map[string][]string{
		"":                          {"openid", "email", "profile"},
		"email":                     {"openid", "email"},
		"openid,email, profile":     {"openid", "email", "profile"},
		"email email groups openid": {"openid", "email", "groups"},
	}
	for in, want := range cases {
		if got := parseScopes(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseScopes(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseButtonLabel(t *testing.T) {
	if got := parseButtonLabel("  Authentik "); got != "Authentik" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("界", 100)
	if got := parseButtonLabel(long); len([]rune(got)) != maxButtonLabelRune {
		t.Fatalf("label not truncated to %d runes: %d", maxButtonLabelRune, len([]rune(got)))
	}
}
