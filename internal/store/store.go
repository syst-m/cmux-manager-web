// Package store is the persistence seam architecture.md §3 draws as
// "internal/store/  Postgres (cnpg) — audit log, config history, leases  (v1.1+)".
//
// plan.md Q6 puts the database in v1.1 and leaves v1 stateless ("v1 is read-mostly and DB-free; the
// DB waits for v1.1"), and the contract is explicit about what that means for this package:
// "Declare both packages with their v1 surface and no Postgres dependency; a `store` that opens a
// connection in v1 contradicts plan.md." So the v1 surface is the three repository interfaces plus an
// in-memory implementation, and **no driver in go.mod** — not pgx, not lib/pq. Open answers a
// postgres DSN with ErrUnsupportedDriver rather than pretending to connect.
//
// The three repositories are the three things api.md §2.1 says v1 does not read live from
// Kubernetes ("everything except audit, config history, and leases is read live from the cluster"):
//
//   - Leases()        — lease.Repository, implemented here and consumed by internal/lease.Issuer.
//   - Audit()         — the audit log api.md §10 specifies; the record type is logx.AuditEvent, which
//     is documented as "the same struct" the v1.1 Postgres writer takes, so a call site does not
//     change when the sink is added.
//   - ConfigHistory() — the revision/diff surface behind api.md §4.11's history and diff endpoints.
//
// Users and API tokens are deliberately absent: v1 keeps them in internal/auth (auth.LocalUsers,
// auth.MemoryTokenStore), and moving them here is v1.1's migration, not a v1 signature to freeze now.
package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
)

// Driver names a backend. The set is closed on purpose: a driver string that parses but has no
// implementation is a config typo that survives to a CrashLoopBackOff, and this is the check that
// catches it before the first query.
type Driver string

const (
	// DriverMemory is v1's implementation: the in-process repositories in memory.go.
	DriverMemory Driver = "memory"
	// DriverPostgres is v1.1's (cnpg, deployment.md §6.3). Declared now so main.go can carry the
	// config key forward and Open can name the gap instead of hiding it.
	DriverPostgres Driver = "postgres"
)

// Config is the `db:` block of config.yaml (deployment.md §6.3). It exists in v1's config surface so
// the v1.1 driver has a documented home; with DriverMemory every field but Driver is inert.
type Config struct {
	// Driver selects the implementation. Empty means DriverMemory in v1.
	Driver Driver
	// URL is the Postgres DSN (secret-referenced in the manifest). Required for DriverPostgres,
	// ignored for DriverMemory.
	URL string
	// PoolSize is the connection pool size; 0 means the driver's default.
	PoolSize int
	// MigrationsDir is where the v1.1 schema lives, so the app can run migrations at startup the way
	// the manifest's initContainer pattern implies.
	MigrationsDir string
	// Now is the clock the in-memory repositories stamp records with — the same seam internal/lease
	// uses, so a test can pin a timestamp instead of sleeping.
	Now func() time.Time
	// Logger receives store-level lines; nil means the package default.
	Logger *slog.Logger
}

// DefaultConfig is what a deploy with no `db:` block runs on in v1: the in-memory store.
func DefaultConfig() Config {
	return Config{
		Driver: DriverMemory,
		Now:    func() time.Time { return time.Now().UTC() },
	}
}

// Normalize fills the unset fields from DefaultConfig.
func (c Config) Normalize() Config {
	d := DefaultConfig()
	if c.Driver == "" {
		c.Driver = d.Driver
	}
	if c.Now == nil {
		c.Now = d.Now
	}
	if c.Logger == nil {
		c.Logger = logx.Named(nil, logx.LoggerAPI)
	}
	return c
}

// Validate reports whether the config describes a store this build can open.
func (c Config) Validate() error {
	switch c.Driver {
	case DriverMemory:
		return nil
	case DriverPostgres:
		if c.URL == "" {
			return fmt.Errorf("store: %s requires a url: %w", DriverPostgres, ErrInvalidConfig)
		}
		return ErrUnsupportedDriver
	default:
		return fmt.Errorf("store: unknown driver %q: %w", c.Driver, ErrInvalidConfig)
	}
}

// Store is the v1 surface: the three repositories behind one object, plus the two lifecycle methods
// every datastore has whether or not it needs them.
//
// The repository methods return interface types rather than concrete ones so main.go's wiring is
// identical for the memory store and the v1.1 Postgres one — the swap is Open's decision, made from
// config, and not something every handler re-compiles against.
type Store interface {
	// Leases returns the lease repository internal/lease.Issuer stores its documents in.
	Leases() lease.Repository
	// Audit returns the audit-log repository (api.md §10).
	Audit() AuditRepository
	// ConfigHistory returns the config revision repository (api.md §4.11).
	ConfigHistory() ConfigRepository
	// Driver names the implementation in use, so a handler or a support endpoint can say which store
	// answered — the difference between "the audit log is empty" and "the audit log is in-memory".
	Driver() Driver
	// Ping is the readiness probe's datastore half. /readyz already gates on the informers
	// (architecture.md §3); it gains a store check the day the store is real.
	Ping(ctx context.Context) error
	// Close releases the backend. The memory store has nothing to release; a pool does.
	Close() error
}

// Open returns the store cfg names.
//
// v1 has exactly one implementation, and the function still exists as a seam rather than a
// constructor call in main.go: M3 adds the Postgres branch by adding a case here, and the call site
// in cmd/cmxweb does not move.
func Open(cfg Config) (Store, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return NewMemoryWithConfig(cfg), nil
}

// ErrUnsupportedDriver names a backend the config asks for and this build does not have. In v1 that
// is DriverPostgres, and the error is the honest version of plan.md Q6 rather than a silent fallback
// to memory: a deployment that asks for Postgres and gets a process-local map should know it.
var ErrUnsupportedDriver = errors.New("store: driver not implemented in v1 (the database lands in v1.1, plan.md Q6)")

// ErrInvalidConfig is a store config that describes no openable backend — an unknown driver, or
// postgres with no DSN.
var ErrInvalidConfig = errors.New("store: invalid config")

// ErrNotFound is the package-wide "no such record" sentinel, so a caller can test any repository's
// miss with one errors.Is rather than importing a per-repository error.
var ErrNotFound = errors.New("store: record not found")
