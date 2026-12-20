package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// TokenPrefix is api.md §2.4's token shape: "Authorization: Bearer cmxweb_…". The prefix is what
// lets a secret scanner tell a cmxweb token from any other bearer value, so it is a constant.
const TokenPrefix = "cmxweb_"

// TokenRecord is one API token's stored record. The raw value is never stored — only its SHA-256
// (api.md §2.4: "32 random bytes, stored hashed") — so a leaked table dump does not grant access.
type TokenRecord struct {
	ID          string    `yaml:"id" json:"id"`
	Owner       string    `yaml:"owner" json:"owner"`
	Role        Role      `yaml:"role" json:"role"`
	CreatedAt   time.Time `yaml:"created_at" json:"created_at"`
	ExpiresAt   time.Time `yaml:"expires_at,omitempty" json:"expires_at,omitempty"`
	Revoked     bool      `yaml:"revoked,omitempty" json:"revoked,omitempty"`
	LastUsedAt  time.Time `yaml:"last_used_at,omitempty" json:"last_used_at,omitempty"`
	Description string    `yaml:"description,omitempty" json:"description,omitempty"`
}

// Subject projects the record onto the request subject: the owner and role come from the token, and
// the credential kind is what distinguishes it from a cookie session (api.md §2.4).
func (t TokenRecord) Subject() Subject {
	return Subject{
		ID:         t.Owner,
		Username:   t.Owner,
		Role:       t.Role,
		Credential: KindToken,
		ExpiresAt:  t.ExpiresAt,
	}
}

// Expired reports whether the record's optional expiry has passed.
func (t TokenRecord) Expired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && now.After(t.ExpiresAt)
}

// TokenStore is the token lookup surface. internal/api and internal/auth depend on the interface;
// v1 ships the in-memory implementation below and v1.1 swaps in internal/store's Postgres-backed
// one without touching a call site (plan.md's v1/v1.1 cut: tokens are a v1.1 table, but the bearer
// path itself is v1).
type TokenStore interface {
	// Lookup resolves a raw token to its subject, or returns an error matching ErrUnauthenticated.
	Lookup(ctx context.Context, rawToken string) (Subject, error)
}

// NewToken mints a raw token value: the prefix plus 32 random bytes, base64url without padding
// (api.md §2.4's "32 random bytes"). The value is returned once — the caller stores the hash and
// shows the value to the user, which is why creation is a command and not a field update.
func NewToken() (raw string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return TokenPrefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// HashToken is the storage form: SHA-256 of the raw value, hex. A token is a high-entropy secret, so
// a plain hash is the right construction — bcrypt's work factor buys nothing over a random 256-bit
// input and would make every authenticated request expensive.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", sum[:])
}

// bearerToken extracts the credential from an Authorization header, accepting the scheme
// case-insensitively (RFC 7235 §2.1 makes the scheme case-insensitive and clients get it wrong).
func bearerToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return ""
	}
	scheme, value, found := strings.Cut(h, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(value)
}

// MemoryTokenStore is the v1 TokenStore: an in-process table of token records.
//
// It exists so the bearer path is real in v1 while the tokens *table* stays a v1.1 concern
// (plan.md: v1 is stateless). The manifest's optional `admin-token` key populates it (see
// TokenStoreFromSecretData); a deploy with that key empty has no bearer access at all, which is the
// documented behaviour in deploy/plain-yaml/10-config.yaml ("the bearer path is disabled while it is
// empty, so the app never accepts `Authorization: Bearer ` against a zero-length token").
type MemoryTokenStore struct {
	mu     sync.RWMutex
	byHash map[string]TokenRecord
}

// NewMemoryTokenStore returns an empty store.
func NewMemoryTokenStore() *MemoryTokenStore {
	return &MemoryTokenStore{byHash: map[string]TokenRecord{}}
}

// Add registers a raw token value with its record. Re-adding the same value replaces the record, so
// rotation can be expressed as an Add.
func (s *MemoryTokenStore) Add(raw string, rec TokenRecord) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("auth: token: empty token value")
	}
	if rec.Owner == "" {
		return errors.New("auth: token: record has no owner")
	}
	if rec.Role == "" {
		return errors.New("auth: token: record has no role")
	}
	if _, err := ParseRole(string(rec.Role)); err != nil {
		return err
	}
	s.mu.Lock()
	s.byHash[HashToken(raw)] = rec
	s.mu.Unlock()
	return nil
}

// TokenStoreFromSecretData builds a store from a mounted auth Secret's data, using the optional
// `admin-token` key (with `admin-username` as the owner and `admin-role` as the role). An empty
// admin-token yields an empty store — the disabled bearer path, not an error.
//
// An unset admin-role means read-only, not admin (the audit's F-06, CWE-1183): least privilege is
// the default and minting an admin token is the act that has to be written down. The shipped
// manifests carry `admin-role: admin` explicitly so the live deploy keeps its behaviour.
func TokenStoreFromSecretData(data map[string][]byte) (*MemoryTokenStore, error) {
	store := NewMemoryTokenStore()
	raw := strings.TrimSpace(string(data["admin-token"]))
	if raw == "" {
		return store, nil
	}
	owner := strings.TrimSpace(string(data["admin-username"]))
	if owner == "" {
		owner = "admin"
	}
	role := RoleReadOnly
	if r := strings.TrimSpace(string(data["admin-role"])); r != "" {
		parsed, err := ParseRole(r)
		if err != nil {
			return nil, err
		}
		role = parsed
	}
	if err := store.Add(raw, TokenRecord{
		ID:        "admin",
		Owner:     owner,
		Role:      role,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		return nil, err
	}
	return store, nil
}

// Lookup resolves a raw token, rejecting revoked and expired records. The returned error matches
// ErrUnauthenticated so the caller's 401 does not depend on which check failed.
func (s *MemoryTokenStore) Lookup(_ context.Context, rawToken string) (Subject, error) {
	raw := strings.TrimSpace(rawToken)
	if raw == "" {
		return Subject{}, ErrUnauthenticated
	}
	s.mu.RLock()
	rec, ok := s.byHash[HashToken(raw)]
	s.mu.RUnlock()
	if !ok || rec.Revoked {
		return Subject{}, ErrUnauthenticated
	}
	now := time.Now().UTC()
	if rec.Expired(now) {
		return Subject{}, ErrUnauthenticated
	}
	s.mu.Lock()
	if cur, ok := s.byHash[HashToken(raw)]; ok && cur.LastUsedAt.Before(now) {
		cur.LastUsedAt = now
		s.byHash[HashToken(raw)] = cur
	}
	s.mu.Unlock()
	return rec.Subject(), nil
}

// Revoke marks a token revoked (DELETE /api/v1/users/{id}/tokens/{tokenId}, api.md §9.2). v1's
// in-memory store deletes the record; the v1.1 store sets a tombstone so history survives.
func (s *MemoryTokenStore) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, rec := range s.byHash {
		if rec.ID == id {
			rec.Revoked = true
			s.byHash[h] = rec
			return nil
		}
	}
	return fmt.Errorf("auth: token: no token with id %q", id)
}

// Tokens returns the stored records sorted by id, for GET /api/v1/users/{id}/tokens.
func (s *MemoryTokenStore) Tokens() []TokenRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TokenRecord, 0, len(s.byHash))
	for _, rec := range s.byHash {
		out = append(out, rec)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].ID < out[j-1].ID; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Compile-time proof that the v1 store satisfies the interface M3 will implement against Postgres.
var _ TokenStore = (*MemoryTokenStore)(nil)
