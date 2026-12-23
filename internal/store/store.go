// Package store is the persistence seam architecture.md §3 draws as
// "internal/store/  Postgres (cnpg) — audit log, config history, leases  (v1.1+)".
//
// It began as v1's read-mostly half: plan.md Q6 left v1 stateless, so the package declared its
// three repositories and an in-memory implementation, with no driver in go.mod and Open answering a
// postgres DSN with ErrUnsupportedDriver rather than pretending to connect. **M7 (plan.md §9) made
// it real** — postgres.go carries the Postgres implementation behind the same seam, go.mod carries
// pgx, and Open switches on the `db:` config block. The deployed pod still runs memory until WP97
// gives the parsed config a `db:` section (cmd/cmxweb/config.go hardcodes DriverMemory); until
// then the postgres branch is code that exists and a config that cannot yet reach it.
//
// The six repositories:
//
//   - Leases()           — lease.Repository, implemented here and consumed by internal/lease.Issuer.
//   - Audit()            — the audit log api.md §10 specifies; the record type is logx.AuditEvent, which
//     is documented as "the same struct" the Postgres writer takes, so a call site does not change
//     when the sink moves from the log line to the table.
//   - ConfigHistory()    — the revision/diff surface behind api.md §4.11's history and diff endpoints.
//   - Users()            — M7 defines the repository (api.md §9.1's list, §9.2's role write) and
//     ships it with no reader — the honest cost of migrations being atomic per endpoint rather than
//     per package. M8 (WP99) gives it one: Upsert migrates auth.LocalUsers' accounts into the table
//     (cmd/cmxweb's buildDeps seeds it from the auth Secret on every start), and the read path
//     moves onto it the same milestone. It stays the bcrypt index plus the attempts map
//     (internal/auth/local.go); it stops being the user *read* path.
//   - Namespaces()       — D2's namespace↔user binding rows, keyed on the OIDC sub claim. M8 reads
//     it **per authenticated request**: the auth resolver attaches the subject's grant set in
//     authenticate rather than snapshotting it at login, so a grant added mid-session takes effect
//     immediately and a revoked grant stops working when it is revoked.
//   - TerminalSessions() — D4/D5's terminal metadata; D6's /api/v1/terminals/* routes read it in M10.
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
	// DriverMemory is the default implementation: the in-process repositories in memory.go.
	DriverMemory Driver = "memory"
	// DriverPostgres is M7's (cnpg, deployment.md §6.3): postgres.go's implementation, selected by
	// the `db:` config block. The branch existed since wave 1 only so main.go could carry the config
	// key forward and Open could name the gap; M7 filled it in.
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
	// PoolSize is the connection pool size; 0 means the driver's default (DefaultPoolSize).
	PoolSize int
	// MigrationsDir is the filesystem path the M7 row promised a schema would live at. The
	// container is readOnlyRootFilesystem with only an emptyDir /tmp (30-deployment.yaml.tmpl:109),
	// so a migrations *directory* would need a volume the app does not have: M7 ships the schema as
	// schema.go's consts instead, and the field stays unused. The //go:embed migrations/*.sql
	// conversion arrives when the first column change lands, and the schema_migrations table makes
	// that conversion a code change rather than a schema change.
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

// Validate reports whether the config describes a store this build can open. Both drivers are
// openable — a postgres config is valid once it carries a DSN, and whether the DSN parses is
// OpenPostgres' answer, not Validate's.
func (c Config) Validate() error {
	switch c.Driver {
	case DriverMemory:
		return nil
	case DriverPostgres:
		if c.URL == "" {
			return fmt.Errorf("store: %s requires a url: %w", DriverPostgres, ErrInvalidConfig)
		}
		return nil
	default:
		return fmt.Errorf("store: unknown driver %q: %w", c.Driver, ErrInvalidConfig)
	}
}

// Store is the surface: the six repositories behind one object, plus the two lifecycle methods
// every datastore has whether or not it needs them.
//
// The repository methods return interface types rather than concrete ones so main.go's wiring is
// identical for the memory store and the Postgres one — the swap is Open's decision, made from
// config, and not something every handler re-compiles against. No second "extended" interface
// exists: a tokenStore()-style type assertion on a narrower interface is exactly the smell M7
// set out to remove.
type Store interface {
	// Leases returns the lease repository internal/lease.Issuer stores its documents in.
	Leases() lease.Repository
	// Audit returns the audit-log repository (api.md §10).
	Audit() AuditRepository
	// ConfigHistory returns the config revision repository (api.md §4.11).
	ConfigHistory() ConfigRepository
	// Users returns the user repository (api.md §9.1's list, §9.2's role write).
	Users() UsersRepository
	// Namespaces returns the namespace-grant repository (D2's binding rows).
	Namespaces() NamespaceRepository
	// TerminalSessions returns the terminal-session metadata repository (D4/D5; D6's routes read
	// it in M10).
	TerminalSessions() TerminalSessionRepository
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
// M7 filled in the branch M3 left as a seam: the Postgres case calls OpenPostgres, and both
// return a Store, so the call site in cmd/cmxweb changes by the ctx argument and nothing else.
// The default keeps the memory branch's behaviour — every deployed pod runs it until WP97's `db:`
// config can select the driver.
//
// ctx bounds the open: the postgres branch caps the schema apply with it, so a wedged server at
// boot fails the process instead of hanging before the first listener. The memory branch ignores
// it. (The parameter is also what contextcheck asks for: a ctx-less Open that opens connections is
// the shape that gets flagged, and it is the right shape anyway.)
func Open(ctx context.Context, cfg Config) (Store, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	switch cfg.Driver {
	case DriverPostgres:
		return OpenPostgres(ctx, cfg)
	default:
		return NewMemoryWithConfig(cfg), nil
	}
}

// ErrInvalidConfig is a store config that describes no openable backend — an unknown driver, or
// postgres with no DSN. (ErrUnsupportedDriver lived here until M7: Open() returns on any Validate
// error, so the sentinel it returned for a DSN-bearing postgres config became dead the moment the
// switch below made that config openable. It has no producer; M7 deleted it.)
var ErrInvalidConfig = errors.New("store: invalid config")

// ErrNotFound is the package-wide "no such record" sentinel, so a caller can test any repository's
// miss with one errors.Is rather than importing a per-repository error.
var ErrNotFound = errors.New("store: record not found")
