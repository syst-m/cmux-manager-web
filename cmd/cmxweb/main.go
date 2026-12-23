// Command cmxweb is the manager's single binary: the HTTP API and the embedded SPA in one process on
// one port pair (docs/architecture.md §3, docs/deployment.md §2's "one image, one port").
//
// The contract's bar for this file is "main.go should be wiring only — no business logic in main", and
// that is what follows: flag parsing (contract 4's flag set), the dependency graph built from
// cmd/cmxweb/config.go's config, the listeners, and a graceful shutdown on SIGTERM. Everything about
// what a route returns lives in internal/api; everything about who is calling lives in internal/auth.
//
// The three commands are the ones the artefacts name: `serve` is the Dockerfile's CMD and the
// Deployment's first arg, `version` is contract 3's runtime proof (an unstamped binary that prints an
// empty version is a passing build that ships a broken artefact), and `--help` is what the contract's
// verification step runs.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/metrics"
	"github.com/syst-m/cmux-manager-web/internal/store"
	"github.com/syst-m/cmux-manager-web/internal/version"
)

// defaultConfigPath is where the Deployment mounts the ConfigMap's one key
// (deploy/plain-yaml/30-deployment.yaml: --config /etc/cmxweb/config/config.yaml).
const defaultConfigPath = "/etc/cmxweb/config/config.yaml"

// shutdownBudget is the graceful-shutdown window. The manifest sets no terminationGracePeriodSeconds,
// so the kubelet's 30s default is the budget the contract points at ("the Deployment's
// terminationGracePeriod is the budget"); the record of that gap is in the WP6 FOLLOW-UPS, and so is
// the fact that a WebSocket connection open longer than the budget is cut by the kubelet regardless of
// how politely the server shuts down.
const shutdownBudget = 30 * time.Second

// readHeaderTimeout is Go's own recommended guard against a Slowloris on a listener that has no proxy
// in front of it (the Service forwards straight to the pod).
const readHeaderTimeout = 10 * time.Second

func main() { os.Exit(run(os.Args[1:])) }

// run is main's body, split out so the exit code is a value rather than an os.Exit buried in a switch.
func run(argv []string) int {
	if len(argv) == 0 {
		usage(os.Stderr)
		return 2
	}
	switch argv[0] {
	case "serve":
		if err := serve(argv[1:]); err != nil {
			fmt.Fprintln(os.Stderr, "cmxweb:", err)
			return 1
		}
		return 0

	case "version":
		// Contract 3's proof: this prints what the linker injected, and version.String() makes a
		// partially-stamped binary visible ("cmxweb unset (unknown)") instead of printing a blank line.
		fmt.Println(version.String())
		return 0

	case "-h", "--help", "help":
		usage(os.Stdout)
		return 0

	default:
		fmt.Fprintf(os.Stderr, "cmxweb: unknown command %q\n\n", argv[0])
		usage(os.Stderr)
		return 2
	}
}

// usage prints the top-level help. The flag defaults come from the same FlagSet serve() parses with, so
// the help text cannot drift from the flags it documents.
func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `cmxweb — the cmux manager's API and embedded SPA (one binary, one port pair)

Usage:
  cmxweb serve [flags]    start the server (the Dockerfile's CMD, the Deployment's first arg)
  cmxweb version          print the ldflags-injected build stamp (internal/version)
  cmxweb --help           this message

serve flags:
`)
	fs := serveFlagSet()
	fs.SetOutput(w)
	fs.PrintDefaults()
}

// serveFlagSet is contract 4's flag set — the flags deploy/plain-yaml/30-deployment.yaml passes, plus
// the ones docs/api.md §2 names. Every one defaults to "" so "unset" is distinguishable from "set to
// the empty string": the precedence chain in config.go needs that distinction, and a flag defaulting to
// a value would silently outrank the ConfigMap.
func serveFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.StringVar(&serveFlagsRef.Config, "config", defaultConfigPath,
		"path to config.yaml (the mounted ConfigMap's one key)")
	fs.StringVar(&serveFlagsRef.Auth, "auth", "",
		"app group auth mode: oidc|local|token|both|off (api.md §2.1; empty means the config file's auth.mode)")
	fs.StringVar(&serveFlagsRef.AuthMetrics, "auth-metrics", "",
		"metrics group auth mode; the Deployment passes none (api.md §2.1, observability.md §1.2)")
	fs.StringVar(&serveFlagsRef.OIDCCA, "oidc-ca", "",
		"mounted freeidp CA bundle (api.md §2.2: a CA pin, not InsecureSkipVerify)")
	fs.StringVar(&serveFlagsRef.OIDCClientID, "oidc-client-id", "",
		"OIDC client id (api.md §2.2: the client_id is config, not code)")
	fs.StringVar(&serveFlagsRef.ConfirmRequired, "confirm-required", "",
		"comma-separated actions that require a confirmed dry-run first (api.md §1.7; v1: scale, host-key regenerate)")
	fs.StringVar(&serveFlagsRef.LeaseRotationGrace, "lease-rotation-grace", "",
		"how long a rotated-from lease token stays valid (api.md §8.2, default 15m)")
	fs.StringVar(&serveFlagsRef.HTTP, "http", "",
		"HTTP listen address (default :8080)")
	fs.StringVar(&serveFlagsRef.HTTPS, "https", "",
		"HTTPS listen address (default :8443)")
	return fs
}

// serveFlagsRef is the scratch target the FlagSet writes into. flag needs a struct to bind to and
// serve() needs the parsed value back; keeping it in one package-level variable is what lets
// serveFlagSet() be shared between parsing and help output without passing a pointer through both.
var serveFlagsRef serveFlags

// serveFlags is the parsed serve command.
type serveFlags struct {
	Config             string
	Auth               string
	AuthMetrics        string
	OIDCCA             string
	OIDCClientID       string
	ConfirmRequired    string
	LeaseRotationGrace string
	HTTP               string
	HTTPS              string
}

// serve wires and runs the server once.
func serve(argv []string) error {
	fs := serveFlagSet()
	if err := fs.Parse(argv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil // the flag package already printed the flags to stderr
		}
		return err
	}
	f := serveFlagsRef
	serveFlagsRef = serveFlags{} // reset so a second serve() call (tests) starts clean

	cfg, err := f.load()
	if err != nil {
		return err
	}
	logger := cfg.logger()
	v, commit := version.Get()
	metrics.SetBuildInfo(v, commit)
	logger.Info("cmxweb starting",
		slog.String("version", v), slog.String("commit", commit),
		slog.String("http", cfg.Listen.HTTP), slog.String("https", cfg.Listen.HTTPS),
		slog.String("namespace", cfg.Kube.Namespace))

	kubeCfg, err := cfg.kubeConfig()
	if err != nil {
		return err
	}
	kubeClient, err := kube.New(kubeCfg)
	if err != nil {
		return err
	}

	// The signal context is created before the informers start: kube.Client.Start blocks until every
	// informer syncs, and a SIGTERM during that window has to cancel the watch rather than orphan the
	// process at 30s of the kubelet's grace period.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Start before the listener opens — architecture.md §3's reason the cache exists: a pod that
	// listens before it has synced serves an empty dashboard as truth, and /readyz would say otherwise.
	if err := kubeClient.Start(ctx); err != nil {
		return err
	}

	deps, err := buildDeps(ctx, cfg, f, kubeClient, logger)
	if err != nil {
		return err
	}
	router, err := api.NewRouter(deps)
	if err != nil {
		return err
	}

	// The expiry sweep lease.Issuer.Expire's doc comment names as its caller ("main.go runs it on a
	// ticker"). api.md §8.2 makes expiry a state transition, not a read-time inference, so a server
	// that never sweeps never reaches StateExpired: leases past expiresAt stay State active in
	// store.ListBySession and the LeasesActive gauge never comes down. It runs under the same signal
	// context the listeners shut down on, so it exits with the server rather than leaking past it.
	go runLeaseSweep(ctx, deps.Issuer, leaseSweepInterval(deps.Issuer), logger)

	return runServers(ctx, cfg, router.Handler(), logger)
}

// buildDeps assembles api.Deps from the config — the whole dependency graph in one function, so the
// question "what does the router get?" has one answer in one place.
func buildDeps(ctx context.Context, cfg config, f serveFlags, kubeClient *kube.Client, logger *slog.Logger) (api.Deps, error) {
	// storeConfig returns an error of its own (a bad db.driver, pool_size, or url_file) before
	// Open gets the chance to complain — WP97's db: half. The ctx is WP96's: OpenPostgres needs it
	// for the schema apply, and contextcheck flags the inlined call chain from buildDeps.
	storeCfg, err := cfg.storeConfig(logger)
	if err != nil {
		return api.Deps{}, err
	}
	st, err := store.Open(ctx, storeCfg)
	if err != nil {
		return api.Deps{}, err
	}
	leaseCfg, err := cfg.leaseConfig(f.LeaseRotationGrace, logger)
	if err != nil {
		return api.Deps{}, err
	}
	issuer, err := lease.NewIssuer(leaseCfg, st.Leases())
	if err != nil {
		return api.Deps{}, err
	}
	collectorCfg, err := cfg.collectorConfig(logger)
	if err != nil {
		return api.Deps{}, err
	}
	col, err := collector.New(collectorCfg)
	if err != nil {
		return api.Deps{}, err
	}

	// The auth Secret the manifest mounts holds every credential the binary can read, and it is read
	// once here for all of them: LoadSecretData takes the local users and the OIDC client secret,
	// TokenStoreFromSecretData takes admin-token. Best-effort by design — a missing Secret must not stop
	// the server (the probes have to answer or the pod never goes Ready and the Service drops its
	// endpoints) — so each consumer logs and carries on with its empty default, which leaves OIDC as the
	// only working credential in a deploy that has configured neither.
	//
	// The store is seeded from that Secret data rather than built empty. It used to be
	// auth.NewMemoryTokenStore() here, beside the Secret the block below had already fetched, which left
	// --auth=token authenticating nobody in a real deploy whatever the Secret held: the constructor
	// existed (auth.TokenStoreFromSecretData) and had no caller. That is WP8's reported FOLLOW-UP and
	// this is its fix. The variable is tokenStore, not store, so it does not shadow the internal/store
	// package the way st avoids it above.
	tokenStore := auth.NewMemoryTokenStore()
	// seedCfg is the same mapping the block below repeats with the real token store, read once for the
	// one field it needs before the Secret is fetched. authConfig can now fail — it resolves the OIDC
	// client secret, and a named-but-unreadable file is a startup error — so the error is handled at
	// both call sites rather than at one.
	seedCfg, err := cfg.authConfig(cfg.Auth.Mode, cfg.Auth.AuthMetrics, nil, logger)
	if err != nil {
		return api.Deps{}, err
	}
	localCfg := seedCfg.Local
	if secret, err := kubeClient.GetSecret(ctx, cfg.Auth.Local.SecretName); err == nil {
		if ts, err := auth.TokenStoreFromSecretData(secret.Data); err == nil {
			tokenStore = ts
		} else {
			// A malformed admin-role is the only error this returns — an absent admin-token is an empty
			// store, not a failure — so this is a real bad value and warns unconditionally, unlike the
			// local branch below which stays quiet while local auth is off.
			logger.Warn("bearer token store unreadable", slog.String("secret", cfg.Auth.Local.SecretName),
				slog.String("error", err.Error()))
		}
		if users, err := auth.LoadSecretData(secret.Data); err == nil {
			localCfg.Users = users
		} else if cfg.Auth.LocalEnabled {
			logger.Warn("local credentials unreadable", slog.String("secret", cfg.Auth.Local.SecretName),
				slog.String("error", err.Error()))
		}
	} else if cfg.Auth.LocalEnabled {
		logger.Warn("local credentials secret not found", slog.String("secret", cfg.Auth.Local.SecretName),
			slog.String("error", err.Error()))
	}

	// M8 (WP99) seeds the users table from that same Secret data. Upsert is idempotent — it keys
	// on id or username — so every restart re-asserts the local accounts instead of accumulating
	// them, and the row keeps its identity across restarts: the id is set explicitly to the
	// username, not left for the store to mint. An empty ID asks Upsert to borrow the row's held
	// id or mint a u_xxx of its own; either way the literal then disagrees with the comment it
	// answers to, GET /me and GET /users name the same account under two ids, and the {id} routes
	// resolve only the minted one. The id is the username on both legs — seedUser resolves a login
	// row by the subject's id, which local auth sets to the username.
	//
	// This is the seam that makes C1 true on the day internal/api/users.go switches from
	// auth.LocalUsers to the store: the table is not empty when the switch lands. Best-effort per
	// user, like the Secret reads above: a failed upsert warns and the account stays missing from
	// the table rather than stopping the pod.
	for _, u := range localCfg.Users {
		if u.Username == "" {
			continue
		}
		user := store.User{
			ID:           u.Username,
			Username:     u.Username,
			DisplayName:  u.DisplayName,
			Email:        u.Email,
			Source:       "local",
			Role:         store.Role(u.Role),
			PasswordHash: u.PasswordHash,
		}
		if err := st.Users().Upsert(ctx, user); err != nil {
			logger.Warn("seed user failed", slog.String("username", u.Username), slog.String("error", err.Error()))
		}
	}

	authCfg, err := cfg.authConfig(cfg.Auth.Mode, cfg.Auth.AuthMetrics, tokenStore, logger)
	if err != nil {
		return api.Deps{}, err
	}
	authCfg.Local = localCfg
	// M8's resolver seam: authenticate attaches the subject's grant set on every authenticated
	// request — no cache, so a mid-session grant takes effect and a revoked grant is dead when it
	// is revoked. The store closes over the only method the grant source needs.
	authCfg.Grants = func(ctx context.Context, sub string) ([]string, error) {
		grants, err := st.Namespaces().ListForSub(ctx, sub)
		if err != nil {
			return nil, err
		}
		out := make([]string, len(grants))
		for i, g := range grants {
			out[i] = g.Namespace
		}
		return out, nil
	}
	// The router's envelope is the one error shape on the wire, from the gate too (auth.Config's
	// documented seam for exactly this).
	authCfg.OnAuthError = api.WriteAuthError
	authenticator, err := auth.New(authCfg)
	if err != nil {
		return api.Deps{}, err
	}

	return api.Deps{
		Table:     authCfg.Table, // empty → auth.Default(), resolved inside NewRouter
		Auth:      authenticator,
		Kube:      kubeClient,
		Collector: col,
		Issuer:    issuer,
		Store:     st,
		Logger:    logger,
	}, nil
}

// runServers opens the configured listeners and blocks until ctx is cancelled, then shuts each down
// inside shutdownBudget.
//
// Both listeners are the same handler: the SPA and the API are one binary on purpose (deployment.md §2),
// and the TLS listener exists because the manifest exposes 8443 and mounts a cert pair — serving plain
// HTTP on 8443 would satisfy the port and break the browser.
func runServers(ctx context.Context, cfg config, handler http.Handler, logger *slog.Logger) error {
	var listeners []listener
	if cfg.Listen.HTTP != "" {
		listeners = append(listeners, newListener(cfg.Listen.HTTP, handler, "", ""))
	}
	if cfg.Listen.HTTPS != "" {
		cert := filepath.Join(cfg.Listen.TLS.Dir, cfg.Listen.TLS.Cert)
		key := filepath.Join(cfg.Listen.TLS.Dir, cfg.Listen.TLS.Key)
		switch _, err := os.Stat(cert); {
		case err == nil:
			listeners = append(listeners, newListener(cfg.Listen.HTTPS, handler, cert, key))
		case cfg.Listen.HTTP == "":
			// 8443 with no cert and no plain listener: the port the Service targets would not open.
			return fmt.Errorf("cmxweb: https listener %s needs %s (listen.tls.dir): %w",
				cfg.Listen.HTTPS, cert, err)
		default:
			// The cert pair is mounted in the pod but not on a laptop; 8080 still serves, so this is a
			// warning rather than a failure — the same reason the local-credentials Secret is one.
			logger.Warn("https listener disabled: certificate not found", slog.String("cert", cert))
		}
	}
	if len(listeners) == 0 {
		return fmt.Errorf("cmxweb: no listener configured (listen.http and listen.https are both empty)")
	}

	errCh := make(chan error, len(listeners))
	for _, l := range listeners {
		go func(l listener) { errCh <- l.serve() }(l)
	}

	var err error
	select {
	case err = <-errCh:
		// A listener died at startup (port in use, bad cert): report it rather than waiting for a signal.
	case <-ctx.Done():
		logger.Info("shutting down", slog.Duration("budget", shutdownBudget))
	}

	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownBudget)
	defer cancel()
	var shutdownErrs []error
	for _, l := range listeners {
		if err := l.server.Shutdown(shutCtx); err != nil {
			shutdownErrs = append(shutdownErrs, fmt.Errorf("shutdown %s: %w", l.server.Addr, err))
		}
	}
	if err != nil {
		return err
	}
	return errors.Join(shutdownErrs...)
}

// listener is one socket plus what it takes to serve it: the server, and the cert pair when the socket
// is TLS. The pair is kept beside the server rather than only inside its TLSConfig because
// http.Server does not record the file paths it loaded, and shutdown and restart both need them.
type listener struct {
	server   *http.Server
	certFile string
	keyFile  string
}

func newListener(addr string, handler http.Handler, certFile, keyFile string) listener {
	s := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: readHeaderTimeout}
	if certFile != "" {
		s.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return listener{server: s, certFile: certFile, keyFile: keyFile}
}

// serve runs one listener and turns its shutdown into a nil error: http.ErrServerClosed is what
// ListenAndServe returns after Shutdown, which is a clean exit and not a failure to report.
func (l listener) serve() error {
	var err error
	if l.certFile != "" {
		err = l.server.ListenAndServeTLS(l.certFile, l.keyFile)
	} else {
		err = l.server.ListenAndServe()
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// leaseSweepInterval derives the expiry sweep's ticker period from the lease config instead of
// fixing a magic number. A lease can sit in the wrong state for at most one interval — the sweep
// is the only thing that moves it to expired — so the interval IS the staleness bound: a twelfth
// of the TTL caps it at 8.3% of the lease lifetime (1h at api.md §8.2's default 12h), which keeps
// the LeasesActive gauge honest without sweeping so often the store does idle work. The one-minute
// floor stops a config with a tiny TTL from turning the twelfth into a busy loop.
func leaseSweepInterval(issuer *lease.Issuer) time.Duration {
	if d := issuer.Config().TTL / 12; d > time.Minute {
		return d
	}
	return time.Minute
}

// runLeaseSweep is the background caller lease.Issuer.Expire's doc comment promises: every
// interval, expire every lease past its expiresAt. It is the second goroutine main.go starts —
// the listener serve loops go through runServers' errCh — and it deliberately does NOT report
// through that errCh: a failed sweep is logged at the level the rest of the background work warns
// at and the loop continues, because one transient store error must not take the process down;
// the next tick retries. It returns when ctx is cancelled — which for the serve path means SIGTERM
// — and it stops its ticker either way.
func runLeaseSweep(ctx context.Context, issuer *lease.Issuer, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// A cancel racing a tick: re-check before sweeping so shutdown cannot log a
			// spurious "sweep failed" from an Expire run against an already-cancelled context.
			if ctx.Err() != nil {
				return
			}
			n, err := issuer.Expire(ctx)
			switch {
			case err != nil:
				logger.Warn("lease sweep failed",
					slog.Duration("interval", interval), slog.String("error", err.Error()))
			case n > 0:
				logger.Info("lease sweep",
					slog.Int("expired", n), slog.Duration("interval", interval))
			}
		}
	}
}
