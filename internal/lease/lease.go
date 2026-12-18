// Package lease is the v1.1 lease issuer — the thing plan.md §5.2 calls "the one part of this
// project that changes what the sandbox architecture can do" and api.md §8 names as the contract
// the reference repo leaves unwritten ("the file is 'backend-written' and stops. **This API is the
// backend**; `internal/lease` owns the schema").
//
// v1 is stateless (plan.md Q6: the lease is *designed* in v1 and *built* in v1.1), so this package
// exists in M2 as its full v1 surface with no database behind it: the schema, the token rules, the
// state machine, and an Issuer whose storage dependency is an interface. M3 fills the bodies and
// wires store.Postgres without changing a signature.
//
// The schema is api.md §8.1 verbatim. Two of its fields are load-bearing in ways a Go struct
// usually smooths away:
//
//   - `token` is returned **exactly once**, by issue and rotate. Every later read answers with the
//     hash, because "a UI that could re-read it in cleartext is a token-export machine". The type
//     therefore carries the cleartext in a field the DTO projection leaves empty unless the handler
//     asks for the one-shot form (see DTO / DTOWithToken).
//   - `sessionUid` binds a lease to the *pod identity*, not the name: a replaced pod orphan its
//     leases instead of leaving a recycled name looking valid. So a lease stores both, and
//     ValidatePod is how the issuer notices the pod underneath it moved.
package lease

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
)

// SchemaVersion is the `v` field of the lease document. api.md §8.1 fixes it at 1 and plan.md
// §5.2 requires the issuer to "pin the authority for `protocol` and `version`" — this constant is
// that pin, and a future v2 is a new constant rather than a renamed field.
const SchemaVersion = 1

// DefaultPort is the WS-PTY listen port (`cmuxd-remote serve -listen` defaults to 127.0.0.1:7777,
// plan.md §5.2). It is part of the document so the file is self-describing: the command in api.md
// §8.1 is run "with no arguments saying which port or token to use".
const DefaultPort = 7777

// TokenBytes is the token's entropy: api.md §8.1's "token is 24 bytes base64url".
const TokenBytes = 24

// PathInPod is where the document lands — api.md §8.2's "the only durable, app-writable path by
// construction (§4.2)", written over the same pods/exec bridge the terminal uses.
const PathInPod = "~/.cmux/lease.json"

// DefaultTTL and MaxTTL are api.md §8.2's TTL semantics: "default `12h`, max `7d`, no auto-renewal
// in v1.1 — renewal is a new issue."
const (
	DefaultTTL = 12 * time.Hour
	MaxTTL     = 7 * 24 * time.Hour
)

// DefaultRotationGrace is `--lease-rotation-grace`: on rotation the previous token stays valid
// until rotation+grace "so a session mid-`serve` picks up the rotated file without a hard 401
// window" (api.md §8.2). OQ-8's answer is a fixed default in v1.1, so this is a constant the
// Issuer's Config can override but that no per-lease field varies.
const DefaultRotationGrace = 15 * time.Minute

// State is the lease state machine. api.md §8.1's example shows "active"; §8.2 adds "revoked";
// "Expiry sets `state: \"expired\"`"; and the sessionUid rule orphans a lease whose pod was
// replaced. All four are here because a lease that can only be active is a lease that cannot
// explain itself.
type State string

const (
	// StateActive — issued, unexpired, and the pod it was issued for still exists.
	StateActive State = "active"
	// StateRevoked — explicitly revoked (or superseded by a rotation past its grace).
	StateRevoked State = "revoked"
	// StateExpired — past expiresAt. Set by the expiry sweep, not inferred at read time, so the
	// audit trail records when the system noticed.
	StateExpired State = "expired"
	// StateOrphaned — the pod behind sessionUid is gone. api.md §8.1: "on replacement the UID
	// changes and the lease goes `orphaned`".
	StateOrphaned State = "orphaned"
)

// Valid reports whether s is one of the four documented states. An issuer that accepted an
// arbitrary string would let a typo in M3 ("revokd") become a permanent, unqueryable row.
func (s State) Valid() bool {
	switch s {
	case StateActive, StateRevoked, StateExpired, StateOrphaned:
		return true
	default:
		return false
	}
}

// Lease is one issued lease — the document api.md §8.1 defines and the JSON that is written into
// the pod at PathInPod. The field set is the spec's, and the json tags are the file format:
// `cmuxd-remote` reads this file, so a renamed tag is a protocol break, not a refactor.
type Lease struct {
	// V is the schema version; always SchemaVersion for documents this package writes.
	V int `json:"v"`
	// ID is the leaseId (`lease_8f31c2d4` in the spec's example) — the handle revoke and rotate
	// address, /api/v1/leases/{leaseId}:revoke.
	ID string `json:"leaseId"`
	// SessionID is the pod name the lease was issued for.
	SessionID string `json:"sessionId"`
	// SessionUID is the pod UID at issue time — the identity half of api.md §8.1's binding rule.
	SessionUID string `json:"sessionUid"`

	// Token is the cleartext: 24 bytes base64url. It is populated only in memory and only in the
	// issue/rotate response (see DTOWithToken); every other projection omits it.
	Token string `json:"token,omitempty"`
	// TokenHash is the sha256 of the token in api.md §8.1's `sha256:<hex>` form — "the DB stores
	// the hash", so the server can audit token use without holding a database of live tokens.
	TokenHash string `json:"tokenHash"`
	// TokenFingerprint is the bare hex of the same digest: api.md §12.3's redacted projection, the
	// form that is safe to put in an error body or a log line.
	TokenFingerprint string `json:"tokenFingerprint,omitempty"`
	// Port is the WS-PTY port (DefaultPort), part of the document so the file self-describes.
	Port int `json:"port"`

	// IssuedAt and ExpiresAt are the TTL window. api.md §8.1's example has them 12h apart, which is
	// DefaultTTL.
	IssuedAt  time.Time `json:"issuedAt"`
	ExpiresAt time.Time `json:"expiresAt"`

	// PreviousTokenHash and PreviousExpiresAt carry the rotated-from token while its grace window is
	// open (api.md §8.2), so a session holding the older file still authenticates.
	PreviousTokenHash string    `json:"previousTokenHash,omitempty"`
	PreviousExpiresAt time.Time `json:"previousExpiresAt,omitempty"`

	// State is the current state.
	State State `json:"state"`
}

// NewToken returns a fresh cleartext token: TokenBytes of crypto/rand, base64url without padding,
// which is the exact encoding api.md §8.1 specifies.
func NewToken() (string, error) {
	buf := make([]byte, TokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("lease: token entropy: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// TokenHashOf returns the `sha256:<hex>` form api.md §8.1 stores for a cleartext token.
func TokenHashOf(token string) string {
	return "sha256:" + TokenFingerprintOf(token)
}

// TokenFingerprintOf returns the bare hex digest — the fingerprint half of §12.3's projection, and
// the same function internal/kube.Fingerprint applies to secret bytes.
func TokenFingerprintOf(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// New builds a lease for a pod, generating the token. ttl of 0 means DefaultTTL; a ttl above MaxTTL
// is an error rather than a clamp, because a caller asking for 30 days did not read §8.2 and
// silently shortening it hides that.
func New(sessionID, sessionUID string, ttl time.Duration) (Lease, error) {
	return newWithToken(sessionID, sessionUID, ttl, "")
}

// NewWithToken is New with a caller-supplied token — the seam that lets a test pin the token (and
// therefore the hash and the document bytes) instead of generating entropy.
func NewWithToken(sessionID, sessionUID, token string) (Lease, error) {
	return newWithToken(sessionID, sessionUID, 0, token)
}

func newWithToken(sessionID, sessionUID string, ttl time.Duration, token string) (Lease, error) {
	if sessionID == "" {
		return Lease{}, fmt.Errorf("lease: issue for an empty session id")
	}
	if sessionUID == "" {
		return Lease{}, fmt.Errorf("lease: issue for session %s without a pod uid: %w", sessionID, ErrNoPodUID)
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > MaxTTL {
		return Lease{}, fmt.Errorf("lease: ttl %s above the %s maximum: %w", ttl, MaxTTL, ErrTTLTooLong)
	}
	if token == "" {
		var err error
		token, err = NewToken()
		if err != nil {
			return Lease{}, err
		}
	}
	now := time.Now().UTC()
	return Lease{
		V:                SchemaVersion,
		ID:               NewID(),
		SessionID:        sessionID,
		SessionUID:       sessionUID,
		Token:            token,
		TokenHash:        TokenHashOf(token),
		TokenFingerprint: TokenFingerprintOf(token),
		Port:             DefaultPort,
		IssuedAt:         now,
		ExpiresAt:        now.Add(ttl),
		State:            StateActive,
	}, nil
}

// NewID returns a lease id in the spec's shape (`lease_8f31c2d4`): the prefix plus 8 hex chars of
// entropy. 8 hex is what api.md §8.1's example carries; the id is a handle, not a capability — the
// token is the capability — so it does not need token-strength entropy.
func NewID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is a broken platform, not a condition to branch on forever; the
		// alternative is a signature that returns an error for a value the spec renders as a string.
		return fmt.Sprintf("lease_%08x", time.Now().UnixNano())
	}
	return fmt.Sprintf("lease_%s", hex.EncodeToString(b[:]))
}

// Expired reports whether the lease is past its TTL at now.
func (l Lease) Expired(now time.Time) bool { return !now.Before(l.ExpiresAt) }

// ActiveAt reports whether the lease authenticates a connection at now — active *and* unexpired.
// api.md §8.2: "the WS-PTY handshake re-validates server-side, so a dead token fails the connect,
// never the handshake parse", which is the behaviour this predicate drives.
func (l Lease) ActiveAt(now time.Time) bool {
	return l.State == StateActive && !l.Expired(now)
}

// PreviousActiveAt reports whether the rotated-from token is still inside its grace window
// (api.md §8.2's "the previous token stays valid until `previousExpiresAt`").
func (l Lease) PreviousActiveAt(now time.Time) bool {
	if l.PreviousTokenHash == "" || l.PreviousExpiresAt.IsZero() {
		return false
	}
	return now.Before(l.PreviousExpiresAt)
}

// ValidatePod is the pod-identity half of §8.1's binding rule: given the UID the pod has now, it
// returns the state the lease should take. A matching UID leaves the state alone; a different one
// orphans the lease, which is what stops "a recycled UID look[ing] valid".
func (l Lease) ValidatePod(currentUID string) State {
	switch {
	case currentUID == "" || currentUID != l.SessionUID:
		return StateOrphaned
	case l.State != StateActive:
		return l.State
	case l.Expired(time.Now().UTC()):
		return StateExpired
	default:
		return StateActive
	}
}

// DTO returns the wire projection of the lease with the cleartext token omitted — the shape
// GET /api/v1/sessions/{id}/leases returns ("list; `token` as hash + fingerprint").
func (l Lease) DTO() dto.Lease { return l.baseDTO() }

// DTOWithToken is the one-shot projection issue and rotate return: identical, plus the cleartext,
// which api.md §8.2 says appears "exactly once".
func (l Lease) DTOWithToken() dto.Lease {
	d := l.baseDTO()
	token := l.Token
	d.Token = &token
	return d
}

// baseDTO is the shared projection. Timestamps go through time.RFC3339 because dto.Timestamp is
// documented as "RFC 3339, UTC" and a lease that serialises as 2026-12-17T09:00:00.123456789Z
// would make two endpoints describe the same instant differently.
func (l Lease) baseDTO() dto.Lease {
	fingerprint := l.TokenFingerprint
	d := dto.Lease{
		V:                int64(l.V),
		LeaseID:          l.ID,
		SessionID:        l.SessionID,
		SessionUID:       l.SessionUID,
		TokenHash:        l.TokenHash,
		TokenFingerprint: &fingerprint,
		Port:             int64(l.Port),
		IssuedAt:         l.IssuedAt.UTC().Format(time.RFC3339),
		ExpiresAt:        l.ExpiresAt.UTC().Format(time.RFC3339),
		State:            string(l.State),
	}
	if l.PreviousTokenHash != "" {
		prev := l.PreviousTokenHash
		d.PreviousTokenHash = &prev
	}
	if !l.PreviousExpiresAt.IsZero() {
		d.PreviousExpiresAt = l.PreviousExpiresAt.UTC().Format(time.RFC3339)
	}
	return d
}

// MarshalFile renders the document written into the pod at PathInPod. It is the full document —
// including the cleartext token, since the whole point of the file is that `cmuxd-remote` verifies
// locally — and it is byte-stable for a given lease, so a re-write of an unchanged file is a no-op.
func (l Lease) MarshalFile() ([]byte, error) {
	if l.Token == "" {
		return nil, fmt.Errorf("lease %s: no cleartext token to write: %w", l.ID, ErrNoToken)
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("lease %s: marshal document: %w", l.ID, err)
	}
	return append(b, '\n'), nil
}

// ErrNoPodUID is the "issued for a pod we have no UID for" error. It is a distinct error because
// the caller's fix is specific: read the pod (or wait for the informer to sync) before issuing.
var ErrNoPodUID = sentinel("lease: issued without a session uid")

// ErrTTLTooLong reports a ttl above MaxTTL (api.md §8.2's 7d cap).
var ErrTTLTooLong = sentinel("lease: ttl above the maximum")

// ErrNoToken reports a lease with no cleartext to write — a lease loaded from storage, where the
// hash is all that survives, which is exactly the point of §8.1's hashing rule.
var ErrNoToken = sentinel("lease: no cleartext token")

// sentinel is a comparable error value, so errors.Is works without exporting a type per sentinel.
type sentinel string

func (e sentinel) Error() string { return string(e) }
