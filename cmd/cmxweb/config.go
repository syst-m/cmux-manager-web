package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// config.go — the config.yaml half of deployment.md §8.1's precedence chain:
//
//	CLI flags > CMXW_* environment > config.yaml > built-in defaults
//
// Each level is implemented by exactly one function here and the order is the order they are called
// in main.go: defaultConfig() seeds the struct, loadFile() unmarshals the mounted file over it,
// applyEnv() overlays the CMXW_* names §8.1's table defines, and flags.applyTo() writes the last word.
// A single chain is the point — the sibling repo's R11.8 rule exists because a binary that reads the
// file in one place and the env in another ends up with two answers to the same question.
//
// Durations are strings in the struct and parsed on read. yaml.v3 decodes a time.Duration as an
// integer of nanoseconds, so `resync: 30s` — the shape the committed ConfigMap uses — needs an
// explicit parse rather than a type that silently reads the wrong thing.

// config mirrors deploy/plain-yaml/10-config.yaml's `config.yaml:` key, field for field. The field set
// is that file, not a superset: a key the ConfigMap has and the struct lacks is a key an operator set
// that the binary ignores, and that failure is invisible without the struct to diff against.
type config struct {
	Listen     listenConfig     `yaml:"listen"`
	Kube       kubeSection      `yaml:"kube"`
	Auth       authSection      `yaml:"auth"`
	Prometheus prometheusConfig `yaml:"prometheus"`
	Log        logSection       `yaml:"log"`
	Lease      leaseSection     `yaml:"lease"`
	DB         dbSection        `yaml:"db"`
}

// listenConfig is the `listen:` block. The Deployment exposes 8080 (http) and 8443 (https) and mounts
// the cert pair under /etc/cmxweb/tls, so those are the defaults rather than ":8080"/":443".
type listenConfig struct {
	HTTP  string `yaml:"http"`
	HTTPS string `yaml:"https"`

	TLS struct {
		Dir  string `yaml:"dir"`
		Cert string `yaml:"cert"`
		Key  string `yaml:"key"`
	} `yaml:"tls"`
}

// kubeSection is the `kube:` block. api/token/ca come from the projected volume in the manifest
// (deployment.md §8.2: per-pod, 1-hour bound), which is why the ConfigMap carries only namespace and
// resync while the manifest's env block supplies the other three.
//
// WP104 (M9): namespaces is the managed *set*. It is the list shape in this block — and the only
// one, setList notwithstanding being shared with auth.TrustedProxies — and its env form is
// CMXW_KUBE_NAMESPACES. It never has to be set: kube.Config.Normalize folds Namespace's own value
// in first, so an unset key degenerates the set to the single pre-WP104 namespace.
type kubeSection struct {
	Namespace  string   `yaml:"namespace"`
	Namespaces []string `yaml:"namespaces"`
	API        string   `yaml:"api"`
	TokenFile  string   `yaml:"token_file"`
	CAFile     string   `yaml:"ca_file"`
	Kubeconfig string   `yaml:"kubeconfig"`
	Resync     string   `yaml:"resync"`
}

// authSection is the `auth:` block: the app group's mode, the metrics group's, the local floor, and the
// OIDC relying-party config. `mode` takes api.md §2.1's value set (oidc|local|token|both|off, plus the
// manifest's `none` spelling of off); auth.ParseMode is what validates it, in main.go's wiring.
type authSection struct {
	Mode         string `yaml:"mode"`
	AuthMetrics  string `yaml:"metrics"`
	LocalEnabled bool   `yaml:"local_enabled"`

	// TrustedProxies is the CIDR set the ingress in front of the listener may assert clients
	// through X-Forwarded-For (audit F-03). The login rate limit keys on clientIP, and the header
	// only counts when the *direct peer* is inside the set — an attacker talking to the pod
	// directly otherwise rotates the header per attempt and buys itself a fresh bucket each time.
	//
	// WP41 item 6: auth.Config.TrustedProxies and api.Deps.TrustedProxies carried the field all
	// along, with full F-03 resolution in NewRouter — but nothing in cmd/cmxweb ever set either, so
	// the deployed set was permanently the empty "trust no proxy" default no matter what the
	// ingress was. The package described the field as existing in the config struct and the
	// template; the struct and template are where it was missing. Empty is the safe default (never
	// trust the header); the template ships the ade-sandbox ingress range.
	TrustedProxies []string `yaml:"trusted_proxies"`

	Local struct {
		SecretName string `yaml:"secret_name"`
	} `yaml:"local"`

	OIDC struct {
		Issuer           string   `yaml:"issuer"`
		AuthorizationURL string   `yaml:"authorization_url"`
		TokenURL         string   `yaml:"token_url"`
		UserInfoURL      string   `yaml:"userinfo_url"`
		JWKSURL          string   `yaml:"jwks_url"`
		RedirectBase     string   `yaml:"redirect_base"`
		Scopes           []string `yaml:"scopes"`
		CAFile           string   `yaml:"ca_file"`
		ClientID         string   `yaml:"client_id"`
		ClientSecretFile string   `yaml:"client_secret_file"`
		ClientSecretEnv  string   `yaml:"client_secret_env"`
	} `yaml:"oidc"`
}

// prometheusConfig is the `prometheus:` block. Two query forms — instant and range — get two
// TTLs in internal/collector, because data-flow.md §5 gives them different lifetimes. Pre-WP73 the
// file carried one `cache` key that reached both fields through collector.SetCacheTTL (WP64's F1
// fix); the schema split (FOLLOW-UPS F31) adds `cache_instant` and `cache_range`, one key per
// query form, and keeps `cache` as the deprecated legacy key.
//
// Precedence: `cache_instant` / `cache_range` set their own TTL when present and non-zero;
// `cache` sets both wherever either is absent — so `cache` alone behaves exactly as it did since
// WP64; and with all three absent the TTLs stay 0 and collector.Config.Normalize fills
// data-flow.md §5's 15s/60s pair. Any use of `cache` logs a deprecation warning, which is what
// gives the old key a documented end-of-life instead of letting a second permanent spelling of
// the same value quietly persist. The rule is restated in docs/deployment.md §6.3.
type prometheusConfig struct {
	BaseURL string `yaml:"base_url"`
	Timeout string `yaml:"timeout"`
	// Cache is the deprecated legacy key: one value for both TTLs, warning on every use.
	Cache        string `yaml:"cache"`
	CacheInstant string `yaml:"cache_instant"`
	CacheRange   string `yaml:"cache_range"`
}

// logSection is the `log:` block — logx.Config's three fields, same names.
type logSection struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
	Audit  bool   `yaml:"audit"`
}

// leaseSection is the `lease:` block (v1.1). `dir` is where lease documents land once the file-backed
// store exists; v1 keeps them in internal/store's memory.
type leaseSection struct {
	Dir string `yaml:"dir"`
	TTL string `yaml:"ttl"`
}

// dbSection is the `db:` block (M7, deployment.md §6.3) — store.Config's config half, and the reason
// the deployed binary can select a driver at all. Before WP97 this section did not exist:
// storeConfig() hardcoded DriverMemory and ignored its receiver, so the M7 row's "rollback is one
// config line" described a key that had no home in the parsed surface.
//
// `driver` takes store's value set — memory | postgres — and storeConfig validates it here rather
// than trusting store.Open to catch it late: the parseDuration doctrine, an unparseable value is an
// error naming the value. `url` carries the Postgres DSN itself; `url_file` names the file it lives
// in and outranks it, the same pair auth.oidc uses for its client secret — the manifest must not
// carry the DSN as a literal, because deploy/templates/10-config.yaml.tmpl is committed to git and
// reproduced verbatim in deployment.md §6.3, and a DSN carries a password (deployment.md §8.2:
// "secrets are referenced by path, never by env"). `poolSize` is store.Config.PoolSize; empty or 0
// means the driver's default. `MigrationsDir` is deliberately not a key — it is a filesystem path
// the readOnlyRootFilesystem container cannot have, and WP96 ships the schema as Go consts (C4).
type dbSection struct {
	Driver   string `yaml:"driver"`
	URL      string `yaml:"url"`
	URLFile  string `yaml:"url_file"`
	PoolSize string `yaml:"pool_size"`
}

// defaultConfig is the bottom of the chain: the values a deploy with no ConfigMap at all runs on. They
// are the committed manifest's values, so a missing file changes nothing observable.
func defaultConfig() config {
	var c config
	c.Listen.HTTP = ":8080"
	c.Listen.HTTPS = ":8443"
	c.Listen.TLS.Dir = "/etc/cmxweb/tls"
	c.Listen.TLS.Cert = "tls.crt"
	c.Listen.TLS.Key = "tls.key"

	c.Kube.Namespace = kube.DefaultNamespace
	c.Kube.Resync = kube.DefaultResync.String()

	c.Auth.Mode = "oidc"
	c.Auth.AuthMetrics = "none" // the Deployment's --auth-metrics=none
	c.Auth.LocalEnabled = true
	c.Auth.Local.SecretName = auth.DefaultLocalConfig().SecretName
	oidc := auth.DefaultOIDCConfig()
	c.Auth.OIDC.Issuer = oidc.Issuer
	c.Auth.OIDC.AuthorizationURL = oidc.AuthorizationURL
	c.Auth.OIDC.TokenURL = oidc.TokenURL
	c.Auth.OIDC.UserInfoURL = oidc.UserInfoURL
	c.Auth.OIDC.JWKSURL = oidc.JWKSURL
	c.Auth.OIDC.Scopes = oidc.Scopes
	// The CA bundle is not defaulted. The path the Deployment mounts it at lives in the manifest
	// (deploy/templates/10-config.yaml.tmpl:64), which names it explicitly; hardcoding it here too
	// made every off-pod run — the e2e server, a dev box — inherit a path that cannot resolve, and
	// since F-05 an unreadable bundle is a hard error from auth.New rather than a silent fallback.
	// DefaultOIDCConfig leaves it empty, which is the auth package's own "no pinned bundle, use the
	// system pool" case, so the default now matches what that package documents.
	c.Auth.OIDC.CAFile = oidc.CABundle
	c.Auth.OIDC.ClientID = "cmux-manager-web"

	// The three cache keys are the one family deliberately left unseeded. Seeding `cache: 15s`
	// here (the pre-WP73 shape) would fire the deprecation warning on every run that never
	// stated the key, and seeding the two specific keys would mask the legacy one: a file
	// stating only `cache: 30s` would parse against a non-empty `cache_instant` and the 30s
	// would be dropped in silence. Left empty, unset resolves through collector's own
	// defaults — which are the committed manifest's values — so the missing-file run lands on
	// data-flow.md §5's 15s/60s either way.
	c.Prometheus.BaseURL = collector.DefaultConfig().BaseURL
	c.Prometheus.Timeout = collector.DefaultConfig().Timeout.String()

	c.Log.Level = "info"
	c.Log.Format = "json"
	c.Log.Audit = true

	c.Lease.Dir = "/var/lib/cmxweb/leases"
	c.Lease.TTL = lease.DefaultConfig().TTL.String()

	// The db block (M7). Only `driver` is seeded — the committed manifest's value. The other keys
	// follow the rules the rest of the file already follows: url/url_file are path/secret keys the
	// manifest names and defaults leave empty (defaultConfig's own rule for oidc.ca_file and
	// client_secret_file — a pod-only path baked in here is the F-05 failure class), and
	// pool_size stays 0, store.Config's "driver's default".
	c.DB.Driver = "memory"
	return c
}

// loadFile reads the ConfigMap's mounted file over defaults. An empty path means "no file"; a path
// that names a missing file is an error rather than a silent default, because the manifest's
// `args: --config /etc/cmxweb/config/config.yaml` pointing at nothing is deployment.md §10's row-4
// failure and it should say so at startup.
func loadFile(path string) (config, error) {
	cfg := defaultConfig()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("cmxweb: read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("cmxweb: parse config %s: %w", path, err)
	}
	return cfg, nil
}

// applyEnv overlays the CMXW_* names deployment.md §8.1's table defines. The rule is mechanical —
// `CMXW_` plus the upper-snake path of the key, `.` becoming `_` — and the table's rows are
// implemented by name rather than by reflection so a typo in the doc and a typo in code are
// distinguishable. The three kube credentials the manifest passes as env (CMXW_KUBE_API,
// CMXW_KUBE_TOKEN_FILE, CMXW_KUBE_CA_FILE) are included: they are in the Deployment's `env:` block, so
// a binary that ignored them would run against a different cluster than the manifest names.
func applyEnv(cfg *config) {
	set := func(env string, into *string) {
		if v := os.Getenv(env); v != "" {
			*into = v
		}
	}
	// setList is the one non-scalar shape in the table: a list-valued key's env form is the
	// comma-separated list. Spaces around a comma are not part of a value, and an empty entry is
	// dropped rather than decoded as a CIDR the binary would then have to reject.
	setList := func(env string, into *[]string) {
		if v := os.Getenv(env); v != "" {
			var parts []string
			for _, p := range strings.Split(v, ",") {
				if p = strings.TrimSpace(p); p != "" {
					parts = append(parts, p)
				}
			}
			*into = parts
		}
	}
	set("CMXW_LISTEN_HTTP", &cfg.Listen.HTTP)
	set("CMXW_LISTEN_HTTPS", &cfg.Listen.HTTPS)
	set("CMXW_AUTH_MODE", &cfg.Auth.Mode)
	set("CMXW_AUTH_METRICS", &cfg.Auth.AuthMetrics)
	setList("CMXW_AUTH_TRUSTED_PROXIES", &cfg.Auth.TrustedProxies)
	set("CMXW_AUTH_OIDC_ISSUER", &cfg.Auth.OIDC.Issuer)
	set("CMXW_AUTH_OIDC_CLIENT_ID", &cfg.Auth.OIDC.ClientID)
	set("CMXW_AUTH_OIDC_CA_FILE", &cfg.Auth.OIDC.CAFile)
	set("CMXW_KUBE_NAMESPACE", &cfg.Kube.Namespace)
	setList("CMXW_KUBE_NAMESPACES", &cfg.Kube.Namespaces)
	set("CMXW_KUBE_API", &cfg.Kube.API)
	set("CMXW_KUBE_TOKEN_FILE", &cfg.Kube.TokenFile)
	set("CMXW_KUBE_CA_FILE", &cfg.Kube.CAFile)
	set("CMXW_KUBE_KUBECONFIG", &cfg.Kube.Kubeconfig)
	set("CMXW_PROMETHEUS_BASE_URL", &cfg.Prometheus.BaseURL)
	set("CMXW_LOG_LEVEL", &cfg.Log.Level)
	set("CMXW_LOG_FORMAT", &cfg.Log.Format)
	set("CMXW_LEASE_TTL", &cfg.Lease.TTL)
	// The db keys (§8.1's table carries them). No CMXW_DB_URL: the DSN is a credential, and
	// §8.2's rule is that secrets travel by path, never by env — CMXW_DB_URL_FILE names the path.
	set("CMXW_DB_DRIVER", &cfg.DB.Driver)
	set("CMXW_DB_URL_FILE", &cfg.DB.URLFile)
}

// load is the whole precedence chain for one run: defaults, then the file, then the env, then the
// flags — in that order, in one function, so the chain has one implementation (deployment.md §8.1).
//
// The default --config path is the one exception worth stating: when the flag was never set and the
// mounted file is simply absent (a laptop run, a unit test), the built-in defaults stand. A path the
// operator typed that does not exist is an error — that is deployment.md §10's row-4 failure, and it
// should say so at startup rather than serve a config nobody wrote.
func (f serveFlags) load() (config, error) {
	cfg, err := loadFile(f.Config)
	if err != nil {
		if f.Config == defaultConfigPath && errors.Is(err, os.ErrNotExist) {
			cfg = defaultConfig()
		} else {
			return config{}, err
		}
	}
	applyEnv(&cfg)
	f.overlay(&cfg)
	return cfg, nil
}

// overlay writes the flags' last word over the file and env values. Only set flags write: every flag
// defaults to "" precisely so an unset one cannot outrank the ConfigMap with an empty string.
func (f serveFlags) overlay(cfg *config) {
	set := func(v string, into *string) {
		if v != "" {
			*into = v
		}
	}
	set(f.HTTP, &cfg.Listen.HTTP)
	set(f.HTTPS, &cfg.Listen.HTTPS)
	set(f.Auth, &cfg.Auth.Mode)
	set(f.AuthMetrics, &cfg.Auth.AuthMetrics)
	set(f.OIDCCA, &cfg.Auth.OIDC.CAFile)
	set(f.OIDCClientID, &cfg.Auth.OIDC.ClientID)
}

// ——— mapping to package configs ———
//
// These are the config file's only readers: every internal package's Config is built here, so a key in
// the file reaches exactly one field somewhere and no package gets a value main.go invented.

// logger builds the root logger every package derives its named loggers from.
func (c config) logger() *slog.Logger { return logx.New(c.logConfig()) }

// parseInt backs the bare-integer form of a duration ("5" meaning 5s); it exists as a named helper so
// parseDuration's two parser branches read as intent rather than as stdlib plumbing.
func parseInt(s string) (int64, error) { return strconv.ParseInt(s, 10, 64) }

// logConfig exposes the log block as logx.Config (the type alias keeps main.go from importing two
// spellings of the same struct).
func (c config) logConfig() logx.Config {
	return logx.Config{Level: c.Log.Level, Format: c.Log.Format, Audit: c.Log.Audit}
}

// kubeConfig maps the kube block, parsing the resync string.
func (c config) kubeConfig() (kube.Config, error) {
	resync, err := parseDuration(c.Kube.Resync, kube.DefaultResync)
	if err != nil {
		return kube.Config{}, fmt.Errorf("cmxweb: kube.resync: %w", err)
	}
	return kube.Config{
		Namespace:  c.Kube.Namespace,
		Namespaces: c.Kube.Namespaces,
		API:        c.Kube.API,
		TokenFile:  c.Kube.TokenFile,
		CAFile:     c.Kube.CAFile,
		Kubeconfig: c.Kube.Kubeconfig,
		Resync:     resync,
	}, nil
}

// oidcClientSecret resolves the two `client_secret_*` keys into the secret value auth.OIDCRP sends to
// the token endpoint. Until now both keys were declared here, the manifest carried one and the
// Deployment mounted the file, and nothing read either — auth.OIDCConfig had no field to put it in, so
// the pod mounted a credential it never presented.
//
// Precedence: the file outranks the env var. The mount is the form the manifest actually uses
// (deploy/templates/10-config.yaml.tmpl:66 names /etc/cmxweb/auth/oidc-client-secret, which is how the
// oauthclients.freeidp.io CRD's Secret lands in the pod), so a deploy that mounted one has provisioned
// one and gets to be the answer; `client_secret_env` is the fallback for a deploy that injects the value
// as an environment variable instead — a systemd run, or a Secret projected with `valueFrom`. Picking
// the higher-precedence source beats the alternative: with both set and no rule, which secret a run
// authenticates with depends on struct field order.
//
// Error policy: a file that is named and unreadable is a startup error, not a degraded start. That is
// the F-05 rule applied correctly — F-05's fix broke every off-pod run because a *pod-only path had
// been baked in as the global default*, so a laptop inherited a path it could not read and the new hard
// error fired on a config nobody wrote. Here defaultConfig() leaves both keys empty (the manifest names
// the path, exactly as it names ca_file), so this error can only fire on a path an operator actually
// typed. The failure it prevents is the silent one: an empty secret turns a confidential client into a
// public one, which freeidp answers with ErrClientAuthFailed — the same "configured but silently
// weakened" shape as F-05's discarded CA error. An env var that is named but unset is *not* an error:
// applyEnv's own rule is that an empty env value writes nothing, and an unset variable names no secret
// rather than naming an unreadable one.
//
// The value is trimmed of surrounding whitespace. A mounted file ends in a newline as a file artifact,
// and a trailing "\n" inside the Basic-auth password is an auth failure no one can see in a log.
func (c config) oidcClientSecret() (string, error) {
	if path := strings.TrimSpace(c.Auth.OIDC.ClientSecretFile); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("cmxweb: auth.oidc.client_secret_file %s: %w", path, err)
		}
		return strings.TrimSpace(string(data)), nil
	}
	if name := strings.TrimSpace(c.Auth.OIDC.ClientSecretEnv); name != "" {
		return strings.TrimSpace(os.Getenv(name)), nil
	}
	return "", nil
}

// authConfig maps the auth block plus the resolved token store. The two mode strings arrive already
// resolved (flag > env > file happened in loadFile/applyEnv/flags.applyTo), and auth.New validates them
// — an invalid mode is a startup error there, which is what api.md §2.1 requires.
//
// It returns an error for one reason: resolving the OIDC client secret reads a file, and a named file
// that cannot be read is a startup error (see oidcClientSecret). Every other field in the block is a
// string copy that cannot fail.
func (c config) authConfig(appMode, metricsMode string, tokens auth.TokenStore,
	logger *slog.Logger) (auth.Config, error) {
	secret, err := c.oidcClientSecret()
	if err != nil {
		return auth.Config{}, err
	}
	oidcCfg := auth.OIDCConfig{
		Issuer:           c.Auth.OIDC.Issuer,
		AuthorizationURL: c.Auth.OIDC.AuthorizationURL,
		TokenURL:         c.Auth.OIDC.TokenURL,
		UserInfoURL:      c.Auth.OIDC.UserInfoURL,
		JWKSURL:          c.Auth.OIDC.JWKSURL,
		ClientID:         c.Auth.OIDC.ClientID,
		ClientSecret:     secret,
		CABundle:         c.Auth.OIDC.CAFile,
		RedirectURL:      redirectURL(c.Auth.OIDC.RedirectBase),
		Scopes:           c.Auth.OIDC.Scopes,
	}
	localCfg := auth.LocalConfig{
		SecretName:    c.Auth.Local.SecretName,
		MaxAttempts:   auth.DefaultLocalConfig().MaxAttempts,
		AttemptWindow: auth.DefaultLocalConfig().AttemptWindow,
	}
	return auth.Config{
		Auth:        appMode,
		AuthMetrics: metricsMode,
		OIDC:        oidcCfg,
		Local:       localCfg,
		Tokens:      tokens,
		Logger:      logger,
		// The trusted-proxy set (WP41 item 6), raw CIDRs: auth.New parses and validates them, and
		// NewRouter's F-03 resolution carries the parsed set into api.Deps — Deps.TrustedProxies
		// stays empty here so the two can never disagree about a value only one of them holds.
		TrustedProxies: c.Auth.TrustedProxies,
	}, nil
}

// collectorConfig maps the prometheus block. The namespace comes from the kube block so the metrics and
// the cache describe the same scope — collector.Config's own doc comment asks for exactly that.
func (c config) collectorConfig(logger *slog.Logger) (collector.Config, error) {
	base := collector.DefaultConfig()
	timeout, err := parseDuration(c.Prometheus.Timeout, base.Timeout)
	if err != nil {
		return collector.Config{}, fmt.Errorf("cmxweb: prometheus.timeout: %w", err)
	}
	// Three published keys, two TTL fields (WP73 / FOLLOW-UPS F31). All three parse against 0:
	// an unset (or zero) key stays 0, so the pair the rule leaves unfilled falls through to
	// collector's defaults — data-flow.md §5's 15s/60s — via SetCacheTTL's <=0 no-op and
	// Config.Normalize. The legacy `cache` value is applied through SetCacheTTL, the seam
	// prometheus.go names for "config supplies one value for both" (WP64's F1 fix), and each
	// stated specific key then overrides its own field. Order matters: the hand-built literal
	// F1 replaced wrote the value to InstantTTL only and let the range form silently keep
	// collector's default, so this rule's load-bearing direction — the range value must never
	// land in the instant field and vice versa — is what TestPrometheusCacheSetsBothTTLs pins.
	legacy, err := parseDuration(c.Prometheus.Cache, 0)
	if err != nil {
		return collector.Config{}, fmt.Errorf("cmxweb: prometheus.cache: %w", err)
	}
	instant, err := parseDuration(c.Prometheus.CacheInstant, 0)
	if err != nil {
		return collector.Config{}, fmt.Errorf("cmxweb: prometheus.cache_instant: %w", err)
	}
	rng, err := parseDuration(c.Prometheus.CacheRange, 0)
	if err != nil {
		return collector.Config{}, fmt.Errorf("cmxweb: prometheus.cache_range: %w", err)
	}
	if c.Prometheus.Cache != "" {
		logger.Warn("prometheus.cache is deprecated; state prometheus.cache_instant and "+
			"prometheus.cache_range instead — `cache` still sets both TTLs wherever the "+
			"specific keys are absent", "value", c.Prometheus.Cache)
	}
	cfg := collector.Config{
		BaseURL:   c.Prometheus.BaseURL,
		Namespace: c.Kube.Namespace,
		Timeout:   timeout,
		Allowlist: base.Allowlist,
		Logger:    logger,
	}
	cfg.SetCacheTTL(legacy)
	if instant > 0 {
		cfg.InstantTTL = instant
	}
	if rng > 0 {
		cfg.RangeTTL = rng
	}
	return cfg, nil
}

// leaseConfig maps the lease block plus the --lease-rotation-grace flag the manifest's flag set includes.
func (c config) leaseConfig(rotationGrace string, logger *slog.Logger) (lease.Config, error) {
	base := lease.DefaultConfig()
	ttl, err := parseDuration(c.Lease.TTL, base.TTL)
	if err != nil {
		return lease.Config{}, fmt.Errorf("cmxweb: lease.ttl: %w", err)
	}
	grace, err := parseDuration(rotationGrace, base.RotationGrace)
	if err != nil {
		return lease.Config{}, fmt.Errorf("cmxweb: lease-rotation-grace: %w", err)
	}
	return lease.Config{TTL: ttl, MaxTTL: base.MaxTTL, RotationGrace: grace, Logger: logger}, nil
}

// storeConfig maps the db block to store.Config. It returns an error for the three reasons the
// block can be wrong — a driver outside store's closed value set, an unparseable pool_size, and an
// unreadable url_file under a driver that needs the DSN — each naming the value, the parseDuration
// doctrine applied to the whole block.
//
// The driver is validated here rather than left to store.Open's own switch: Open names a bad
// driver too, but this is the config layer's job ("each internal package's Config is built here"),
// and the empty case gets store's default here so the value store.Open sees is always stated.
//
// The DSN resolves from two keys, the url/url_file pair being the auth section's
// client_secret pair with the sources swapped: url_file outranks url, and url carries the DSN
// itself for a run that has no file. An unreadable url_file is fatal under postgres — the DSN is
// required, and the error should name db.url_file rather than letting store.Open complain about
// an empty URL — but tolerated under memory, where the DSN is inert. That tolerance is load-bearing
// on the merge day: the template names /etc/cmxweb/db/dsn while the volume that carries it lands
// with the postgres flip, so the same rule that keeps an off-pod run off a pod-only path (F-05's
// lesson, read from the other direction) keeps today's pods crash-free.
func (c config) storeConfig(logger *slog.Logger) (store.Config, error) {
	driver := strings.TrimSpace(c.DB.Driver)
	if driver == "" {
		driver = string(store.DriverMemory)
	}
	if store.Driver(driver) != store.DriverMemory && store.Driver(driver) != store.DriverPostgres {
		return store.Config{}, fmt.Errorf(
			`cmxweb: db.driver %q is not a driver (want memory or postgres)`, driver)
	}
	cfg := store.Config{Driver: store.Driver(driver), Logger: logger}

	if s := strings.TrimSpace(c.DB.PoolSize); s != "" {
		n, err := parseInt(s)
		if err != nil {
			return store.Config{}, fmt.Errorf("cmxweb: db.pool_size %q is not an integer", s)
		}
		if n < 0 {
			return store.Config{}, fmt.Errorf("cmxweb: db.pool_size %q is negative", s)
		}
		cfg.PoolSize = int(n)
	}

	if path := strings.TrimSpace(c.DB.URLFile); path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			// A file artifact ends in a newline as a file artifact; a trailing "\n" inside the
			// DSN is the same invisible-auth-failure shape oidcClientSecret trims away.
			cfg.URL = strings.TrimSpace(string(data))
		case cfg.Driver == store.DriverMemory:
			// The mount is not there yet (see the docblock); under memory the DSN is inert,
			// so an unreadable path degrades to "no DSN stated".
		default:
			return store.Config{}, fmt.Errorf("cmxweb: db.url_file %s: %w", path, err)
		}
	}
	if cfg.URL == "" {
		cfg.URL = strings.TrimSpace(c.DB.URL)
	}
	return cfg, nil
}

// ——— helpers ———

// parseDuration reads a duration off the config surface, falling back to def when the value is empty.
// An unparseable value is an error naming the value, not a silent default: a typo'd `resync: 30ss`
// changing a pod's resync period is invisible otherwise.
func parseDuration(s string, def time.Duration) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return def, nil
	}
	// A bare integer is seconds (the shape Prometheus and the sibling repo both accept); Go's own
	// parser needs a unit suffix, and a config that says `timeout: 5` meaning 5s should not fail.
	if secs, err := parseInt(s); err == nil {
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration (want 30s, 5m, 12h)", s)
	}
	return d, nil
}

// redirectURL turns the `redirect_base` the manifest carries into the absolute callback URL the OIDC
// client registers. An empty base leaves the field empty so auth.OIDCRP falls back to the request's own
// origin — the right answer for a deploy that does not know its hostname yet.
func redirectURL(base string) string {
	if base == "" {
		return ""
	}
	return strings.TrimSuffix(base, "/") + "/login/callback"
}
