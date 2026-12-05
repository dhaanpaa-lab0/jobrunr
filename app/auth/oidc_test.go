package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"nexussds.com/jobrunr/app/queue"
)

// mockIdP is a minimal OpenID provider: discovery, JWKS and a token endpoint
// that enforces PKCE.
type mockIdP struct {
	srv       *httptest.Server
	key       *rsa.PrivateKey
	challenge string // code_challenge from the authorization request
	nonce     string
	claims    map[string]any // extra claims for the next ID token
	t         *testing.T
}

func newMockIdP(t *testing.T) *mockIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockIdP{key: key, t: t, claims: map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": m.srv.URL, "authorization_endpoint": m.srv.URL + "/auth", "token_endpoint": m.srv.URL + "/token",
			"jwks_uri": m.srv.URL + "/jwks", "userinfo_endpoint": m.srv.URL + "/userinfo",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "good-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != m.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer",
			"id_token": m.sign("test-client", m.nonce, m.claims),
		})
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"sub": "user-1", "groups": []string{"ops"}})
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockIdP) sign(aud, nonce string, extra map[string]any) string {
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: m.key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		m.t.Fatal(err)
	}
	c := map[string]any{"iss": m.srv.URL, "sub": "user-1", "aud": aud, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
	if nonce != "" {
		c["nonce"] = nonce
	}
	for k, v := range extra {
		c[k] = v
	}
	tok, err := jwt.Signed(sig).Claims(c).Serialize()
	if err != nil {
		m.t.Fatal(err)
	}
	return tok
}

func newTestService(t *testing.T) *Service {
	q, err := queue.Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	return NewService(func() *queue.Queue { return q })
}

func oidcSetup(t *testing.T) (*Service, *mockIdP) {
	idp := newMockIdP(t)
	svc := newTestService(t)
	found, err := Discover(context.Background(), OIDCConfig{Issuer: idp.srv.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if found.AuthURL != idp.srv.URL+"/auth" || found.JWKSURL != idp.srv.URL+"/jwks" || found.Issuer != idp.srv.URL {
		t.Fatalf("discovery: %+v", found)
	}
	found.ClientID, found.ClientSecret = "test-client", "s3cret"
	found.RoleType, found.RoleAdmin, found.RoleOperator, found.RoleViewer = "roles", "jr-admin", "jr-op,jr-ops", "jr-view"
	if err := svc.Save(Config{Mode: ModeOIDC, OIDC: found}, ""); err != nil {
		t.Fatal(err)
	}
	return svc, idp
}

func TestOIDCAuthorizationCodeWithPKCE(t *testing.T) {
	svc, idp := oidcSetup(t)

	start := func() (state string) {
		authURL, state, err := svc.OIDCStart("http://jobs.test", "/run")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(authURL)
		q := u.Query()
		if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
			q.Get("state") != state || q.Get("nonce") == "" || q.Get("redirect_uri") != "http://jobs.test/oidc/callback" ||
			q.Get("client_id") != "test-client" || !strings.Contains(q.Get("scope"), "openid") {
			t.Fatalf("authorization request: %s", authURL)
		}
		idp.challenge, idp.nonce = q.Get("code_challenge"), q.Get("nonce")
		return state
	}

	// Role from a list claim.
	idp.claims = map[string]any{"roles": []string{"jr-ops", "other"}, "preferred_username": "dana"}
	st := start()
	name, role, next, err := svc.OIDCFinish(context.Background(), st, st, "good-code")
	if err != nil || name != "dana" || role != RoleOperator || next != "/run" {
		t.Fatalf("finish = %q %v %q %v", name, role, next, err)
	}
	// The state is single use.
	if _, _, _, err := svc.OIDCFinish(context.Background(), st, st, "good-code"); err == nil {
		t.Fatal("state replay accepted")
	}
	// State must match the browser's cookie.
	st = start()
	if _, _, _, err := svc.OIDCFinish(context.Background(), st, "different", "good-code"); err == nil {
		t.Fatal("state/cookie mismatch accepted")
	}
	// A wrong code (or wrong PKCE verifier) is refused by the provider.
	st = start()
	if _, _, _, err := svc.OIDCFinish(context.Background(), st, st, "bad-code"); err == nil {
		t.Fatal("bad code accepted")
	}
	// Nonce must match.
	st = start()
	idp.nonce = "something-else"
	if _, _, _, err := svc.OIDCFinish(context.Background(), st, st, "good-code"); err == nil {
		t.Fatal("wrong nonce accepted")
	}
	// No mapped role -> refused (userinfo has groups, not roles).
	idp.claims = map[string]any{"roles": []string{"unrelated"}}
	st = start()
	if _, _, _, err := svc.OIDCFinish(context.Background(), st, st, "good-code"); err != ErrNoRole {
		t.Fatalf("no role: %v", err)
	}
	// Nested claim path via a role claim in userinfo.
	cfg := svc.Config()
	cfg.OIDC.RoleType = "groups"
	cfg.OIDC.RoleViewer = "ops"
	if err := svc.Save(cfg, ""); err != nil {
		t.Fatal(err)
	}
	idp.claims = map[string]any{}
	st = start()
	if _, role, _, err := svc.OIDCFinish(context.Background(), st, st, "good-code"); err != nil || role != RoleViewer {
		t.Fatalf("userinfo role: %v %v", role, err)
	}
}

func TestBearerJWT(t *testing.T) {
	svc, idp := oidcSetup(t)
	p, err := svc.VerifyBearer(context.Background(), idp.sign("test-client", "", map[string]any{"roles": []string{"jr-admin"}, "email": "ci@example.com"}))
	if err != nil || p.Role != RoleAdmin || p.Name != "ci@example.com" || p.Via != "bearer" {
		t.Fatalf("bearer = %+v, %v", p, err)
	}
	if _, err := svc.VerifyBearer(context.Background(), idp.sign("another-app", "", map[string]any{"roles": []string{"jr-admin"}})); err == nil {
		t.Error("token for another audience accepted")
	}
	if _, err := svc.VerifyBearer(context.Background(), idp.sign("test-client", "", map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})); err == nil {
		t.Error("expired token accepted")
	}
	if _, err := svc.VerifyBearer(context.Background(), idp.sign("test-client", "", nil)); err != ErrNoRole {
		t.Errorf("token without role: %v", err)
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged := (&mockIdP{srv: idp.srv, key: other, t: t}).sign("test-client", "", map[string]any{"roles": []string{"jr-admin"}})
	if _, err := svc.VerifyBearer(context.Background(), forged); err == nil {
		t.Error("token signed with a foreign key accepted")
	}
}

func TestRoleFromClaims(t *testing.T) {
	o := OIDCConfig{RoleType: "realm_access.roles", RoleAdmin: "a", RoleOperator: "o1, o2", RoleViewer: "v"}
	cases := []struct {
		claims map[string]any
		want   Role
	}{
		{map[string]any{"realm_access": map[string]any{"roles": []any{"v", "o2"}}}, RoleOperator},
		{map[string]any{"realm_access": map[string]any{"roles": []any{"v", "a"}}}, RoleAdmin},
		{map[string]any{"realm_access.roles": []any{"v"}}, RoleViewer}, // literal key wins
		{map[string]any{"realm_access": map[string]any{"roles": "o1 x"}}, RoleOperator},
		{map[string]any{"realm_access": map[string]any{"roles": []any{"x"}}}, RoleNone},
		{map[string]any{}, RoleNone},
	}
	for i, c := range cases {
		if got := RoleFromClaims(c.claims, o); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
	// An unset role value never matches an empty claim entry.
	if got := RoleFromClaims(map[string]any{"roles": []any{""}}, OIDCConfig{RoleType: "roles"}); got != RoleNone {
		t.Errorf("empty mapping matched: %v", got)
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/run": "/run", "/jobs/abc?x=1": "/jobs/abc?x=1", "": "/", "//evil.com": "/", "https://evil.com": "/",
		"/\\evil.com": "/", "/login": "/", "/a\r\nSet-Cookie: x": "/", "evil": "/",
	} {
		if got := SafeNext(in); got != want {
			t.Errorf("SafeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateRefusesLockout(t *testing.T) {
	if (Config{Mode: ModeStatic}).Validate() == nil {
		t.Error("static without an admin password accepted")
	}
	o := OIDCConfig{Issuer: "http://idp.example", ClientID: "c", AuthURL: "https://a", TokenURL: "https://t", JWKSURL: "https://j", RoleType: "roles", RoleAdmin: "x"}
	if (Config{Mode: ModeOIDC, OIDC: o}).Validate() == nil {
		t.Error("plain-http issuer accepted")
	}
	o.Issuer = "https://idp.example"
	if err := (Config{Mode: ModeOIDC, OIDC: o}).Validate(); err != nil {
		t.Errorf("valid config rejected: %v", err)
	}
	o.RoleAdmin = ""
	if (Config{Mode: ModeOIDC, OIDC: o}).Validate() == nil {
		t.Error("oidc without an admin role accepted")
	}
}

func TestSeedFromEnvAndFailClosed(t *testing.T) {
	t.Setenv("JOBRUNR_AUTH_MODE", "static")
	t.Setenv("JOBRUNR_AUTH_ADMIN_PASSWORD", "env-admin-pw")
	svc := newTestService(t)
	cfg := svc.Config()
	if cfg.Mode != ModeStatic || !strings.HasPrefix(cfg.AdminHash, "$2") || strings.Contains(cfg.AdminHash, "env-admin") {
		t.Fatalf("seed: %+v", cfg)
	}
	if role, err := svc.LoginStatic("env-admin-pw", "1.1.1.1"); err != nil || role != RoleAdmin {
		t.Fatalf("login: %v %v", role, err)
	}
	// Damaged stored config never opens the server up.
	q := svc.getQueue()
	if err := q.AuthPut(configKey, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	svc2 := NewService(svc.getQueue)
	if svc2.Mode() == ModeNone {
		t.Fatal("corrupt config fell back to no authentication")
	}
}

// signHS256 signs a token with a shared secret, as authentik does without a signing key.
func (m *mockIdP) signHS256(secret []byte, aud, nonce string, extra map[string]any) string {
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: secret}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		m.t.Fatal(err)
	}
	c := map[string]any{"iss": m.srv.URL, "sub": "user-1", "aud": aud, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix()}
	if nonce != "" {
		c["nonce"] = nonce
	}
	for k, v := range extra {
		c[k] = v
	}
	tok, err := jwt.Signed(sig).Claims(c).Serialize()
	if err != nil {
		m.t.Fatal(err)
	}
	return tok
}

func TestHS256Tokens(t *testing.T) {
	svc, idp := oidcSetup(t)
	secret := []byte("a-long-enough-client-secret-0123") // not the configured one yet
	claims := map[string]any{"roles": []string{"jr-admin"}}

	// Off by default: HS256 is refused, even with the right secret.
	if _, err := svc.VerifyBearer(context.Background(), idp.signHS256(secret, "test-client", "", claims)); err == nil {
		t.Fatal("HS256 accepted while disabled")
	}

	// A short secret is refused when enabling HS256.
	cfg := svc.Config()
	cfg.OIDC.AllowHS256 = true
	if err := svc.Save(cfg, ""); err == nil {
		t.Fatal("HS256 enabled with a short client secret")
	}
	cfg.OIDC.ClientSecret = "a-long-enough-client-secret-0123"
	secret = []byte(cfg.OIDC.ClientSecret)
	if err := svc.Save(cfg, ""); err != nil {
		t.Fatal(err)
	}

	p, err := svc.VerifyBearer(context.Background(), idp.signHS256(secret, "test-client", "", claims))
	if err != nil || p.Role != RoleAdmin {
		t.Fatalf("HS256 bearer: %+v %v", p, err)
	}
	if _, err := svc.VerifyBearer(context.Background(), idp.signHS256([]byte("another-secret-of-sufficient-length"), "test-client", "", claims)); err == nil {
		t.Error("HS256 token with the wrong secret accepted")
	}
	if _, err := svc.VerifyBearer(context.Background(), idp.signHS256(secret, "another-app", "", claims)); err == nil {
		t.Error("HS256 token for another audience accepted")
	}
	// RS256 from the JWKS keeps working.
	if _, err := svc.VerifyBearer(context.Background(), idp.sign("test-client", "", claims)); err != nil {
		t.Errorf("RS256 broken by enabling HS256: %v", err)
	}
	// Algorithm confusion: the public key bytes used as an HMAC secret must not verify.
	pub, _ := json.Marshal(idp.key.PublicKey.N.Bytes())
	if _, err := svc.VerifyBearer(context.Background(), idp.signHS256(pub, "test-client", "", claims)); err == nil {
		t.Error("HS256 token keyed with public key material accepted")
	}
	// alg=none is never accepted.
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"`+idp.srv.URL+`","aud":"test-client","exp":9999999999,"roles":["jr-admin"]}`)) + "."
	if _, err := svc.VerifyBearer(context.Background(), none); err == nil {
		t.Error("unsigned token accepted")
	}
}
