package auth

// token_test.go — the bearer path (api.md §2.4): what a token looks like, how it is hashed, and what
// the v1 store answers for the four states a lookup can hit.
//
// The file exists for a specific shipped bug. TokenStoreFromSecretData — the function that turns the
// mounted auth Secret into the store the Authenticator consults — was written in WP6 with no caller:
// main passed an empty NewMemoryTokenStore() to auth.New, so --auth=token authenticated nobody in any
// deploy whatever the Secret held (fixed in 5142de1). The tests below pin the contract the wiring
// depends on: the Secret's admin-token/admin-username/admin-role triple becomes exactly one usable
// record, and an empty admin-token is the documented disabled path rather than an error a pod would
// crash on.

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTokenPrefixIsTheDocumentedConstant(t *testing.T) {
	// api.md §2.4: "Authorization: Bearer cmxweb_…". The prefix is what lets a secret scanner tell a
	// cmxweb token from any other bearer value, so it is a constant and not a default argument.
	if TokenPrefix != "cmxweb_" {
		t.Errorf("TokenPrefix = %q, want %q", TokenPrefix, "cmxweb_")
	}
}

func TestNewTokenShape(t *testing.T) {
	raw, err := NewToken()
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	if !strings.HasPrefix(raw, TokenPrefix) {
		t.Errorf("NewToken() = %q, want the %q prefix", raw, TokenPrefix)
	}
	body := strings.TrimPrefix(raw, TokenPrefix)
	b, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		t.Fatalf("token body %q is not base64url without padding: %v", body, err)
	}
	if len(b) != 32 {
		t.Errorf("token body decodes to %d bytes, want 32 (api.md §2.4: 32 random bytes)", len(b))
	}
}

func TestNewTokenIsUnique(t *testing.T) {
	// 32 bytes from crypto/rand: a repeat inside one process means the generator is not random
	// (a seeded or reused buffer), which makes tokens guessable.
	seen := make(map[string]bool, 64)
	for i := 0; i < 64; i++ {
		raw, err := NewToken()
		if err != nil {
			t.Fatalf("NewToken: %v", err)
		}
		if seen[raw] {
			t.Fatalf("NewToken returned the same value twice in one process: %q", raw)
		}
		seen[raw] = true
	}
}

func TestHashToken(t *testing.T) {
	// Fixed SHA-256 vectors: they pin the construction (SHA-256, hex) rather than just its
	// self-consistency. Switching to base64, to a truncated digest, or to a salted hash all keep
	// HashToken(x) == HashToken(x) true while breaking every token already issued.
	for _, tc := range []struct {
		raw, want string
	}{
		{"", "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
		{"cmxweb_", "f7e1313dfeb61bbf4ef8dbc5e11eed86b7d29b686ff8231c478dc310537f1698"},
		{"cmxweb_test", "b0ad5d681d38ae2ae048a88b10d27dff2cdb082257565445ccc4462b39a29608"},
		{"password", "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8"},
	} {
		got := HashToken(tc.raw)
		if got != tc.want {
			t.Errorf("HashToken(%q) = %s, want %s", tc.raw, got, tc.want)
		}
		if again := HashToken(tc.raw); again != got {
			t.Errorf("HashToken(%q) is not deterministic: %s then %s", tc.raw, got, again)
		}
		if len(got) != 64 {
			t.Errorf("HashToken(%q) = %q, want 64 hex chars", tc.raw, got)
		}
	}
}

func TestHashTokenSeparatesTokens(t *testing.T) {
	// One-way and injective over the token space: two distinct tokens must not collide, or revoking
	// one would revoke the other.
	a, err := NewToken()
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	b, err := NewToken()
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	if HashToken(a) == HashToken(b) {
		t.Errorf("two distinct tokens hash to the same value %s", HashToken(a))
	}
	// A prefix of another token is a different key, not the same one truncated.
	if HashToken("cmxweb_a") == HashToken("cmxweb_ab") {
		t.Error(`HashToken("cmxweb_a") == HashToken("cmxweb_ab")`)
	}
}

func TestTokenRecordSubjectProjection(t *testing.T) {
	exp := time.Now().UTC().Add(time.Hour)
	rec := TokenRecord{ID: "t1", Owner: "ci-bot", Role: RoleMember, ExpiresAt: exp}
	sub := rec.Subject()
	if sub.ID != "ci-bot" || sub.Username != "ci-bot" {
		t.Errorf("Subject from owner %q = ID %q Username %q, want both %q", rec.Owner, sub.ID, sub.Username, rec.Owner)
	}
	if sub.Role != RoleMember {
		t.Errorf("Subject.Role = %q, want %q", sub.Role, RoleMember)
	}
	if sub.Credential != KindToken {
		t.Errorf("Subject.Credential = %q, want %q", sub.Credential, KindToken)
	}
	if !sub.ExpiresAt.Equal(exp) {
		t.Errorf("Subject.ExpiresAt = %v, want %v", sub.ExpiresAt, exp)
	}
	if sub.SessionID != "" {
		t.Errorf("a token subject carries SessionID %q, want empty (tokens have no cookie)", sub.SessionID)
	}
	if !sub.Authenticated() {
		t.Error("a token subject reports Authenticated() false")
	}
}

func TestTokenRecordExpired(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name string
		exp  time.Time
		want bool
	}{
		{"no expiry is never expired", time.Time{}, false},
		{"one second in the future", now.Add(time.Second), false},
		{"one second in the past", now.Add(-time.Second), true},
		{"a year in the past", now.Add(-365 * 24 * time.Hour), true},
	} {
		rec := TokenRecord{ExpiresAt: tc.exp}
		if got := rec.Expired(now); got != tc.want {
			t.Errorf("TokenRecord{ExpiresAt:%v}.Expired(%v) = %v, want %v (%s)", tc.exp, now, got, tc.want, tc.name)
		}
	}
}

func TestMemoryTokenStoreAddRejectsBadRecords(t *testing.T) {
	// Every rejection here is a record that would otherwise authenticate as nobody or as everybody.
	cases := []struct {
		name, raw, wantErr string
		rec                TokenRecord
	}{
		{"empty value", "", "auth: token: empty token value", TokenRecord{Owner: "a", Role: RoleAdmin}},
		{"whitespace value", "   ", "auth: token: empty token value", TokenRecord{Owner: "a", Role: RoleAdmin}},
		{"no owner", "cmxweb_x", "auth: token: record has no owner", TokenRecord{Role: RoleAdmin}},
		{"no role", "cmxweb_x", "auth: token: record has no role", TokenRecord{Owner: "a"}},
		{"unknown role", "cmxweb_x", `auth: unknown role "wizard" (want read-only|member|admin)`, TokenRecord{Owner: "a", Role: Role("wizard")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := NewMemoryTokenStore()
			err := s.Add(tc.raw, tc.rec)
			if err == nil {
				t.Fatalf("Add(%q, %+v) = nil, want %q", tc.raw, tc.rec, tc.wantErr)
			}
			if err.Error() != tc.wantErr {
				t.Errorf("Add error = %q, want %q", err.Error(), tc.wantErr)
			}
			if len(s.Tokens()) != 0 {
				t.Errorf("a rejected Add still stored %d record(s)", len(s.Tokens()))
			}
		})
	}
}

func TestMemoryTokenStoreAddLookupRoundTrip(t *testing.T) {
	s := NewMemoryTokenStore()
	raw := "cmxweb_" + strings.Repeat("a", 43)
	if err := s.Add(raw, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	sub, err := s.Lookup(context.Background(), raw)
	if err != nil {
		t.Fatalf("Lookup(%q): %v", raw, err)
	}
	if sub.Username != "frank" || sub.Role != RoleAdmin || sub.Credential != KindToken {
		t.Errorf("Lookup = %+v, want owner frank / admin / token", sub)
	}

	// The stored form is the hash, never the raw value (api.md §2.4: "stored hashed").
	if strings.Contains(strings.Join(keysOf(s), " "), raw) {
		t.Error("the store keys records by the raw token value, not its hash")
	}
}

func TestMemoryTokenStoreAddTrimsWhitespace(t *testing.T) {
	// A token read from a Secret or a CLI argument usually carries a trailing newline; storing the
	// padded form and looking up the trimmed one (or vice versa) must not be a 401.
	s := NewMemoryTokenStore()
	raw := "cmxweb_" + strings.Repeat("b", 43)
	if err := s.Add(raw+"\n", TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := s.Lookup(context.Background(), raw); err != nil {
		t.Errorf("Lookup(%q) after Add(%q): %v", raw, raw+"\n", err)
	}
}

func TestMemoryTokenStoreAddReplacesOnRotation(t *testing.T) {
	s := NewMemoryTokenStore()
	raw := "cmxweb_" + strings.Repeat("c", 43)
	if err := s.Add(raw, TokenRecord{ID: "t1", Owner: "old", Role: RoleReadOnly}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Add(raw, TokenRecord{ID: "t1", Owner: "new", Role: RoleAdmin}); err != nil {
		t.Fatalf("re-Add (rotation): %v", err)
	}
	sub, err := s.Lookup(context.Background(), raw)
	if err != nil {
		t.Fatalf("Lookup after rotation: %v", err)
	}
	if sub.Username != "new" || sub.Role != RoleAdmin {
		t.Errorf("Lookup after rotation = %+v, want the replacement record (owner new, admin)", sub)
	}
	if n := len(s.Tokens()); n != 1 {
		t.Errorf("rotation stored %d records, want 1 (the hash is the key)", n)
	}
}

func TestMemoryTokenStoreLookupFailuresAreIndistinguishable(t *testing.T) {
	// Lookup's doc comment: "The returned error matches ErrUnauthenticated so the caller's 401 does
	// not depend on which check failed." A response that distinguishes unknown / revoked / expired
	// turns a 401 into an oracle over the token table, so all four paths must surface the identical
	// error value.
	s := NewMemoryTokenStore()
	live := "cmxweb_" + strings.Repeat("d", 43)
	if err := s.Add(live, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	expired := "cmxweb_" + strings.Repeat("e", 43)
	if err := s.Add(expired, TokenRecord{
		ID: "t2", Owner: "frank", Role: RoleAdmin,
		CreatedAt: time.Now().UTC().Add(-48 * time.Hour),
		ExpiresAt: time.Now().UTC().Add(-time.Hour),
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	revoked := "cmxweb_" + strings.Repeat("f", 43)
	if err := s.Add(revoked, TokenRecord{ID: "t3", Owner: "frank", Role: RoleAdmin}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Revoke("t3"); err != nil {
		t.Fatalf("Revoke(t3): %v", err)
	}

	for _, tc := range []struct{ name, token string }{
		{"empty string", ""},
		{"whitespace only", "   "},
		{"unknown token", "cmxweb_" + strings.Repeat("z", 43)},
		{"expired token", expired},
		{"revoked token", revoked},
	} {
		_, err := s.Lookup(context.Background(), tc.token)
		if err == nil {
			t.Fatalf("Lookup(%s) = nil error, want ErrUnauthenticated", tc.name)
		}
		if !errors.Is(err, ErrUnauthenticated) {
			t.Errorf("Lookup(%s) error %v does not match ErrUnauthenticated", tc.name, err)
		}
		if err.Error() != ErrUnauthenticated.Error() {
			t.Errorf("Lookup(%s) error = %q, want the undifferentiated %q", tc.name, err, ErrUnauthenticated)
		}
	}

	// The control: the one valid token still authenticates, so the failures above are about the
	// credential and not about the store being broken.
	if _, err := s.Lookup(context.Background(), live); err != nil {
		t.Errorf("Lookup(live token) = %v, want success", err)
	}
}

func TestMemoryTokenStoreLookupSetsLastUsedAt(t *testing.T) {
	s := NewMemoryTokenStore()
	raw := "cmxweb_" + strings.Repeat("g", 43)
	if err := s.Add(raw, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := s.Tokens()[0].LastUsedAt; !got.IsZero() {
		t.Fatalf("a fresh record already carries LastUsedAt %v", got)
	}
	before := time.Now().UTC()
	if _, err := s.Lookup(context.Background(), raw); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	got := s.Tokens()[0].LastUsedAt
	if got.IsZero() {
		t.Fatal("Lookup did not record LastUsedAt (GET /users/{id}/tokens would report a token as never used)")
	}
	if got.Before(before) || got.After(time.Now().UTC()) {
		t.Errorf("LastUsedAt = %v, want a timestamp between the lookup's start and end", got)
	}
}

func TestMemoryTokenStoreRevoke(t *testing.T) {
	s := NewMemoryTokenStore()
	raw := "cmxweb_" + strings.Repeat("h", 43)
	if err := s.Add(raw, TokenRecord{ID: "t1", Owner: "frank", Role: RoleAdmin}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := s.Revoke("t1"); err != nil {
		t.Fatalf("Revoke(t1): %v", err)
	}
	if recs := s.Tokens(); len(recs) != 1 || !recs[0].Revoked {
		t.Errorf("after Revoke the record is %+v, want one record with Revoked set", recs)
	}
	if _, err := s.Lookup(context.Background(), raw); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Lookup of a revoked token = %v, want ErrUnauthenticated", err)
	}
	if err := s.Revoke("nope"); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("Revoke(unknown id) = %v, want an error naming the id", err)
	}
	// Revoking an already-revoked token is still found by id: v1 keeps the tombstone semantics of
	// the v1.1 store (the record stays, so the DELETE is idempotent).
	if err := s.Revoke("t1"); err != nil {
		t.Errorf("Revoke(t1) twice = %v, want nil", err)
	}
}

func TestMemoryTokenStoreTokensSortedByIDEtc(t *testing.T) {
	s := NewMemoryTokenStore()
	// Go's map order is randomised, so an unsorted Tokens() gives GET /api/v1/users/{id}/tokens a
	// different order on every call — and a pagination/pinning test that passes only sometimes.
	for _, id := range []string{"c-token", "a-token", "d-token", "b-token"} {
		raw := "cmxweb_" + id + strings.Repeat("k", 35-len(id))
		if err := s.Add(raw, TokenRecord{ID: id, Owner: "frank", Role: RoleAdmin}); err != nil {
			t.Fatalf("Add(%s): %v", id, err)
		}
	}
	got := s.Tokens()
	if len(got) != 4 {
		t.Fatalf("Tokens() returned %d records, want 4", len(got))
	}
	for i, want := range []string{"a-token", "b-token", "c-token", "d-token"} {
		if got[i].ID != want {
			t.Fatalf("Tokens() = %v, want ids sorted a,b,c,d (got %s at index %d)", idsOf(got), want, i)
		}
	}
	// The returned slice is a copy: a caller sorting or truncating it must not reach into the store.
	got[0].Owner = "mutated"
	if s.Tokens()[0].Owner == "mutated" {
		t.Error("mutating the slice Tokens() returned changed the stored record")
	}
}

func TestMemoryTokenStoreImplementsTokenStore(t *testing.T) {
	// The v1.1 Postgres store swaps in behind this interface; a signature change here is a breaking
	// change for internal/api, not a refactor inside auth.
	var store TokenStore = NewMemoryTokenStore()
	if _, err := store.Lookup(context.Background(), "cmxweb_nope"); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("TokenStore.Lookup on an empty store = %v, want ErrUnauthenticated", err)
	}
}

// TestTokenStoreFromSecretData is the test for the 5142de1 bug class: the constructor existed, and
// nothing called it, so the Secret's admin-token was never the store the server consulted. The cases
// below pin what the Secret's three keys are documented to produce.
func TestTokenStoreFromSecretData(t *testing.T) {
	tok := "cmxweb_" + strings.Repeat("x", 43)

	cases := []struct {
		name       string
		data       map[string][]byte
		wantOwner  string
		wantRole   Role
		wantErr    string
		wantUsable bool
	}{
		{
			name:       "full triple",
			data:       map[string][]byte{"admin-token": []byte(tok), "admin-username": []byte("ops"), "admin-role": []byte("member")},
			wantOwner:  "ops",
			wantRole:   RoleMember,
			wantUsable: true,
		},
		{
			name:       "admin-role omitted defaults to read-only (F-06)",
			data:       map[string][]byte{"admin-token": []byte(tok), "admin-username": []byte("ops")},
			wantOwner:  "ops",
			wantRole:   RoleReadOnly,
			wantUsable: true,
		},
		{
			name:       "empty admin-username defaults to admin",
			data:       map[string][]byte{"admin-token": []byte(tok)},
			wantOwner:  "admin",
			wantRole:   RoleReadOnly, // no admin-role key: the F-06 least-privilege default
			wantUsable: true,
		},
		{
			name:      "unparseable role is an error, not a silent downgrade",
			data:      map[string][]byte{"admin-token": []byte(tok), "admin-role": []byte("superuser")},
			wantErr:   `auth: unknown role "superuser" (want read-only|member|admin)`,
			wantOwner: "admin",
		},
		{
			name:       "empty admin-token is the disabled bearer path",
			data:       map[string][]byte{"admin-token": []byte(""), "admin-username": []byte("ops")},
			wantUsable: false,
		},
		{
			name:       "whitespace-only admin-token is the disabled path too",
			data:       map[string][]byte{"admin-token": []byte(" \n"), "admin-username": []byte("ops")},
			wantUsable: false,
		},
		{
			name:       "admin-token key absent",
			data:       map[string][]byte{"admin-username": []byte("ops"), "oidc-client-secret": []byte("s")},
			wantUsable: false,
		},
		{
			name:       "empty Secret data",
			data:       map[string][]byte{},
			wantUsable: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, err := TokenStoreFromSecretData(tc.data)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("TokenStoreFromSecretData error = %v, want %q", err, tc.wantErr)
				}
				if store != nil {
					t.Errorf("an error return also produced a store %+v, want nil", store)
				}
				return
			}
			if err != nil {
				t.Fatalf("TokenStoreFromSecretData: %v", err)
			}
			if store == nil {
				t.Fatal("TokenStoreFromSecretData returned nil with a nil error")
			}
			recs := store.Tokens()
			if !tc.wantUsable {
				// deploy/plain-yaml/10-config.yaml: the bearer path is disabled while admin-token is
				// empty, so the app never accepts `Authorization: Bearer ` against a zero-length token.
				if len(recs) != 0 {
					t.Fatalf("empty admin-token produced %d records %v, want an empty store", len(recs), idsOf(recs))
				}
				if _, err := store.Lookup(context.Background(), ""); !errors.Is(err, ErrUnauthenticated) {
					t.Errorf("Lookup(\"\") on the disabled store = %v, want ErrUnauthenticated", err)
				}
				return
			}
			if len(recs) != 1 {
				t.Fatalf("store holds %d records %v, want exactly 1", len(recs), idsOf(recs))
			}
			rec := recs[0]
			if rec.ID != "admin" {
				t.Errorf("record id = %q, want %q", rec.ID, "admin")
			}
			if rec.Owner != tc.wantOwner {
				t.Errorf("record owner = %q, want %q (admin-username)", rec.Owner, tc.wantOwner)
			}
			if rec.Role != tc.wantRole {
				t.Errorf("record role = %q, want %q (admin-role)", rec.Role, tc.wantRole)
			}
			if rec.CreatedAt.IsZero() {
				t.Error("record has no CreatedAt")
			}
			// The whole point of the constructor: the Secret's value authenticates.
			sub, err := store.Lookup(context.Background(), string(tc.data["admin-token"]))
			if err != nil {
				t.Fatalf("Lookup of the Secret's admin-token: %v", err)
			}
			if sub.Username != tc.wantOwner || sub.Role != tc.wantRole {
				t.Errorf("Lookup = %+v, want %s/%s", sub, tc.wantOwner, tc.wantRole)
			}
		})
	}
}

// TestTokenStoreFromSecretDataIsTheStoreTheAuthenticatorUses closes the loop the 5142de1 fix opened:
// a store built from the Secret and handed to New is the store --auth=token consults. An Authenticator
// wired with an empty store (the pre-fix behaviour) fails this with a 401 on a token the Secret holds.
func TestTokenStoreFromSecretDataIsTheStoreTheAuthenticatorUses(t *testing.T) {
	raw := "cmxweb_" + strings.Repeat("q", 43)
	store, err := TokenStoreFromSecretData(map[string][]byte{
		"admin-token":    []byte(raw),
		"admin-username": []byte("ops"),
		"admin-role":     []byte("admin"),
	})
	if err != nil {
		t.Fatalf("TokenStoreFromSecretData: %v", err)
	}
	a, err := New(Config{Auth: "token", AuthMetrics: "none", Tokens: store})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.Tokens != store {
		t.Fatal("New did not keep the TokenStore it was configured with")
	}
	r := newRequest(t, "GET", "/api/v1/version")
	r.Header.Set("Authorization", "Bearer "+raw)
	sub, err := a.Authenticate(GroupApp, r)
	if err != nil {
		t.Fatalf("Authenticate with the Secret's token: %v", err)
	}
	if sub.Username != "ops" || sub.Credential != KindToken {
		t.Errorf("Authenticate = %+v, want ops/token", sub)
	}
}

func TestBearerTokenExtraction(t *testing.T) {
	// RFC 7235 §2.1 makes the scheme case-insensitive and clients get it wrong; a strict "Bearer "
	// compare silently 401s every script that writes "bearer".
	cases := []struct{ header, want string }{
		{"Bearer cmxweb_a", "cmxweb_a"},
		{"bearer cmxweb_a", "cmxweb_a"},
		{"BEARER cmxweb_a", "cmxweb_a"},
		{"BeArEr   cmxweb_a  ", "cmxweb_a"},
		{"  Bearer cmxweb_a", "cmxweb_a"},
		{"Basic cmxweb_a", ""},
		{"Token cmxweb_a", ""},
		{"Bearer", ""},  // no value: not a bearer credential
		{"", ""},        // empty header
		{"   ", ""},     // whitespace only
		{"Bearer ", ""}, // scheme with an empty value
	}
	for _, tc := range cases {
		r := newRequest(t, "GET", "/api/v1/version")
		r.Header.Set("Authorization", tc.header)
		if got := bearerToken(r); got != tc.want {
			t.Errorf("Authorization %q → bearerToken %q, want %q", tc.header, got, tc.want)
		}
	}
	var nilReq *http.Request
	if got := bearerToken(nilReq); got != "" {
		t.Errorf("bearerToken(nil request) = %q, want empty", got)
	}
}

func keysOf(s *MemoryTokenStore) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.byHash))
	for k := range s.byHash {
		out = append(out, k)
	}
	return out
}

func idsOf(recs []TokenRecord) []string {
	out := make([]string, 0, len(recs))
	for _, r := range recs {
		out = append(out, r.ID)
	}
	return out
}
