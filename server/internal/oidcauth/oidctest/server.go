// Added by the mouse9527/multica fork: generic OpenID Connect web sign-in
// (M-881).

// Package oidctest is a fake OpenID Connect provider for tests: discovery,
// JWKS with a throwaway RSA key, an authorize endpoint that redirects back
// at once, a PKCE-checking token endpoint and userinfo. Every claim it signs
// can be bent to exercise one failure.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Fake client credentials; nothing here is a real secret.
const (
	ClientID     = "multica-test-client"
	ClientSecret = "fake-client-secret-for-tests"
	keyID        = "test-key"
)

// Server is a running fake provider. Change its fields before the code is
// exchanged to shape the next ID Token.
type Server struct {
	*httptest.Server

	mu sync.Mutex
	// Subject and Email go into the ID Token unless OmitEmailFromIDToken.
	Subject string
	Email   string
	// EmailVerified is the email_verified claim as sent; nil leaves it out.
	EmailVerified any
	// Name is the name claim as sent, in the ID Token and userinfo; a
	// non-string value tests how the relying party copes with it.
	Name any
	// OmitEmailFromIDToken moves email and email_verified to userinfo only.
	OmitEmailFromIDToken bool
	// UserInfoSubject overrides sub in the userinfo answer.
	UserInfoSubject string
	// Overrides of the signed claims; zero values keep the correct ones.
	Issuer   string
	Audience string
	Nonce    string
	Expiry   time.Time
	// TokenError makes the token endpoint answer 400 with this error code.
	TokenError string
	// SignWith signs ID Tokens with a key the JWKS does not publish.
	SignWith *rsa.PrivateKey
	// Discovery replaces fields of the discovery document, e.g.
	// "token_endpoint". Set it before the provider runs discovery.
	Discovery map[string]string

	key   *rsa.PrivateKey
	codes map[string]pendingCode
}

type pendingCode struct {
	nonce     string
	challenge string
	redirect  string
}

// New starts a fake provider on plain http (a loopback address) and stops
// it when the test ends. Providers built against it need AllowLoopbackHTTP.
func New(t testing.TB) *Server {
	t.Helper()
	return start(t, false)
}

// NewTLS starts a fake provider on https; its Client trusts the test
// certificate.
func NewTLS(t testing.TB) *Server {
	t.Helper()
	return start(t, true)
}

func start(t testing.TB, useTLS bool) *Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Subject:       "fake-subject-1",
		Email:         "oidc-user@example.com",
		EmailVerified: true,
		Name:          "OIDC User",
		key:           key,
		codes:         map[string]pendingCode{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("/jwks", s.jwks)
	mux.HandleFunc("/authorize", s.authorize)
	mux.HandleFunc("/token", s.token)
	mux.HandleFunc("/userinfo", s.userinfo)
	// Started only once s.Server is set, which the handlers read for URL.
	s.Server = httptest.NewUnstartedServer(mux)
	if useTLS {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return s
}

// NewKey returns a fresh RSA key for SignWith.
func NewKey(t testing.TB) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Set changes fields under the server's lock.
func (s *Server) Set(f func(s *Server)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(s)
}

// Authorize follows an authorization URL the way a browser would, with the
// user already signed in, and returns the code and state the provider sends
// back to the redirect URI.
func (s *Server) Authorize(t testing.TB, authURL string) (code, state string) {
	t.Helper()
	client := *s.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := client.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: status %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return loc.Query().Get("code"), loc.Query().Get("state")
}

func (s *Server) discovery(w http.ResponseWriter, _ *http.Request) {
	doc := map[string]any{
		"issuer":                                s.URL,
		"authorization_endpoint":                s.URL + "/authorize",
		"token_endpoint":                        s.URL + "/token",
		"jwks_uri":                              s.URL + "/jwks",
		"userinfo_endpoint":                     s.URL + "/userinfo",
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"code_challenge_methods_supported":      []string{"S256"},
	}
	s.mu.Lock()
	for k, v := range s.Discovery {
		doc[k] = v
	}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, doc)
}

func (s *Server) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := s.key.PublicKey
	writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
		"kty": "RSA",
		"use": "sig",
		"alg": "RS256",
		"kid": keyID,
		"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != ClientID ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	code := randomString()
	s.mu.Lock()
	s.codes[code] = pendingCode{
		nonce:     q.Get("nonce"),
		challenge: q.Get("code_challenge"),
		redirect:  q.Get("redirect_uri"),
	}
	s.mu.Unlock()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	bq := back.Query()
	bq.Set("code", code)
	bq.Set("state", q.Get("state"))
	back.RawQuery = bq.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		tokenError(w, "invalid_request")
		return
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != ClientID || secret != ClientSecret {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.TokenError != "" {
		tokenError(w, s.TokenError)
		return
	}
	code := r.PostForm.Get("code")
	pending, found := s.codes[code]
	delete(s.codes, code)
	if r.PostForm.Get("grant_type") != "authorization_code" || !found ||
		r.PostForm.Get("redirect_uri") != pending.redirect {
		tokenError(w, "invalid_grant")
		return
	}
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != pending.challenge {
		tokenError(w, "invalid_grant")
		return
	}

	now := time.Now()
	claims := jwt.MapClaims{
		"iss":   pick(s.Issuer, s.URL),
		"sub":   s.Subject,
		"aud":   pick(s.Audience, ClientID),
		"iat":   now.Unix(),
		"exp":   now.Add(5 * time.Minute).Unix(),
		"nonce": pick(s.Nonce, pending.nonce),
		"name":  s.Name,
	}
	if !s.Expiry.IsZero() {
		claims["exp"] = s.Expiry.Unix()
	}
	if !s.OmitEmailFromIDToken {
		claims["email"] = s.Email
		if s.EmailVerified != nil {
			claims["email_verified"] = s.EmailVerified
		}
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = keyID
	signer := s.key
	if s.SignWith != nil {
		signer = s.SignWith
	}
	signed, err := tok.SignedString(signer)
	if err != nil {
		tokenError(w, "server_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": "fake-access-token",
		"token_type":   "Bearer",
		"expires_in":   300,
		"id_token":     signed,
	})
}

func (s *Server) userinfo(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer fake-access-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	body := map[string]any{
		"sub":   pick(s.UserInfoSubject, s.Subject),
		"email": s.Email,
		"name":  s.Name,
	}
	if s.EmailVerified != nil {
		body["email_verified"] = s.EmailVerified
	}
	writeJSON(w, http.StatusOK, body)
}

func tokenError(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func pick(override, fallback string) string {
	if override != "" {
		return override
	}
	return fallback
}

func randomString() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
