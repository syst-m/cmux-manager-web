package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

// LocalConfig configures the local-credentials path — api.md §2.3's "always-working floor: freeidp
// down, wrong CA bundle, mid-/register, login still works".
type LocalConfig struct {
	// SecretName names the Kubernetes Secret the credentials come from. The merged manifest ships
	// cmux-manager-web-auth with admin-username / admin-password / oidc-client-secret / admin-token
	// (deploy/plain-yaml/10-config.yaml), and architecture.md §3 names the same Secret. api.md §2.3
	// called it cmux-manager-web-credentials and marked the name assumed until WP64 closed FOLLOW-UPS
	// F8 — the manifest is the deployed artefact, so its name is the default and the doc took it.
	SecretName string

	// Users is the resolved user list. main.go fills it from the mounted Secret (LoadSecretData) or
	// from a file; v1.1 replaces the source with internal/store's merged users table behind the same
	// shape (api.md §2.3: "The two sources merge into one users table from v1.1").
	Users []LocalUser

	// MaxAttempts / AttemptWindow implement api.md §14's rule that failed local logins are
	// rate-limited per (username, IP). v1 keeps the counters in memory; the store-backed variant
	// reuses the same fields.
	MaxAttempts   int
	AttemptWindow time.Duration
}

// DefaultLocalConfig is the manifest's Secret name with a 5-per-15m failure budget.
func DefaultLocalConfig() LocalConfig {
	return LocalConfig{
		SecretName:    "cmux-manager-web-auth",
		MaxAttempts:   5,
		AttemptWindow: 15 * time.Minute,
	}
}

// LocalUser is one local account: a bcrypt hash, a role, and the display fields the SPA lists.
type LocalUser struct {
	Username     string `yaml:"username" json:"username"`
	DisplayName  string `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Email        string `yaml:"email,omitempty" json:"email,omitempty"`
	Role         Role   `yaml:"role" json:"role"`
	PasswordHash string `yaml:"password_hash,omitempty" json:"password_hash,omitempty"`
}

// LocalUsers is the local credential source — as of M8 (WP99, C1): the bcrypt index plus the
// failed-attempt counters that implement the per-(username, IP) budget. It stops being the user
// *read* path this milestone: handleUsers moves to store.Users(), and buildDeps seeds that table
// from the same Secret data LocalConfig already holds. The forecast on the Users field below —
// "v1.1 replaces the source with internal/store's merged users table behind the same shape" — is
// now a statement of fact for the read path; what stays here is the part a users table cannot do
// for itself: the bcrypt check.
//
// The bcrypt check is real (this is not a stub — a wrong hash comparison is the bug class that
// survives into production), and the store is safe for concurrent requests because the mux serves
// logins concurrently.
type LocalUsers struct {
	cfg    LocalConfig
	mu     sync.RWMutex
	byUser map[string]LocalUser
	// attempts maps "username|ip" to the timestamps of recent failures.
	attempts map[string][]time.Time
}

// NewLocalUsers indexes cfg.Users by username. Users with no password hash are skipped rather than
// turning into an account that accepts any password.
func NewLocalUsers(cfg LocalConfig) *LocalUsers {
	l := &LocalUsers{
		cfg:      cfg,
		byUser:   make(map[string]LocalUser, len(cfg.Users)),
		attempts: map[string][]time.Time{},
	}
	for _, u := range cfg.Users {
		if u.Username == "" || u.PasswordHash == "" {
			continue
		}
		l.byUser[strings.ToLower(u.Username)] = u
	}
	return l
}

// Config returns the configuration the source was built from.
func (l *LocalUsers) Config() LocalConfig { return l.cfg }

// Users returns the users sorted by username (a stable order for GET /api/v1/users).
func (l *LocalUsers) Users() []LocalUser {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]LocalUser, 0, len(l.byUser))
	for _, u := range l.byUser {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	return out
}

// Get looks one user up by username (case-insensitive: the manifest's `admin` and a login of `Admin`
// are the same account).
func (l *LocalUsers) Get(username string) (LocalUser, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	u, ok := l.byUser[strings.ToLower(strings.TrimSpace(username))]
	return u, ok
}

// SetUsers replaces the user list at runtime — the Secret-reload path, and how v1.1's store-backed
// list will be installed without changing call sites.
func (l *LocalUsers) SetUsers(users []LocalUser) error {
	next := make(map[string]LocalUser, len(users))
	for _, u := range users {
		if u.Username == "" {
			return fmt.Errorf("auth: local: user with empty username")
		}
		if u.Role == "" {
			return fmt.Errorf("auth: local: user %q has no role", u.Username)
		}
		if _, err := ParseRole(string(u.Role)); err != nil {
			return err
		}
		if u.PasswordHash == "" {
			continue
		}
		next[strings.ToLower(u.Username)] = u
	}
	l.mu.Lock()
	l.byUser = next
	l.mu.Unlock()
	return nil
}

// LoadSecretData parses a mounted auth Secret's data map into the user list and returns the
// rebuilt source.
//
// Two shapes are accepted, because the repo contains both: the manifest's flat pair
// (admin-username + admin-password, optional admin-role) and a `users.yaml` / `users.json` key
// holding the full list (the shape api.md §9.2's multi-user table implies). Keys the caller needs
// elsewhere — oidc-client-secret, admin-token — are ignored here and read by OIDCConfig and
// TokenStoreFromSecretData.
func LoadSecretData(data map[string][]byte) ([]LocalUser, error) {
	if len(data) == 0 {
		return nil, errors.New("auth: local: empty Secret data")
	}
	if raw, ok := data["users.yaml"]; ok {
		var users []LocalUser
		if err := yaml.Unmarshal(raw, &users); err != nil {
			return nil, fmt.Errorf("auth: local: parse users.yaml: %w", err)
		}
		return users, nil
	}
	if raw, ok := data["users.json"]; ok {
		var users []LocalUser
		if err := json.Unmarshal(raw, &users); err != nil {
			return nil, fmt.Errorf("auth: local: parse users.json: %w", err)
		}
		return users, nil
	}
	username := string(data["admin-username"])
	password := string(data["admin-password"])
	if username == "" || password == "" {
		return nil, fmt.Errorf("auth: local: Secret has no users.yaml/users.json and no "+
			"admin-username+admin-password pair (secret %s)", DefaultLocalConfig().SecretName)
	}
	// F-06: least privilege is the default — an unset admin-role means read-only, and the manifests
	// set `admin-role: admin` explicitly. (Same default the flat-pair path of the auth Secret gets
	// on the token side in token.go's TokenStoreFromSecretData.)
	role := RoleReadOnly
	if r := string(data["admin-role"]); r != "" {
		parsed, err := ParseRole(r)
		if err != nil {
			return nil, err
		}
		role = parsed
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("auth: local: hash admin password: %w", err)
	}
	return []LocalUser{{Username: username, Role: role, PasswordHash: string(hash)}}, nil
}

// LoadSecret builds a LocalUsers from a mounted Secret's data map.
func LoadSecret(data map[string][]byte) (*LocalUsers, error) {
	users, err := LoadSecretData(data)
	if err != nil {
		return nil, err
	}
	cfg := DefaultLocalConfig()
	cfg.Users = users
	return NewLocalUsers(cfg), nil
}

// Authenticate verifies a username/password pair (the body of POST /api/v1/login/local, api.md
// §2.3) and returns the subject the session will carry.
//
// A wrong password and an unknown username return the same error, so the endpoint does not become a
// user-enumeration oracle; the failure is recorded for the rate limiter either way.
func (l *LocalUsers) Authenticate(username, password string) (Subject, error) {
	key := strings.ToLower(strings.TrimSpace(username))
	l.mu.RLock()
	user, ok := l.byUser[key]
	l.mu.RUnlock()
	if !ok {
		return Subject{}, ErrUnauthenticated
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return Subject{}, ErrUnauthenticated
	}
	return Subject{
		ID:          user.Username,
		Username:    user.Username,
		DisplayName: user.DisplayName,
		Email:       user.Email,
		Role:        user.Role,
		Credential:  KindLocal,
	}, nil
}

// HashPassword is the bcrypt helper for provisioning (the Makefile's render step and the operator
// runbook in deployment.md §11.3 both need to produce a hash, and M3's token/user endpoints reuse it).
func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// CheckPassword is the exported comparison so internal/store (v1.1) and the login handler share one
// implementation of "is this the right password".
func CheckPassword(hash, password string) error {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
}

// AllowAttempt applies api.md §14's per-(username, IP) budget for failed logins: at most
// MaxAttempts failures inside AttemptWindow before the endpoint refuses further tries. A successful
// login clears the counter for that pair.
func (l *LocalUsers) AllowAttempt(username, ip string) bool {
	if l.cfg.MaxAttempts <= 0 {
		return true
	}
	key := strings.ToLower(username) + "|" + ip
	now := time.Now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.attempts[key][:0]
	for _, t := range l.attempts[key] {
		if now.Sub(t) <= l.cfg.AttemptWindow {
			kept = append(kept, t)
		}
	}
	l.attempts[key] = kept
	return len(kept) < l.cfg.MaxAttempts
}

// RecordFailure notes a failed attempt for the rate limiter.
//
// It also evicts globally: the attempts map is keyed "username|ip", so a caller rotating both —
// one IP per attempt, or a spoofed X-Forwarded-For before the F-03 fix — grew it without bound.
// Every recorded key is swept against the window and empty entries deleted, which bounds the map
// to the pairs with at least one live failure: memory that tracks the attack surface instead of
// the attacker's vocabulary.
func (l *LocalUsers) RecordFailure(username, ip string) {
	if l.cfg.MaxAttempts <= 0 {
		return
	}
	key := strings.ToLower(username) + "|" + ip
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now().UTC()
	for k, times := range l.attempts {
		kept := times[:0]
		for _, t := range times {
			if now.Sub(t) <= l.cfg.AttemptWindow {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(l.attempts, k)
		} else {
			l.attempts[k] = kept
		}
	}
	l.attempts[key] = append(l.attempts[key], now)
}

// RetryAfter returns how long the per-(username, IP) budget stays full: the time until the oldest
// live failure leaves the AttemptWindow, at which point the budget drops below MaxAttempts and the
// next attempt is allowed. Zero when no failure is live for the pair (then AllowAttempt would have
// returned true and the 429 branch never asked). This is the number api.md §14 and the spec's 429
// row promise through the Retry-After header — WP40: the header was declared in both documents and
// sent by no Go, and a 429 that cannot answer "when may I retry?" re-promises it per request.
func (l *LocalUsers) RetryAfter(username, ip string) time.Duration {
	if l.cfg.AttemptWindow <= 0 {
		return 0
	}
	key := strings.ToLower(username) + "|" + ip
	l.mu.RLock()
	defer l.mu.RUnlock()
	now := time.Now().UTC()
	var oldest time.Time
	for _, t := range l.attempts[key] {
		if now.Sub(t) > l.cfg.AttemptWindow {
			continue
		}
		if oldest.IsZero() || t.Before(oldest) {
			oldest = t
		}
	}
	if oldest.IsZero() {
		return 0
	}
	if wait := l.cfg.AttemptWindow - now.Sub(oldest); wait > 0 {
		return wait
	}
	return 0
}

// ClearFailures resets the counter after a successful login.
func (l *LocalUsers) ClearFailures(username, ip string) {
	l.mu.Lock()
	delete(l.attempts, strings.ToLower(username)+"|"+ip)
	l.mu.Unlock()
}
