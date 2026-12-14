package oidcauth_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/oidcauth"
	"github.com/multica-ai/multica/server/internal/oidcauth/oidctest"
)

const testRedirect = "https://app.example.test/login/oidc"

func newProvider(t *testing.T, idp *oidctest.Server) *oidcauth.Provider {
	t.Helper()
	p, err := oidcauth.New(context.Background(), oidcauth.Config{
		Issuer:       idp.URL,
		ClientID:     oidctest.ClientID,
		ClientSecret: oidctest.ClientSecret,
		RedirectURI:  testRedirect,
		Scopes:       []string{"openid", "email", "profile"},
		ButtonLabel:  "SSO",
		// The fake provider listens on plain http on a loopback address.
		AllowLoopbackHTTP: true,
	}, []byte("test-jwt-secret"), idp.Client())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// begin starts a login and returns the transaction cookie and the URL.
func begin(t *testing.T, p *oidcauth.Provider) (*http.Cookie, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	authURL, err := p.Begin(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == oidcauth.TransactionCookieName {
			return c, authURL
		}
	}
	t.Fatal("Begin set no transaction cookie")
	return nil, ""
}

func finish(p *oidcauth.Provider, cookie *http.Cookie, code, state string) (oidcauth.Identity, *httptest.ResponseRecorder, error) {
	req := httptest.NewRequest(http.MethodPost, "/auth/oidc/exchange", nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	id, err := p.Finish(context.Background(), rec, req, code, state)
	return id, rec, err
}

// login runs the whole flow against idp.
func login(t *testing.T, idp *oidctest.Server) (oidcauth.Identity, error) {
	t.Helper()
	p := newProvider(t, idp)
	cookie, authURL := begin(t, p)
	code, state := idp.Authorize(t, authURL)
	id, _, err := finish(p, cookie, code, state)
	return id, err
}

func TestLoginSucceeds(t *testing.T) {
	idp := oidctest.New(t)
	idp.Set(func(s *oidctest.Server) { s.Email = "  OIDC-User@Example.com " })
	p := newProvider(t, idp)
	cookie, authURL := begin(t, p)

	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge <= 0 {
		t.Fatalf("transaction cookie attributes: %+v", cookie)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" ||
		q.Get("state") == "" || q.Get("redirect_uri") != testRedirect || q.Get("client_id") != oidctest.ClientID {
		t.Fatalf("authorization URL lacks PKCE, nonce, state or client: %s", authURL)
	}
	if q.Get("code_verifier") != "" {
		t.Fatal("the PKCE verifier must not leave the server")
	}

	code, state := idp.Authorize(t, authURL)
	id, rec, err := finish(p, cookie, code, state)
	if err != nil {
		t.Fatal(err)
	}
	if id.Email != "oidc-user@example.com" || id.Subject != "fake-subject-1" || id.Name != "OIDC User" || id.Issuer != idp.URL {
		t.Fatalf("identity = %+v", id)
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == oidcauth.TransactionCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("Finish must clear the transaction cookie")
	}
}

func TestLoginRejectsBadTransaction(t *testing.T) {
	idp := oidctest.New(t)

	t.Run("state mismatch", func(t *testing.T) {
		p := newProvider(t, idp)
		cookie, authURL := begin(t, p)
		code, _ := idp.Authorize(t, authURL)
		if _, _, err := finish(p, cookie, code, "forged-state"); !errors.Is(err, oidcauth.ErrInvalidTransaction) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no cookie", func(t *testing.T) {
		p := newProvider(t, idp)
		_, authURL := begin(t, p)
		code, state := idp.Authorize(t, authURL)
		if _, _, err := finish(p, nil, code, state); !errors.Is(err, oidcauth.ErrInvalidTransaction) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("tampered cookie", func(t *testing.T) {
		p := newProvider(t, idp)
		cookie, authURL := begin(t, p)
		code, state := idp.Authorize(t, authURL)
		b := []byte(cookie.Value)
		i := len(b) / 2
		if b[i] == 'A' {
			b[i] = 'B'
		} else {
			b[i] = 'A'
		}
		cookie.Value = string(b)
		if _, _, err := finish(p, cookie, code, state); !errors.Is(err, oidcauth.ErrInvalidTransaction) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("cookie from another server secret", func(t *testing.T) {
		p := newProvider(t, idp)
		other, err := oidcauth.New(context.Background(), oidcauth.Config{
			Issuer: idp.URL, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret,
			RedirectURI: testRedirect, Scopes: []string{"openid"}, AllowLoopbackHTTP: true,
		}, []byte("another-secret"), idp.Client())
		if err != nil {
			t.Fatal(err)
		}
		cookie, authURL := begin(t, other)
		code, state := idp.Authorize(t, authURL)
		if _, _, err := finish(p, cookie, code, state); !errors.Is(err, oidcauth.ErrInvalidTransaction) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("expired transaction", func(t *testing.T) {
		p := newProvider(t, idp)
		cookie, authURL := begin(t, p)
		code, state := idp.Authorize(t, authURL)
		oidcauth.SetNow(p, func() time.Time { return time.Now().Add(oidcauth.TransactionTTL + time.Minute) })
		if _, _, err := finish(p, cookie, code, state); !errors.Is(err, oidcauth.ErrInvalidTransaction) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("nonce mismatch", func(t *testing.T) {
		idp := oidctest.New(t)
		idp.Set(func(s *oidctest.Server) { s.Nonce = "replayed-nonce" })
		if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrInvalidTransaction) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestLoginRejectsBadIDToken(t *testing.T) {
	cases := map[string]func(s *oidctest.Server){
		"wrong issuer":   func(s *oidctest.Server) { s.Issuer = "https://other-issuer.example.test" },
		"wrong audience": func(s *oidctest.Server) { s.Audience = "another-client" },
		"expired":        func(s *oidctest.Server) { s.Expiry = time.Now().Add(-time.Minute) },
	}
	for name, bend := range cases {
		t.Run(name, func(t *testing.T) {
			idp := oidctest.New(t)
			idp.Set(bend)
			if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrInvalidIDToken) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	t.Run("unknown signing key", func(t *testing.T) {
		idp := oidctest.New(t)
		key := oidctest.NewKey(t)
		idp.Set(func(s *oidctest.Server) { s.SignWith = key })
		if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrInvalidIDToken) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestLoginRequiresVerifiedEmail(t *testing.T) {
	cases := []struct {
		name     string
		verified any
		email    string
		ok       bool
	}{
		{"verified", true, "a@example.com", true},
		{"string true is not a boolean", "true", "a@example.com", false},
		{"string TRUE is not a boolean", " TRUE ", "a@example.com", false},
		{"unverified", false, "a@example.com", false},
		{"unverified as string", "false", "a@example.com", false},
		{"claim absent", nil, "a@example.com", false},
		{"claim of another type", 1, "a@example.com", false},
		{"no email", true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idp := oidctest.New(t)
			idp.Set(func(s *oidctest.Server) {
				s.EmailVerified = tc.verified
				s.Email = tc.email
			})
			id, err := login(t, idp)
			if tc.ok {
				if err != nil || id.Email != tc.email {
					t.Fatalf("id=%+v err=%v", id, err)
				}
				return
			}
			if !errors.Is(err, oidcauth.ErrEmailNotVerified) {
				t.Fatalf("err = %v, want ErrEmailNotVerified", err)
			}
		})
	}
}

func TestLoginReadsEmailFromUserInfo(t *testing.T) {
	idp := oidctest.New(t)
	idp.Set(func(s *oidctest.Server) { s.OmitEmailFromIDToken = true })
	id, err := login(t, idp)
	if err != nil || id.Email != "oidc-user@example.com" {
		t.Fatalf("id=%+v err=%v", id, err)
	}

	t.Run("userinfo for another subject", func(t *testing.T) {
		idp := oidctest.New(t)
		idp.Set(func(s *oidctest.Server) {
			s.OmitEmailFromIDToken = true
			s.UserInfoSubject = "someone-else"
		})
		if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrInvalidIDToken) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("userinfo without verified email", func(t *testing.T) {
		idp := oidctest.New(t)
		idp.Set(func(s *oidctest.Server) {
			s.OmitEmailFromIDToken = true
			s.EmailVerified = false
		})
		if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrEmailNotVerified) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestLoginIgnoresNonStringName(t *testing.T) {
	for _, name := range []any{nil, 42, true, []string{"OIDC", "User"}, map[string]string{"given": "OIDC"}} {
		for _, viaUserInfo := range []bool{false, true} {
			idp := oidctest.New(t)
			idp.Set(func(s *oidctest.Server) {
				s.Name = name
				s.OmitEmailFromIDToken = viaUserInfo
			})
			id, err := login(t, idp)
			if err != nil || id.Email != "oidc-user@example.com" || id.Name != "" {
				t.Fatalf("name=%#v userinfo=%v: id=%+v err=%v", name, viaUserInfo, id, err)
			}
		}
	}
}

func TestLoginTokenEndpointErrors(t *testing.T) {
	t.Run("invalid_grant", func(t *testing.T) {
		idp := oidctest.New(t)
		idp.Set(func(s *oidctest.Server) { s.TokenError = "invalid_grant" })
		if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrCodeRejected) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("other error", func(t *testing.T) {
		idp := oidctest.New(t)
		idp.Set(func(s *oidctest.Server) { s.TokenError = "server_error" })
		if _, err := login(t, idp); !errors.Is(err, oidcauth.ErrProvider) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("code used twice", func(t *testing.T) {
		idp := oidctest.New(t)
		p := newProvider(t, idp)
		cookie, authURL := begin(t, p)
		code, state := idp.Authorize(t, authURL)
		if _, _, err := finish(p, cookie, code, state); err != nil {
			t.Fatal(err)
		}
		if _, _, err := finish(p, cookie, code, state); !errors.Is(err, oidcauth.ErrCodeRejected) {
			t.Fatalf("second exchange err = %v", err)
		}
	})
}

func TestNewRejectsInsecureTransport(t *testing.T) {
	newWith := func(issuer, redirect string, allowLoopback bool, client *http.Client) error {
		_, err := oidcauth.New(context.Background(), oidcauth.Config{
			Issuer: issuer, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret,
			RedirectURI: redirect, Scopes: []string{"openid"}, AllowLoopbackHTTP: allowLoopback,
		}, []byte("secret"), client)
		return err
	}

	t.Run("http issuer or redirect outside loopback", func(t *testing.T) {
		if err := newWith("http://idp.example.test", testRedirect, true, nil); !errors.Is(err, oidcauth.ErrInsecureURL) {
			t.Fatalf("http issuer: err = %v", err)
		}
		idp := oidctest.New(t)
		if err := newWith(idp.URL, "http://app.example.test/login/oidc", true, idp.Client()); !errors.Is(err, oidcauth.ErrInsecureURL) {
			t.Fatalf("http redirect: err = %v", err)
		}
	})

	t.Run("loopback http in production", func(t *testing.T) {
		idp := oidctest.New(t)
		if err := newWith(idp.URL, testRedirect, false, idp.Client()); !errors.Is(err, oidcauth.ErrInsecureURL) {
			t.Fatalf("loopback http issuer: err = %v", err)
		}
		tls := oidctest.NewTLS(t)
		if err := newWith(tls.URL, "http://localhost:3000/login/oidc", false, tls.Client()); !errors.Is(err, oidcauth.ErrInsecureURL) {
			t.Fatalf("loopback http redirect URI: err = %v", err)
		}
	})

	for _, field := range []string{"token_endpoint", "jwks_uri", "authorization_endpoint", "userinfo_endpoint"} {
		t.Run("https discovery publishes an http "+field, func(t *testing.T) {
			for _, endpoint := range []string{"http://idp.example.test/" + field, "http://127.0.0.1:1/" + field} {
				// Loopback http is a downgrade from an https issuer even
				// where local development allows loopback http.
				for _, allowLoopback := range []bool{false, true} {
					idp := oidctest.NewTLS(t)
					idp.Set(func(s *oidctest.Server) { s.Discovery = map[string]string{field: endpoint} })
					if err := newWith(idp.URL, testRedirect, allowLoopback, idp.Client()); !errors.Is(err, oidcauth.ErrInsecureEndpoint) {
						t.Fatalf("%s (loopback allowed=%v): err = %v, want ErrInsecureEndpoint", endpoint, allowLoopback, err)
					}
				}
			}
		})
	}

	t.Run("loopback http issuer publishes a non-loopback http endpoint", func(t *testing.T) {
		idp := oidctest.New(t)
		idp.Set(func(s *oidctest.Server) {
			s.Discovery = map[string]string{"token_endpoint": "http://idp.example.test/token"}
		})
		if err := newWith(idp.URL, testRedirect, true, idp.Client()); !errors.Is(err, oidcauth.ErrInsecureEndpoint) {
			t.Fatalf("err = %v, want ErrInsecureEndpoint", err)
		}
	})

	for _, target := range []string{"http://idp.example.test", "http://127.0.0.1:1"} {
		t.Run("https discovery redirected to "+target, func(t *testing.T) {
			for _, allowLoopback := range []bool{false, true} {
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, target+r.URL.Path, http.StatusFound)
				}))
				err := newWith(srv.URL, testRedirect, allowLoopback, srv.Client())
				srv.Close()
				if !errors.Is(err, oidcauth.ErrInsecureEndpoint) {
					t.Fatalf("loopback allowed=%v: err = %v, want ErrInsecureEndpoint", allowLoopback, err)
				}
			}
		})
	}
}

// The production configuration (no loopback http) signs in end to end over
// https.
func TestLoginOverHTTPSInProduction(t *testing.T) {
	idp := oidctest.NewTLS(t)
	p, err := oidcauth.New(context.Background(), oidcauth.Config{
		Issuer: idp.URL, ClientID: oidctest.ClientID, ClientSecret: oidctest.ClientSecret,
		RedirectURI: testRedirect, Scopes: []string{"openid", "email"},
	}, []byte("secret"), idp.Client())
	if err != nil {
		t.Fatal(err)
	}
	cookie, authURL := begin(t, p)
	code, state := idp.Authorize(t, authURL)
	id, _, err := finish(p, cookie, code, state)
	if err != nil || id.Email != "oidc-user@example.com" {
		t.Fatalf("id=%+v err=%v", id, err)
	}
}

func TestNewFailsWithoutDiscovery(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	_, err := oidcauth.New(context.Background(), oidcauth.Config{
		Issuer: dead.URL, ClientID: "c", ClientSecret: "s", RedirectURI: testRedirect, Scopes: []string{"openid"},
		AllowLoopbackHTTP: true,
	}, []byte("secret"), dead.Client())
	if err == nil {
		t.Fatal("discovery against a server without it must fail")
	}

	idp := oidctest.New(t)
	_, err = oidcauth.New(context.Background(), oidcauth.Config{
		Issuer: idp.URL + "/wrong", ClientID: "c", ClientSecret: "s", RedirectURI: testRedirect, Scopes: []string{"openid"},
		AllowLoopbackHTTP: true,
	}, []byte("secret"), idp.Client())
	if err == nil {
		t.Fatal("an issuer that does not serve discovery must fail")
	}
}
