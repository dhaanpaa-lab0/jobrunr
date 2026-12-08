package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

const loginTTL = 10 * time.Minute

var httpClient = &http.Client{Timeout: 10 * time.Second}

// checkURL requires https, except for loopback hosts (local development).
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("%q is not a valid URL", raw)
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		h := u.Hostname()
		if h == "localhost" || net.ParseIP(h).IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("%q must use https", raw)
}

// Discover reads <issuer>/.well-known/openid-configuration and returns cfg
// with the endpoints filled in (other fields are kept).
func Discover(ctx context.Context, cfg OIDCConfig) (OIDCConfig, error) {
	issuer := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	if issuer == "" {
		return cfg, errors.New("enter the issuer URL first")
	}
	if err := checkURL(issuer); err != nil {
		return cfg, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return cfg, err
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return cfg, fmt.Errorf("could not reach the issuer: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return cfg, fmt.Errorf("issuer answered %s for its .well-known/openid-configuration", res.Status)
	}
	var doc struct {
		Issuer      string `json:"issuer"`
		AuthURL     string `json:"authorization_endpoint"`
		TokenURL    string `json:"token_endpoint"`
		JWKSURL     string `json:"jwks_uri"`
		UserinfoURL string `json:"userinfo_endpoint"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&doc); err != nil {
		return cfg, fmt.Errorf("the discovery document is not valid JSON: %w", err)
	}
	if strings.TrimRight(doc.Issuer, "/") != issuer {
		return cfg, fmt.Errorf("the discovery document names issuer %q, not %q", doc.Issuer, issuer)
	}
	if doc.AuthURL == "" || doc.TokenURL == "" || doc.JWKSURL == "" {
		return cfg, errors.New("the discovery document lacks an authorization, token or jwks endpoint")
	}
	for _, u := range []string{doc.AuthURL, doc.TokenURL, doc.JWKSURL, doc.UserinfoURL} {
		if u != "" {
			if err := checkURL(u); err != nil {
				return cfg, err
			}
		}
	}
	cfg.Issuer = doc.Issuer // exactly as the provider spells it: tokens must match it
	cfg.AuthURL, cfg.TokenURL, cfg.JWKSURL, cfg.UserinfoURL = doc.AuthURL, doc.TokenURL, doc.JWKSURL, doc.UserinfoURL
	return cfg, nil
}

// getProvider returns the (cached) provider built from the stored endpoints.
func (s *Service) getProvider(cfg Config) (*oidc.Provider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.provider != nil && s.provGen == s.gen {
		return s.provider, nil
	}
	o := cfg.OIDC
	// Background context: the key set refreshes its keys with it for the provider's lifetime.
	p := (&oidc.ProviderConfig{
		IssuerURL: o.Issuer, AuthURL: o.AuthURL, TokenURL: o.TokenURL,
		UserInfoURL: o.UserinfoURL, JWKSURL: o.JWKSURL,
	}).NewProvider(oidc.ClientContext(context.Background(), httpClient))
	ctx := oidc.ClientContext(context.Background(), httpClient)
	var ks oidc.KeySet = oidc.NewRemoteKeySet(ctx, o.JWKSURL)
	if o.AllowHS256 {
		ks = &hybridKeySet{remote: ks, secret: []byte(o.ClientSecret)}
	}
	s.provider, s.keys, s.provGen = p, ks, s.gen
	return p, nil
}

// verifier builds an ID token verifier for the given audience.
func (s *Service) verifier(cfg Config, aud string) (*oidc.IDTokenVerifier, error) {
	if _, err := s.getProvider(cfg); err != nil {
		return nil, err
	}
	s.mu.Lock()
	ks := s.keys
	s.mu.Unlock()
	c := &oidc.Config{ClientID: aud}
	if cfg.OIDC.AllowHS256 {
		c.SupportedSigningAlgs = []string{oidc.RS256, "HS256"}
	}
	return oidc.NewVerifier(cfg.OIDC.Issuer, ks, c), nil
}

// hybridKeySet verifies HS256 signatures with a shared secret and hands every
// other algorithm to the provider's JWKS. The algorithm is read from the token
// header and decides the key source, so a public key is never used as an HMAC key.
type hybridKeySet struct {
	remote oidc.KeySet
	secret []byte
}

func (h *hybridKeySet) VerifySignature(ctx context.Context, token string) ([]byte, error) {
	hdr, _, _ := strings.Cut(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(hdr)
	if err != nil {
		return nil, errors.New("malformed token header")
	}
	var head struct {
		Alg string `json:"alg"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, errors.New("malformed token header")
	}
	if head.Alg != "HS256" {
		return h.remote.VerifySignature(ctx, token)
	}
	jws, err := jose.ParseSigned(token, []jose.SignatureAlgorithm{jose.HS256})
	if err != nil {
		return nil, err
	}
	return jws.Verify(h.secret)
}

// redirectURL is where the provider sends the browser back to.
func redirectURL(o OIDCConfig, base string) string {
	if o.RedirectURL != "" {
		return o.RedirectURL
	}
	return strings.TrimRight(base, "/") + "/oidc/callback"
}

// RedirectURL is the callback URL to register with the provider.
func (s *Service) RedirectURL(base string) string { return redirectURL(s.Config().OIDC, base) }

type oidcPending struct {
	verifier string
	nonce    string
	next     string
	redirect string
	expires  time.Time
}

// OIDCStart begins an authorization-code flow with PKCE (S256) and returns the
// provider URL and the state that must also be set as the browser's cookie.
func (s *Service) OIDCStart(base, next string) (authURL, state string, err error) {
	cfg := s.Config()
	if cfg.Mode != ModeOIDC {
		return "", "", errors.New("OIDC login is not enabled")
	}
	state = randomToken(24)
	p := oidcPending{
		verifier: oauth2.GenerateVerifier(), nonce: randomToken(24), next: SafeNext(next),
		redirect: redirectURL(cfg.OIDC, base), expires: time.Now().Add(loginTTL),
	}
	s.pendingMu.Lock()
	now := time.Now()
	for k, v := range s.pending {
		if now.After(v.expires) {
			delete(s.pending, k)
		}
	}
	if len(s.pending) > 1000 {
		s.pendingMu.Unlock()
		return "", "", ErrThrottled
	}
	s.pending[state] = p
	s.pendingMu.Unlock()

	oc := oauthConfig(cfg.OIDC, p.redirect)
	return oc.AuthCodeURL(state, oauth2.S256ChallengeOption(p.verifier), oidc.Nonce(p.nonce)), state, nil
}

func oauthConfig(o OIDCConfig, redirect string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: o.ClientID, ClientSecret: o.ClientSecret, RedirectURL: redirect, Scopes: o.ScopeList(),
		Endpoint: oauth2.Endpoint{AuthURL: o.AuthURL, TokenURL: o.TokenURL},
	}
}

// OIDCFinish completes the flow: it checks the state against the browser's
// cookie, exchanges the code (with the PKCE verifier), verifies the ID token and
// nonce, and maps the role claim. It returns the user and where to go next.
func (s *Service) OIDCFinish(ctx context.Context, state, cookieState, code string) (name string, role Role, next string, err error) {
	if state == "" || !CSRFValid(cookieState, state) {
		return "", RoleNone, "", errors.New("the login attempt does not belong to this browser; start again")
	}
	s.pendingMu.Lock()
	p, ok := s.pending[state]
	delete(s.pending, state) // single use
	s.pendingMu.Unlock()
	if !ok || time.Now().After(p.expires) {
		return "", RoleNone, "", errors.New("the login attempt expired; start again")
	}
	cfg := s.Config()
	if cfg.Mode != ModeOIDC {
		return "", RoleNone, "", errors.New("OIDC login is not enabled")
	}
	prov, err := s.getProvider(cfg)
	if err != nil {
		return "", RoleNone, "", fmt.Errorf("provider setup failed: %w", err)
	}
	ver, err := s.verifier(cfg, cfg.OIDC.ClientID)
	if err != nil {
		return "", RoleNone, "", fmt.Errorf("provider setup failed: %w", err)
	}
	ctx = oidc.ClientContext(ctx, httpClient)
	tok, err := oauthConfig(cfg.OIDC, p.redirect).Exchange(ctx, code, oauth2.VerifierOption(p.verifier))
	if err != nil {
		return "", RoleNone, "", fmt.Errorf("code exchange failed: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return "", RoleNone, "", errors.New("the provider returned no ID token")
	}
	idt, err := ver.Verify(ctx, raw)
	if err != nil {
		return "", RoleNone, "", fmt.Errorf("ID token rejected: %w", err)
	}
	if !CSRFValid(p.nonce, idt.Nonce) {
		return "", RoleNone, "", errors.New("ID token nonce mismatch")
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return "", RoleNone, "", err
	}
	role = RoleFromClaims(claims, cfg.OIDC)
	if role == RoleNone && cfg.OIDC.UserinfoURL != "" { // many providers keep roles in userinfo
		if ui, uerr := prov.UserInfo(ctx, oauth2.StaticTokenSource(tok)); uerr == nil && ui.Subject == idt.Subject {
			extra := map[string]any{}
			if ui.Claims(&extra) == nil {
				for k, v := range extra {
					if _, has := claims[k]; !has {
						claims[k] = v
					}
				}
				role = RoleFromClaims(claims, cfg.OIDC)
			}
		}
	}
	name = DisplayName(claims, idt.Subject)
	if role == RoleNone {
		return name, RoleNone, "", ErrNoRole
	}
	return name, role, p.next, nil
}

// VerifyBearer validates an API JWT (signature, issuer, expiry, audience) and
// maps its role claim. The audience defaults to the client ID.
func (s *Service) VerifyBearer(ctx context.Context, token string) (*Principal, error) {
	cfg := s.Config()
	if cfg.Mode != ModeOIDC {
		return nil, errors.New("bearer tokens are only accepted with OIDC authentication")
	}
	aud := cfg.OIDC.Audience
	if aud == "" {
		aud = cfg.OIDC.ClientID
	}
	ver, err := s.verifier(cfg, aud)
	if err != nil {
		return nil, err
	}
	idt, err := ver.Verify(oidc.ClientContext(ctx, httpClient), token)
	if err != nil {
		return nil, err
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	role := RoleFromClaims(claims, cfg.OIDC)
	if role == RoleNone {
		return nil, ErrNoRole
	}
	return &Principal{Name: DisplayName(claims, idt.Subject), Role: role, Via: "bearer"}, nil
}

// DisplayName picks a readable identity from the claims.
func DisplayName(claims map[string]any, subject string) string {
	for _, k := range []string{"preferred_username", "email", "name"} {
		if v, ok := claims[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return subject
}

// claim looks up a claim by exact name, then as a dotted path into nested objects.
func claim(claims map[string]any, path string) any {
	if v, ok := claims[path]; ok {
		return v
	}
	var cur any = claims
	for part := range strings.SplitSeq(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		if cur, ok = m[part]; !ok {
			return nil
		}
	}
	return cur
}

func splitValues(s string) []string {
	var out []string
	for v := range strings.SplitSeq(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// RoleFromClaims maps the configured role claim to the highest matching role.
func RoleFromClaims(claims map[string]any, o OIDCConfig) Role {
	have := map[string]bool{}
	switch v := claim(claims, strings.TrimSpace(o.RoleType)).(type) {
	case string:
		for _, f := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' }) {
			have[f] = true
		}
	case []any:
		for _, e := range v {
			if s, ok := e.(string); ok {
				have[s] = true
			}
		}
	case []string:
		for _, s := range v {
			have[s] = true
		}
	}
	has := func(cfg string) bool {
		for _, want := range splitValues(cfg) {
			if have[want] {
				return true
			}
		}
		return false
	}
	switch {
	case has(o.RoleAdmin):
		return RoleAdmin
	case has(o.RoleOperator):
		return RoleOperator
	case has(o.RoleViewer):
		return RoleViewer
	}
	return RoleNone
}

// SafeNext only allows same-site relative redirects after login.
func SafeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") ||
		strings.ContainsAny(next, "\r\n") || strings.HasPrefix(next, "/login") || strings.HasPrefix(next, "/oidc/") {
		return "/"
	}
	return next
}
