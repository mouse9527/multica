// Added by the mouse9527/multica fork: generic OpenID Connect web sign-in
// (M-881).

package oidcauth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// The login transaction (state, nonce and PKCE verifier) lives in one
// encrypted cookie between Begin and Finish. SameSite=Lax because the
// provider redirect that starts the flow is a top-level navigation; the
// exchange itself is a same-site fetch.
const (
	TransactionCookieName = "multica_oidc_tx"
	TransactionTTL        = 10 * time.Minute
)

// Errors of Finish, for the handler to map to response codes.
var (
	// ErrInvalidTransaction: no transaction cookie, an expired or forged one,
	// or a state or nonce that does not match it.
	ErrInvalidTransaction = errors.New("oidcauth: missing, expired or mismatched login transaction")
	// ErrCodeRejected: the token endpoint answered invalid_grant.
	ErrCodeRejected = errors.New("oidcauth: authorization code rejected by the provider")
	// ErrEmailNotVerified: no email, or email_verified is not true.
	ErrEmailNotVerified = errors.New("oidcauth: provider did not assert a verified email")
	// ErrInvalidIDToken: signature, issuer, audience or expiry check failed.
	ErrInvalidIDToken = errors.New("oidcauth: ID Token failed verification")
	// ErrProvider: the provider could not be reached or answered badly.
	ErrProvider = errors.New("oidcauth: provider request failed")
	// ErrInsecureEndpoint: discovery published, or a request was redirected
	// to, a URL without https (other than loopback http).
	ErrInsecureEndpoint = errors.New("oidcauth: provider endpoint is not https")
)

// Identity is what a successful sign-in proves.
type Identity struct {
	Issuer  string
	Subject string
	// Email is lower-cased and verified by the provider.
	Email string
	Name  string
}

// Provider is a discovered OpenID Connect provider ready to sign users in.
type Provider struct {
	cfg      Config
	oauth    oauth2.Config
	provider *oidc.Provider
	verifier *oidc.IDTokenVerifier
	aead     cipher.AEAD
	client   *http.Client
	secure   bool
	now      func() time.Time
}

// defaultHTTPClient bounds each provider call: the API server sets no
// WriteTimeout, so an unanswered call would otherwise hold the handler open.
var defaultHTTPClient = &http.Client{Timeout: 15 * time.Second}

// New runs discovery against cfg.Issuer and returns a ready provider. secret
// keys the transaction cookie encryption (the server's JWT secret); client
// nil selects a client with a 15s timeout. ctx bounds discovery only.
func New(ctx context.Context, cfg Config, secret []byte, client *http.Client) (*Provider, error) {
	if len(secret) == 0 {
		return nil, errors.New("oidcauth: empty sealing secret")
	}
	if !IsSecureURL(cfg.Issuer, cfg.AllowLoopbackHTTP) || !IsSecureURL(cfg.RedirectURI, cfg.AllowLoopbackHTTP) {
		return nil, fmt.Errorf("%w: issuer and redirect URI must be https%s", ErrInsecureURL, loopbackHint)
	}
	if client == nil {
		client = defaultHTTPClient
	}
	client = withoutDowngrade(client, cfg.AllowLoopbackHTTP)
	redirect, err := url.Parse(cfg.RedirectURI)
	if err != nil {
		return nil, fmt.Errorf("oidcauth: redirect URI: %w", err)
	}
	op, err := oidc.NewProvider(oidc.ClientContext(ctx, client), cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("oidcauth: discovery for %s: %w", cfg.Issuer, err)
	}
	if err := checkEndpoints(op, cfg.Issuer, cfg.AllowLoopbackHTTP); err != nil {
		return nil, err
	}
	aead, err := newTransactionAEAD(secret)
	if err != nil {
		return nil, err
	}
	p := &Provider{
		cfg: cfg,
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     op.Endpoint(),
			RedirectURL:  cfg.RedirectURI,
			Scopes:       cfg.Scopes,
		},
		provider: op,
		aead:     aead,
		client:   client,
		secure:   redirect.Scheme == "https",
		now:      time.Now,
	}
	p.verifier = op.Verifier(&oidc.Config{
		ClientID: cfg.ClientID,
		Now:      func() time.Time { return p.now() },
	})
	return p, nil
}

// withoutDowngrade returns a copy of client that refuses a redirect from
// https to http, loopback included, and any redirect IsSecureURL rejects, so
// a discovery, key, token or userinfo request cannot be bounced to plain
// http.
func withoutDowngrade(client *http.Client, allowLoopbackHTTP bool) *http.Client {
	c := *client
	next := client.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		downgrade := len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https"
		if downgrade || !IsSecureURL(req.URL.String(), allowLoopbackHTTP) {
			return fmt.Errorf("%w: refusing redirect to %s", ErrInsecureEndpoint, req.URL.Redacted())
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("oidcauth: stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

// checkEndpoints applies the transport rule to every endpoint the discovery
// document published. An https issuer must publish only https endpoints,
// loopback included: an http token endpoint would carry the client secret in
// clear, an http key set would let anyone on the path forge ID Tokens.
func checkEndpoints(op *oidc.Provider, issuer string, allowLoopbackHTTP bool) error {
	var doc struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := op.Claims(&doc); err != nil {
		return fmt.Errorf("oidcauth: discovery document: %w", err)
	}
	endpoints := map[string]string{
		"authorization_endpoint": op.Endpoint().AuthURL,
		"token_endpoint":         op.Endpoint().TokenURL,
		"jwks_uri":               doc.JWKSURI,
	}
	if u := op.UserInfoEndpoint(); u != "" {
		endpoints["userinfo_endpoint"] = u
	}
	httpsIssuer := isHTTPS(issuer)
	for name, u := range endpoints {
		if !IsSecureURL(u, allowLoopbackHTTP) || (httpsIssuer && !isHTTPS(u)) {
			return fmt.Errorf("%w: %s %q", ErrInsecureEndpoint, name, u)
		}
	}
	return nil
}

// ButtonLabel is the login button text the operator configured.
func (p *Provider) ButtonLabel() string { return p.cfg.ButtonLabel }

// Begin stores a fresh transaction in the cookie and returns the provider's
// authorization URL to redirect the browser to.
func (p *Provider) Begin(w http.ResponseWriter) (string, error) {
	state, err := randomToken()
	if err != nil {
		return "", err
	}
	nonce, err := randomToken()
	if err != nil {
		return "", err
	}
	verifier := oauth2.GenerateVerifier()
	sealed, err := p.seal(transaction{
		State:     state,
		Nonce:     nonce,
		Verifier:  verifier,
		ExpiresAt: p.now().Add(TransactionTTL).Unix(),
	})
	if err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     TransactionCookieName,
		Value:    sealed,
		Path:     "/",
		MaxAge:   int(TransactionTTL / time.Second),
		HttpOnly: true,
		Secure:   p.secure,
		SameSite: http.SameSiteLaxMode,
	})
	return p.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

// Finish consumes the transaction cookie, exchanges code for tokens, verifies
// the ID Token and returns the verified identity. The cookie is cleared
// whatever the outcome, so a transaction is good for one attempt.
func (p *Provider) Finish(ctx context.Context, w http.ResponseWriter, r *http.Request, code, state string) (Identity, error) {
	tx, err := p.takeTransaction(w, r)
	if err != nil {
		return Identity{}, err
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(tx.State)) != 1 {
		return Identity{}, ErrInvalidTransaction
	}

	ctx = oidc.ClientContext(ctx, p.client)
	tok, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(tx.Verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			return Identity{}, ErrCodeRejected
		}
		return Identity{}, fmt.Errorf("%w: token exchange: %v", ErrProvider, err)
	}
	rawIDToken, _ := tok.Extra("id_token").(string)
	if rawIDToken == "" {
		return Identity{}, fmt.Errorf("%w: token response has no id_token", ErrProvider)
	}
	idToken, err := p.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %v", ErrInvalidIDToken, err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(tx.Nonce)) != 1 {
		return Identity{}, ErrInvalidTransaction
	}

	var claims identityClaims
	if err := idToken.Claims(&claims); err != nil {
		return Identity{}, fmt.Errorf("%w: claims: %v", ErrInvalidIDToken, err)
	}
	// Providers may leave profile claims out of the ID Token; the userinfo
	// endpoint then has them, for the same subject.
	if strings.TrimSpace(claims.Email) == "" && p.provider.UserInfoEndpoint() != "" {
		info, err := p.provider.UserInfo(ctx, oauth2.StaticTokenSource(tok))
		if err != nil {
			return Identity{}, fmt.Errorf("%w: userinfo: %v", ErrProvider, err)
		}
		if info.Subject != idToken.Subject {
			return Identity{}, fmt.Errorf("%w: userinfo subject does not match the ID Token", ErrInvalidIDToken)
		}
		var extra identityClaims
		if err := info.Claims(&extra); err != nil {
			return Identity{}, fmt.Errorf("%w: userinfo claims: %v", ErrProvider, err)
		}
		claims.Email, claims.EmailVerified = extra.Email, extra.EmailVerified
		if claims.Name == "" {
			claims.Name = extra.Name
		}
	}

	email := strings.ToLower(strings.TrimSpace(claims.Email))
	verified, _ := claims.EmailVerified.(bool)
	if email == "" || !verified {
		return Identity{}, ErrEmailNotVerified
	}
	return Identity{
		Issuer:  idToken.Issuer,
		Subject: idToken.Subject,
		Email:   email,
		Name:    strings.TrimSpace(string(claims.Name)),
	}, nil
}

type identityClaims struct {
	Email string `json:"email"`
	// EmailVerified must be the JSON boolean true. A string "true", a
	// number or an absent claim all count as unverified.
	EmailVerified any `json:"email_verified"`
	// Name only seeds the display name of a new account, so a name claim
	// that is not a string is ignored instead of failing the sign-in.
	Name lenientString `json:"name"`
}

// lenientString decodes a JSON string and leaves the value empty for any
// other JSON type.
type lenientString string

func (s *lenientString) UnmarshalJSON(data []byte) error {
	var v string
	if json.Unmarshal(data, &v) == nil {
		*s = lenientString(v)
	}
	return nil
}

type transaction struct {
	State     string `json:"s"`
	Nonce     string `json:"n"`
	Verifier  string `json:"v"`
	ExpiresAt int64  `json:"e"`
}

func (p *Provider) takeTransaction(w http.ResponseWriter, r *http.Request) (transaction, error) {
	c, cookieErr := r.Cookie(TransactionCookieName)
	http.SetCookie(w, &http.Cookie{
		Name:     TransactionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   p.secure,
		SameSite: http.SameSiteLaxMode,
	})
	if cookieErr != nil {
		return transaction{}, ErrInvalidTransaction
	}
	tx, err := p.open(c.Value)
	if err != nil || p.now().Unix() > tx.ExpiresAt {
		return transaction{}, ErrInvalidTransaction
	}
	return tx, nil
}

// transactionKeyLabel separates the cookie key from every other use of the
// JWT secret.
const transactionKeyLabel = "multica oidc login transaction v1"

func newTransactionAEAD(secret []byte) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(transactionKeyLabel))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, fmt.Errorf("oidcauth: cipher: %w", err)
	}
	return cipher.NewGCM(block)
}

func (p *Provider) seal(tx transaction) (string, error) {
	plain, err := json.Marshal(tx)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, p.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := p.aead.Seal(nonce, nonce, plain, []byte(TransactionCookieName))
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (p *Provider) open(value string) (transaction, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return transaction{}, err
	}
	ns := p.aead.NonceSize()
	if len(raw) < ns {
		return transaction{}, errors.New("oidcauth: short transaction")
	}
	plain, err := p.aead.Open(nil, raw[:ns], raw[ns:], []byte(TransactionCookieName))
	if err != nil {
		return transaction{}, err
	}
	var tx transaction
	if err := json.Unmarshal(plain, &tx); err != nil {
		return transaction{}, err
	}
	return tx, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
