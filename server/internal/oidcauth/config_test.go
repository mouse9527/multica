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

func TestConfigFromEnvIncompleteOrInsecureURL(t *testing.T) {
	for _, key := range []string{EnvIssuer, EnvClientID, EnvClientSecret, EnvRedirectURI} {
		env := fullEnv()
		delete(env, key)
		_, enabled, err := ConfigFromEnv(envMap(env))
		if !enabled || !errors.Is(err, ErrIncomplete) || errors.Is(err, ErrInsecureURL) || !strings.Contains(err.Error(), key) {
			t.Fatalf("without %s: enabled=%v err=%v", key, enabled, err)
		}
	}
	for _, key := range []string{EnvIssuer, EnvRedirectURI} {
		for _, bad := range []string{"/login/oidc", "ftp://host/x", "not a url", "http://idp.example.test/x", "http://10.0.0.1/x"} {
			env := fullEnv()
			env[key] = bad
			if _, _, err := ConfigFromEnv(envMap(env)); !errors.Is(err, ErrInsecureURL) || errors.Is(err, ErrIncomplete) {
				t.Fatalf("%s=%q: err=%v, want ErrInsecureURL only", key, bad, err)
			}
		}
	}
}

func TestIsSecureURL(t *testing.T) {
	// want[0]: production; want[1]: loopback http allowed.
	cases := map[string][2]bool{
		"https://idp.example.test/application/o/multica/": {true, true},
		"http://localhost:3000/login/oidc":                {false, true},
		"http://127.0.0.1:9000":                           {false, true},
		"http://[::1]:9000":                               {false, true},
		"http://idp.example.test":                         {false, false},
		"http://localhost.example.test":                   {false, false},
		"https://":                                        {false, false},
		"ftp://idp.example.test":                          {false, false},
	}
	for in, want := range cases {
		for i, allow := range []bool{false, true} {
			if got := IsSecureURL(in, allow); got != want[i] {
				t.Errorf("IsSecureURL(%q, %v) = %v, want %v", in, allow, got, want[i])
			}
		}
	}
}

func TestConfigFromEnvLoopbackHTTPOnlyInDevelopment(t *testing.T) {
	for _, appEnv := range []string{"", "production", "prod", "staging", "developmnt"} {
		env := fullEnv()
		env["APP_ENV"] = appEnv
		env[EnvIssuer] = "http://127.0.0.1:9000/application/o/multica/"
		if _, _, err := ConfigFromEnv(envMap(env)); !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("APP_ENV=%q: loopback http issuer err=%v, want ErrInsecureURL", appEnv, err)
		}
		env[EnvIssuer] = fullEnv()[EnvIssuer]
		env[EnvRedirectURI] = "http://localhost:3000/login/oidc"
		if _, _, err := ConfigFromEnv(envMap(env)); !errors.Is(err, ErrInsecureURL) {
			t.Fatalf("APP_ENV=%q: loopback http redirect err=%v, want ErrInsecureURL", appEnv, err)
		}
	}
	for _, appEnv := range []string{"development", "dev", "local", "test"} {
		env := fullEnv()
		env["APP_ENV"] = appEnv
		env[EnvIssuer] = "http://127.0.0.1:9000/application/o/multica/"
		env[EnvRedirectURI] = "http://localhost:3000/login/oidc"
		cfg, _, err := ConfigFromEnv(envMap(env))
		if err != nil || !cfg.AllowLoopbackHTTP {
			t.Fatalf("APP_ENV=%q: cfg=%+v err=%v, want loopback http allowed", appEnv, cfg, err)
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
