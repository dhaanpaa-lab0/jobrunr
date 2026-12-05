package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/spf13/viper"
	"golang.org/x/crypto/bcrypt"

	"nexussds.com/jobrunr/app/queue"
)

const (
	configKey     = "config"
	sessionPrefix = "session:"
	// SessionTTL is how long a login lasts.
	SessionTTL = 12 * time.Hour
)

// Config is the stored authentication configuration.
type Config struct {
	Mode Mode `json:"mode"`

	// Shared static passwords (bcrypt hashes). Viewer is optional.
	AdminHash    string `json:"admin_hash,omitempty"`
	OperatorHash string `json:"operator_hash,omitempty"`
	ViewerHash   string `json:"viewer_hash,omitempty"`

	OIDC OIDCConfig `json:"oidc"`
}

// OIDCConfig is the OpenID Connect provider and role mapping.
type OIDCConfig struct {
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"` // never shown again in the UI
	RedirectURL  string `json:"redirect_url,omitempty"`  // default: <public URL>/oidc/callback
	Scopes       string `json:"scopes,omitempty"`        // space separated; default "openid profile email"
	// Audience API JWTs must carry (default: the client ID).
	Audience string `json:"audience,omitempty"`
	// AllowHS256 also accepts ID tokens and API JWTs signed with HS256, using
	// the client secret as the shared key (what authentik does when its
	// provider has no signing key). RS256 via the JWKS stays accepted.
	AllowHS256 bool `json:"allow_hs256,omitempty"`

	// Endpoints, normally filled in from <issuer>/.well-known/openid-configuration.
	AuthURL     string `json:"auth_url"`
	TokenURL    string `json:"token_url"`
	JWKSURL     string `json:"jwks_url"`
	UserinfoURL string `json:"userinfo_url,omitempty"`

	// Role mapping. RoleType is the claim holding the user's roles (a dotted
	// path such as realm_access.roles reaches into nested objects); the other
	// three are the claim values (comma separated for several) that grant each role.
	RoleType     string `json:"role_type"`
	RoleAdmin    string `json:"role_admin"`
	RoleOperator string `json:"role_operator"`
	RoleViewer   string `json:"role_viewer"`
}

// MinHS256Secret is the shortest client secret usable as an HS256 key (the JOSE library requires 256 bits).
const MinHS256Secret = 32

// DefaultScopes are requested when none are configured.
const DefaultScopes = "openid profile email"

// ScopeList splits the configured scopes, always including "openid".
func (o OIDCConfig) ScopeList() []string {
	f := strings.Fields(strings.NewReplacer(",", " ").Replace(o.Scopes))
	if len(f) == 0 {
		f = strings.Fields(DefaultScopes)
	}
	for _, s := range f {
		if s == oidc.ScopeOpenID {
			return f
		}
	}
	return append([]string{oidc.ScopeOpenID}, f...)
}

// Service holds the authentication state of a running server.
type Service struct {
	getQueue func() *queue.Queue

	mu       sync.Mutex
	cfg      *Config
	gen      uint64 // bumped on every config change
	provider *oidc.Provider
	keys     oidc.KeySet // JWKS key set (plus HS256 when allowed) used by the verifiers
	provGen  uint64

	pendingMu sync.Mutex
	pending   map[string]oidcPending // OIDC logins in flight, by state

	cacheMu sync.Mutex
	cache   map[string]cachedLogin // verified static passwords, by HMAC
	cacheK  []byte

	limit *limiter
}

// NewService creates the service. getQueue is called on use, so the job
// queue may be opened after the service is created.
func NewService(getQueue func() *queue.Queue) *Service {
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	return &Service{
		getQueue: getQueue,
		pending:  map[string]oidcPending{},
		cache:    map[string]cachedLogin{},
		cacheK:   k,
		limit:    newLimiter(8, 10*time.Minute),
	}
}

// Config returns a copy of the current configuration. On first use it is
// seeded from JOBRUNR_AUTH_* / JOBRUNR_OIDC_* settings (default: no authentication).
func (s *Service) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return *s.load()
}

func (s *Service) load() *Config {
	if s.cfg != nil {
		return s.cfg
	}
	q := s.getQueue()
	cfg := Config{Mode: ModeNone}
	b, err := q.AuthGet(configKey)
	switch {
	case err == nil:
		if jerr := json.Unmarshal(b, &cfg); jerr != nil || !cfg.Mode.Valid() {
			// Fail closed: never fall back to open access on a damaged config.
			log.Printf("auth: stored configuration is unreadable (%v); refusing all logins until it is fixed or reset with `jobrunr auth reset`", jerr)
			cfg = Config{Mode: ModeStatic} // no passwords set: nobody can log in
		}
	case errors.Is(err, queue.ErrNotFound):
		if _, rerr := q.AuthGet("reset"); rerr != nil {
			cfg = seedFromSettings()
			if data, merr := json.Marshal(cfg); merr == nil {
				if perr := q.AuthPut(configKey, data); perr != nil {
					log.Printf("auth: could not store configuration: %v", perr)
				}
			}
		}
	default:
		log.Printf("auth: could not read configuration: %v", err)
		cfg = Config{Mode: ModeStatic}
	}
	if cfg.Mode == ModeNone {
		log.Print("auth: WARNING authentication is disabled; everyone who can reach this server has full administrator access")
	}
	s.cfg = &cfg
	return s.cfg
}

// seedFromSettings builds the first configuration from viper (flags, env, .env, config file).
func seedFromSettings() Config {
	cfg := Config{Mode: Mode(strings.ToLower(strings.TrimSpace(viper.GetString("auth_mode"))))}
	if cfg.Mode == "" {
		cfg.Mode = ModeNone
	}
	if !cfg.Mode.Valid() {
		log.Printf("auth: invalid auth_mode %q, authentication stays off", cfg.Mode)
		cfg.Mode = ModeNone
	}
	hash := func(key string) string {
		v := viper.GetString(key)
		if v == "" {
			return ""
		}
		if strings.HasPrefix(v, "$2") { // already a bcrypt hash
			return v
		}
		h, err := queue.HashPassword(v)
		if err != nil {
			log.Printf("auth: %s ignored: %v", key, err)
			return ""
		}
		return h
	}
	cfg.AdminHash = hash("auth_admin_password")
	cfg.OperatorHash = hash("auth_operator_password")
	cfg.ViewerHash = hash("auth_viewer_password")
	g := viper.GetString
	cfg.OIDC = OIDCConfig{
		Issuer: g("oidc_issuer"), ClientID: g("oidc_client_id"), ClientSecret: g("oidc_client_secret"),
		RedirectURL: g("oidc_redirect_url"), Scopes: g("oidc_scopes"), Audience: g("oidc_audience"),
		AllowHS256: viper.GetBool("oidc_allow_hs256"),
		RoleType:   g("oidc_role_type"), RoleAdmin: g("oidc_role_admin"),
		RoleOperator: g("oidc_role_operator"), RoleViewer: g("oidc_role_viewer"),
	}
	if cfg.OIDC.RoleType == "" {
		cfg.OIDC.RoleType = "roles"
	}
	if cfg.Mode == ModeStatic && cfg.AdminHash == "" {
		log.Print("auth: auth_mode=static needs auth_admin_password; authentication stays off")
		cfg.Mode = ModeNone
	}
	if cfg.Mode == ModeOIDC {
		if err := cfg.validateOIDC(); err != nil {
			log.Printf("auth: auth_mode=oidc is not usable (%v); authentication stays off", err)
			cfg.Mode = ModeNone
		}
	}
	return cfg
}

// Mode is the active authentication mode.
func (s *Service) Mode() Mode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load().Mode
}

// Save validates and stores a new configuration. Existing sessions other than
// keepSession (a session token, may be empty) are ended.
func (s *Service) Save(cfg Config, keepSession string) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if err := s.getQueue().AuthPut(configKey, data); err != nil {
		return err
	}
	_ = s.getQueue().AuthDelete("reset")
	s.cfg = &cfg
	s.gen++
	s.provider, s.keys = nil, nil
	s.cacheMu.Lock()
	s.cache = map[string]cachedLogin{}
	s.cacheMu.Unlock()
	return s.revokeAllLocked(keepSession)
}

// Validate checks that the configuration cannot lock everyone out.
func (c Config) Validate() error {
	switch c.Mode {
	case ModeNone:
		return nil
	case ModeStatic:
		if c.AdminHash == "" {
			return errors.New("set an admin password before turning on static password authentication")
		}
		return nil
	case ModeOIDC:
		return c.validateOIDC()
	}
	return errors.New("unknown authentication mode")
}

func (c Config) validateOIDC() error {
	o := c.OIDC
	switch {
	case o.Issuer == "":
		return errors.New("OIDC issuer URL is required")
	case o.ClientID == "":
		return errors.New("OIDC client ID is required")
	case o.AuthURL == "" || o.TokenURL == "" || o.JWKSURL == "":
		return errors.New("OIDC endpoints are missing: use Discover, or fill in the authorization, token and JWKS URLs")
	case o.AllowHS256 && len(o.ClientSecret) < MinHS256Secret:
		return errors.New("HS256 tokens are verified with the client secret, so it must be set and at least 32 characters")
	case o.RoleType == "":
		return errors.New("the role claim type (ROLE_TYPE) is required")
	case splitValues(o.RoleAdmin) == nil:
		return errors.New("an admin role value (ROLE_ADMIN) is required, otherwise nobody could administer the server")
	}
	for _, u := range []string{o.Issuer, o.AuthURL, o.TokenURL, o.JWKSURL, o.UserinfoURL, o.RedirectURL} {
		if u != "" {
			if err := checkURL(u); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- static passwords ----

type cachedLogin struct {
	role    Role
	expires time.Time
}

// LoginStatic matches a password against the shared passwords and returns the
// role it grants. ip is used for the failed-attempt throttle.
func (s *Service) LoginStatic(password, ip string) (Role, error) {
	if s.limit.blocked(ip) {
		return RoleNone, ErrThrottled
	}
	cfg := s.Config()
	if cfg.Mode != ModeStatic {
		return RoleNone, ErrBadPassword
	}
	// Cheap check first: a recently verified password skips bcrypt.
	mac := hmac.New(sha256.New, s.cacheK)
	mac.Write([]byte(password))
	key := hex.EncodeToString(mac.Sum(nil))
	s.cacheMu.Lock()
	if c, ok := s.cache[key]; ok && time.Now().Before(c.expires) {
		s.cacheMu.Unlock()
		return c.role, nil
	}
	s.cacheMu.Unlock()

	role := RoleNone
	if len(password) <= queue.MaxPasswordLen { // bcrypt would reject longer input anyway
		// Check every configured hash so timing does not reveal which one is set.
		for _, c := range []struct {
			hash string
			role Role
		}{{cfg.AdminHash, RoleAdmin}, {cfg.OperatorHash, RoleOperator}, {cfg.ViewerHash, RoleViewer}} {
			if c.hash != "" && bcrypt.CompareHashAndPassword([]byte(c.hash), []byte(password)) == nil && role == RoleNone {
				role = c.role
			}
		}
	}
	if role == RoleNone {
		s.limit.fail(ip)
		return RoleNone, ErrBadPassword
	}
	s.limit.reset(ip)
	s.cacheMu.Lock()
	for k, c := range s.cache {
		if time.Now().After(c.expires) {
			delete(s.cache, k)
		}
	}
	s.cache[key] = cachedLogin{role: role, expires: time.Now().Add(30 * time.Second)}
	s.cacheMu.Unlock()
	return role, nil
}

// NoteFailure counts a failed credential attempt from ip.
func (s *Service) NoteFailure(ip string) { s.limit.fail(ip) }

// Throttled reports whether ip is temporarily blocked.
func (s *Service) Throttled(ip string) bool { return s.limit.blocked(ip) }

// ---- sessions ----

// Session is a stored login.
type Session struct {
	Name    string    `json:"name"`
	Role    Role      `json:"role"`
	CSRF    string    `json:"csrf"`
	Expires time.Time `json:"expires"`
}

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("auth: no randomness: %v", err)) // never continue with weak tokens
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func sessionKey(token string) string {
	h := sha256.Sum256([]byte(token))
	return sessionPrefix + hex.EncodeToString(h[:])
}

// NewSession logs a user in and returns the cookie token. Only a hash of the
// token is stored.
func (s *Service) NewSession(name string, role Role) (string, error) {
	token := randomToken(32)
	sess := Session{Name: name, Role: role, CSRF: randomToken(24), Expires: time.Now().Add(SessionTTL)}
	data, _ := json.Marshal(sess)
	q := s.getQueue()
	s.pruneSessions()
	return token, q.AuthPut(sessionKey(token), data)
}

// Lookup returns the session for a cookie token.
func (s *Service) Lookup(token string) (*Session, bool) {
	if token == "" {
		return nil, false
	}
	b, err := s.getQueue().AuthGet(sessionKey(token))
	if err != nil {
		return nil, false
	}
	var sess Session
	if json.Unmarshal(b, &sess) != nil || time.Now().After(sess.Expires) {
		_ = s.getQueue().AuthDelete(sessionKey(token))
		return nil, false
	}
	return &sess, true
}

// EndSession logs a token out.
func (s *Service) EndSession(token string) {
	if token != "" {
		_ = s.getQueue().AuthDelete(sessionKey(token))
	}
}

func (s *Service) pruneSessions() {
	all, err := s.getQueue().AuthScan(sessionPrefix)
	if err != nil {
		return
	}
	var dead []string
	for k, v := range all {
		var sess Session
		if json.Unmarshal(v, &sess) != nil || time.Now().After(sess.Expires) {
			dead = append(dead, k)
		}
	}
	if len(dead) > 0 {
		_ = s.getQueue().AuthDelete(dead...)
	}
}

func (s *Service) revokeAllLocked(keepToken string) error {
	all, err := s.getQueue().AuthScan(sessionPrefix)
	if err != nil {
		return err
	}
	keep := ""
	if keepToken != "" {
		keep = sessionKey(keepToken)
	}
	var dead []string
	for k := range all {
		if k != keep {
			dead = append(dead, k)
		}
	}
	return s.getQueue().AuthDelete(dead...)
}

// CSRFValid compares a presented token with the session's, in constant time.
func CSRFValid(want, got string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(got)) == 1
}

// ---- login throttle ----

type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) recent(ip string) []time.Time {
	cut := time.Now().Add(-l.window)
	h := l.hits[ip]
	i := 0
	for i < len(h) && h[i].Before(cut) {
		i++
	}
	h = h[i:]
	if len(h) == 0 {
		delete(l.hits, ip)
	} else {
		l.hits[ip] = h
	}
	return h
}

func (l *limiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip)) >= l.max
}

func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 10000 { // bound memory under a spray of addresses
		l.hits = map[string][]time.Time{}
	}
	l.hits[ip] = append(l.recent(ip), time.Now())
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, ip)
}

// PasswordMatches reports whether pw matches a bcrypt hash.
func PasswordMatches(hash, pw string) bool {
	return len(pw) <= queue.MaxPasswordLen && bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}
