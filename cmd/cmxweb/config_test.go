package main

// config_test.go — the config file's reader, tested at the one place it can be wrong in silence: the
// mapping from a key an operator wrote to a field some internal package reads.
//
// The first test file here (main_test.go) covered buildDeps and left the config half untested, because
// almost every field of it is a string copy whose only property is "the same string arrives". The
// `client_secret_*` pair is the exception, and the reason this file exists: both keys were declared in
// config.go, the manifest carried one and the Deployment mounted the file at
// /etc/cmxweb/auth/oidc-client-secret, and no code read either — auth.OIDCConfig had no field to put the
// value in, so the pod authenticated at the token endpoint without the credential it had mounted. A
// declared-but-unread key is invisible to a compiler and to a running server, which is what a test for
// the mapping buys.
//
// The rows below therefore test the three properties the F-05 fix argued for and this change re-applies:
// the file outranks the env var, a file that is named and unreadable is an error, and a default config
// names neither so it can never hit that error. The third row is the WP27 lesson as an assertion — F-05's
// fix turned an unreadable CA bundle into a hard error and broke every off-pod run, not because the
// error was wrong but because a pod-only path had been baked into defaultConfig(), so a laptop inherited
// a path nobody had configured and failed to start on it.
//
// WP97 added the `db:` block to the same surface, and the same doctrine grades it: the block is the
// difference between a deployed binary that can select its store and one that cannot, so the rows
// at the bottom of this file pin the mapping (driver, url, url_file, pool_size all land), the
// parse-time error policy (a bad driver is an error naming the value), and the one direction the
// `client_secret_*` pair points the other way — an unreadable url_file is fatal only under a
// driver that needs the DSN, because the template names the path before the mount exists.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// testLogger is the sink the config tests hand authConfig: it takes a *slog.Logger and logs nothing that
// matters here, so the test asserts the mapping and not the logging.
func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestOIDCClientSecret(t *testing.T) {
	dir := t.TempDir()
	const secret = "s3cr3t-value"
	// A mounted Secret file ends with a newline; the trailing whitespace is a file artifact and the
	// Basic-auth password must not carry it.
	fileWithNewline := filepath.Join(dir, "oidc-client-secret")
	if err := os.WriteFile(fileWithNewline, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}
	blankFile := filepath.Join(dir, "blank-secret")
	if err := os.WriteFile(blankFile, []byte("  \n"), 0o600); err != nil {
		t.Fatalf("write blank secret file: %v", err)
	}
	missing := filepath.Join(dir, "not-mounted")

	for _, tc := range []struct {
		name   string
		file   string
		env    string
		envVal string
		want   string
		// wantErr is a substring the error must contain ("" = the call must succeed); wantErrIs, when
		// set, is the wrapped error the caller must still be able to match with errors.Is.
		wantErr   string
		wantErrIs error
	}{
		{
			name: "neither key set → no secret, no error (the default config's shape)",
		},
		{
			name: "file only → its contents, trimmed of the trailing newline",
			file: fileWithNewline,
			want: secret,
		},
		{
			name:   "env only → the variable's value",
			env:    "CMXW_TEST_OIDC_CLIENT_SECRET",
			envVal: secret,
			want:   secret,
		},
		{
			name:   "both set → the file wins, because the mount is the more specific statement",
			file:   fileWithNewline,
			env:    "CMXW_TEST_OIDC_CLIENT_SECRET",
			envVal: "the-env-value",
			want:   secret,
		},
		{
			name: "env named but unset → empty, and not an error (applyEnv's own rule)",
			env:  "CMXW_TEST_OIDC_CLIENT_SECRET_UNSET",
		},
		{
			name:    "file named but unreadable → a hard error naming the path",
			file:    missing,
			wantErr: "auth.oidc.client_secret_file " + missing,
			// The path is wrapped, not flattened: a caller that needs to distinguish "absent" from
			// "unreadable" (permission, is-a-directory) must still be able to ask.
			wantErrIs: os.ErrNotExist,
		},
		{
			name: "a whitespace-only secret file → empty, and not an error",
			file: blankFile,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envVal != "" {
				t.Setenv(tc.env, tc.envVal)
			}
			var cfg config
			cfg.Auth.OIDC.ClientSecretFile = tc.file
			cfg.Auth.OIDC.ClientSecretEnv = tc.env

			got, err := cfg.oidcClientSecret()
			switch {
			case tc.wantErr != "":
				if err == nil {
					t.Fatalf("oidcClientSecret = %q, nil error; want an error containing %q", got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("error = %v, want one containing %q", err, tc.wantErr)
				}
				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Errorf("error %v does not wrap %v", err, tc.wantErrIs)
				}
			case err != nil:
				t.Fatalf("oidcClientSecret: %v", err)
			case got != tc.want:
				t.Errorf("oidcClientSecret = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOIDCClientSecretDefaultConfigNeverErrors(t *testing.T) {
	// The F-05 regression as a test. defaultConfig() is what every off-pod run — the e2e server, a dev
	// box, a unit test with no ConfigMap — actually runs on, and it leaves both secret keys empty. If a
	// pod-only path had been baked in there as the default, the new hard error would fire on a config
	// nobody wrote and every off-pod start would fail the way F-05's CA fix failed.
	got, err := defaultConfig().oidcClientSecret()
	if err != nil {
		t.Fatalf("defaultConfig().oidcClientSecret: %v", err)
	}
	if got != "" {
		t.Errorf("defaultConfig().oidcClientSecret = %q, want the empty string "+
			"(the manifest names the path, the default does not)", got)
	}
}

func TestAuthConfigCarriesTheClientSecret(t *testing.T) {
	// The other half of the bug: the key existed and the field existed, and the mapping between them was
	// the missing link. This asserts the value reaches auth.Config — the struct the authenticator is
	// built from — rather than stopping in the config struct.
	dir := t.TempDir()
	file := filepath.Join(dir, "oidc-client-secret")
	if err := os.WriteFile(file, []byte("s3cr3t-value\n"), 0o600); err != nil {
		t.Fatalf("write secret file: %v", err)
	}
	cfg := defaultConfig()
	cfg.Auth.OIDC.ClientSecretFile = file

	got, err := cfg.authConfig("oidc", "none", auth.NewMemoryTokenStore(), testLogger())
	if err != nil {
		t.Fatalf("authConfig: %v", err)
	}
	if got.OIDC.ClientSecret != "s3cr3t-value" {
		t.Errorf("authConfig().OIDC.ClientSecret = %q, want the file's trimmed contents", got.OIDC.ClientSecret)
	}
	// The sibling fields must not move: the secret is added to the OIDC block, not swapped through it.
	if got.OIDC.ClientID != cfg.Auth.OIDC.ClientID || got.OIDC.CABundle != cfg.Auth.OIDC.CAFile ||
		got.OIDC.Issuer != cfg.Auth.OIDC.Issuer || got.OIDC.TokenURL != cfg.Auth.OIDC.TokenURL ||
		got.Auth != "oidc" || got.AuthMetrics != "none" || got.Tokens == nil {
		t.Errorf("authConfig = %+v, want the config's fields mapped unchanged apart from the secret", got)
	}

	// And the error path reaches the caller too: an unreadable file fails authConfig rather than
	// silently yielding an empty secret, which is the failure that turns a confidential client into a
	// public one. The returned Config must be the zero value, so a caller that ignores the error cannot
	// serve a half-built auth block.
	cfg.Auth.OIDC.ClientSecretFile = filepath.Join(dir, "not-mounted")
	failed, err := cfg.authConfig("oidc", "none", auth.NewMemoryTokenStore(), testLogger())
	if err == nil {
		t.Fatalf("authConfig with an unreadable secret file = nil error, want the resolver's error")
	}
	if failed.OIDC.ClientID != "" || failed.OIDC.ClientSecret != "" || failed.Auth != "" {
		t.Errorf("authConfig returned %+v alongside an error, want the zero auth.Config", failed)
	}
}

// TestTrustedProxiesLoadFromTheFile is WP41 item 6's config half. The package described the field as
// "in cmd/cmxweb's config struct and the config template" — the truth was the inverse: it lived in
// auth.Config and api.Deps, with full F-03 resolution in NewRouter, and the config struct and template
// never carried it. So every deploy ran on the built-in default — trust no proxy — and the ingress's
// X-Forwarded-For was ignored by the very rate limit it exists to make honest. These three arms pin
// the wiring: the file writes the key, the env writes its comma-separated list form (spaces around a
// comma are not part of a value), and the default names nothing so an off-pod run still trusts no
// proxy until a file or an env says otherwise.
func TestTrustedProxiesLoadFromTheFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte("auth:\n  trusted_proxies: [\"10.10.111.128/25\"]\n"), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	cfg, err := loadFile(file)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if len(cfg.Auth.TrustedProxies) != 1 || cfg.Auth.TrustedProxies[0] != "10.10.111.128/25" {
		t.Errorf("file's auth.trusted_proxies = %v, want [10.10.111.128/25]", cfg.Auth.TrustedProxies)
	}

	// The value must reach auth.Config — the struct the authenticator is built from — not stop in
	// the config struct, which is the exact shape the bug had.
	acfg, err := cfg.authConfig("both", "none", auth.NewMemoryTokenStore(), testLogger())
	if err != nil {
		t.Fatalf("authConfig: %v", err)
	}
	if len(acfg.TrustedProxies) != 1 || acfg.TrustedProxies[0] != "10.10.111.128/25" {
		t.Errorf("authConfig().TrustedProxies = %v, want the file's set", acfg.TrustedProxies)
	}

	// The env form: a comma-separated list, one name in §8.1's table, and the spacing of a hand-
	// typed value is not data.
	t.Setenv("CMXW_AUTH_TRUSTED_PROXIES", " 192.0.2.0/24 ,10.0.0.1/32, ")
	applyEnv(&cfg)
	if len(cfg.Auth.TrustedProxies) != 2 ||
		cfg.Auth.TrustedProxies[0] != "192.0.2.0/24" || cfg.Auth.TrustedProxies[1] != "10.0.0.1/32" {
		t.Errorf("CMXW_AUTH_TRUSTED_PROXIES = %v, want [192.0.2.0/24 10.0.0.1/32]", cfg.Auth.TrustedProxies)
	}

	// And the default: no proxies. The safe built-in — never trust the header — which is also the
	// state every pre-WP41 deploy silently ran on.
	if def := defaultConfig(); len(def.Auth.TrustedProxies) != 0 {
		t.Errorf("defaultConfig().Auth.TrustedProxies = %v, want the empty set", def.Auth.TrustedProxies)
	}
}

// collectorFromYAML writes a config file, loads it through loadFile and maps the prometheus block.
// The capturing logger is the reason this is a helper: the cache arms below assert on the
// deprecation warning as well as the two TTLs, and testLogger discards.
func collectorFromYAML(t *testing.T, body string) (collector.Config, string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	cfg, err := loadFile(file)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	var logs bytes.Buffer
	got, err := cfg.collectorConfig(slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("collectorConfig: %v", err)
	}
	return got, logs.String()
}

// TestPrometheusCacheSetsBothTTLs is WP64's F1, the config half — and WP73's revision of it.
//
// WP64's version pinned one shape: `prometheus.cache` is one published key, collector.Config has
// two TTL fields, and the one value must land in both. The F1 defect it guarded wrote the parsed
// value to InstantTTL only, so the range form answered from collector's default while the file
// said otherwise. WP73 (FOLLOW-UPS F31) split the schema into `cache_instant` / `cache_range`,
// so the test's premise — one value, one shape — changes, and each arm below is kept or added
// for a stated reason:
//
//   - The legacy arm survives: under the split's compat rule (additive with deprecation) a
//     file stating only `cache: 30s` must still land 30s/30s. It is F1's guarantee, now the
//     rule's fallback half — a deploy in the field carries exactly this file. It also pins the
//     warning: the legacy key used without a specific key must still announce itself.
//   - The split arm is new: two specific keys set two *different* TTLs. Its values are deliberately
//     distinct from each other and from the 15s/60s defaults, so an arm that collapses one field
//     onto the other (the exact shape F1 had) or leaks a default in fails by name.
//   - The mixed arm is new: `cache` with one specific key present. The specific key wins its own
//     field; the legacy value fills the other. Both directions are pinned, because the precedence
//     rule is per-field and a parse that applied it to only one field would pass the other arms.
//   - The unset arm survives: all three keys absent must stay 0, because SetCacheTTL's <=0 no-op
//     plus Config.Normalize is what keeps an unconfigured deploy on data-flow.md §5's 15s/60s
//     pair instead of collapsing the range TTL onto the instant default.
func TestPrometheusCacheSetsBothTTLs(t *testing.T) {
	// The legacy arm: F1's regression arm under the split. Reverting either TTL to the collector
	// default, or dropping the fallback so `cache` is ignored when no specific key is stated,
	// fails this one by name.
	got, logs := collectorFromYAML(t, "prometheus:\n  cache: 30s\n")
	if got.InstantTTL != 30*time.Second {
		t.Errorf("collectorConfig().InstantTTL = %v, want 30s", got.InstantTTL)
	}
	if got.RangeTTL != 30*time.Second {
		t.Errorf("collectorConfig().RangeTTL = %v, want 30s — the legacy `cache` key sets both "+
			"TTLs wherever no specific key is stated; a dropped fallback is the F1 regression",
			got.RangeTTL)
	}
	if !strings.Contains(logs, "deprecated") {
		t.Errorf("legacy `cache` key logged no deprecation warning:\n%s", logs)
	}

	// The split arm: the two keys are independent. 10s/90s — neither is a default, and the two
	// differ from each other, so swapping or collapsing the fields cannot hide here.
	got, logs = collectorFromYAML(t, "prometheus:\n  cache_instant: 10s\n  cache_range: 90s\n")
	if got.InstantTTL != 10*time.Second {
		t.Errorf("collectorConfig().InstantTTL = %v, want 10s", got.InstantTTL)
	}
	if got.RangeTTL != 90*time.Second {
		t.Errorf("collectorConfig().RangeTTL = %v, want 90s", got.RangeTTL)
	}
	if strings.Contains(logs, "deprecated") {
		t.Errorf("a cache-instant/cache-range config logged the legacy-key warning:\n%s", logs)
	}

	// The mixed arm: `cache` present with one specific key. Per-field precedence, both ways.
	got, _ = collectorFromYAML(t, "prometheus:\n  cache: 30s\n  cache_range: 60s\n")
	if got.InstantTTL != 30*time.Second || got.RangeTTL != 60*time.Second {
		t.Errorf("cache: 30s + cache_range: 60s = %v/%v, want 30s/60s — the specific key wins its "+
			"own field, the legacy value fills the other", got.InstantTTL, got.RangeTTL)
	}
	got, _ = collectorFromYAML(t, "prometheus:\n  cache: 30s\n  cache_instant: 10s\n")
	if got.InstantTTL != 10*time.Second || got.RangeTTL != 30*time.Second {
		t.Errorf("cache: 30s + cache_instant: 10s = %v/%v, want 10s/30s", got.InstantTTL, got.RangeTTL)
	}

	// The unset arm: a bare config (defaultConfig() no longer seeds any cache key, and the
	// struct literal has none either) parses to 0, SetCacheTTL no-ops, and Normalize fills
	// collector's own defaults.
	var bare config
	blank, err := bare.collectorConfig(testLogger())
	if err != nil {
		t.Fatalf("collectorConfig on an unset cache key: %v", err)
	}
	n := blank.Normalize()
	if n.InstantTTL != 15*time.Second || n.RangeTTL != 60*time.Second {
		t.Errorf("unset cache key normalises to %v/%v, want data-flow.md §5's 15s/60s",
			n.InstantTTL, n.RangeTTL)
	}
}

// TestDBBlockSelectsTheDriver is WP97's config half. Before the package the `db:` section did not
// exist — storeConfig() hardcoded DriverMemory and ignored its receiver — so every row below is a
// key that had no home in the parsed surface until now:
//
//   - The first arm is the package's proof: `db.driver: memory` with `db.url` set produces a
//     store.Config carrying that URL. The parse works, it does not merely compile.
//   - url_file is the form the manifest actually carries (a path, the client_secret pair's shape):
//     the file's content becomes URL, trimmed of the file-artifact newline, and it outranks `url`
//     exactly as client_secret_file outranks client_secret_env.
//   - A driver outside store's value set is a parse-time error naming the value — the
//     parseDuration doctrine applied to the block, not deferred to store.Open.
//   - An unreadable url_file is fatal only under postgres, where the DSN is required; under memory
//     it degrades to "no DSN stated". That asymmetry is the merge-day guarantee: the template
//     names /etc/cmxweb/db/dsn while the volume that carries it lands with the postgres flip.
//   - pool_size lands as the int; a non-integer names itself.
//   - And defaultConfig names memory — the committed manifest's value — with no DSN and no pool
//     size, so an off-pod run keeps the pre-WP97 behaviour exactly.
func TestDBBlockSelectsTheDriver(t *testing.T) {
	dir := t.TempDir()
	const dsn = "postgres://cmxweb@cmux-manager-web-pg-rw:5432/cmxweb"
	dsnFile := filepath.Join(dir, "dsn")
	// A file artifact ends in a newline as a file artifact; the trailing newline must not ride
	// into the DSN.
	if err := os.WriteFile(dsnFile, []byte(dsn+"\n"), 0o600); err != nil {
		t.Fatalf("write dsn file: %v", err)
	}
	missingFile := filepath.Join(dir, "not-mounted")

	load := func(body string) config {
		t.Helper()
		file := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatalf("write config file: %v", err)
		}
		cfg, err := loadFile(file)
		if err != nil {
			t.Fatalf("loadFile: %v", err)
		}
		return cfg
	}
	mapDB := func(c config) store.Config {
		t.Helper()
		got, err := c.storeConfig(testLogger())
		if err != nil {
			t.Fatalf("storeConfig: %v", err)
		}
		return got
	}

	// The arm the brief asked for: memory driver + db.url set → the URL is carried.
	got := mapDB(load(fmt.Sprintf("db:\n  driver: memory\n  url: %s\n", dsn)))
	if got.Driver != store.DriverMemory {
		t.Errorf("storeConfig().Driver = %q, want memory", got.Driver)
	}
	if got.URL != dsn {
		t.Errorf("storeConfig().URL = %q, want the stated DSN — a key with no reader is the "+
			"pre-WP97 defect returning", got.URL)
	}

	// url_file: the content lands, trimmed.
	got = mapDB(load(fmt.Sprintf("db:\n  url_file: %s\n", dsnFile)))
	if got.URL != dsn {
		t.Errorf("storeConfig().URL = %q, want the file's DSN without the file's newline", got.URL)
	}

	// Precedence: url_file outranks url, the client_secret pair's rule.
	got = mapDB(load(fmt.Sprintf("db:\n  url_file: %s\n  url: postgres://other:5432/other\n", dsnFile)))
	if got.URL != dsn {
		t.Errorf("storeConfig().URL = %q, want the file's DSN — url_file outranks url", got.URL)
	}

	// A bad driver is an error naming the value.
	if _, err := load("db:\n  driver: mysqld\n").storeConfig(testLogger()); err == nil ||
		!strings.Contains(err.Error(), "mysqld") {
		t.Errorf("storeConfig with driver mysqld = %v, want an error naming %q", err, "mysqld")
	}

	// An unreadable url_file: hard under postgres (the DSN is required and the error must name
	// db.url_file), tolerated under memory (the DSN is inert and the mount does not exist yet).
	if _, err := load(fmt.Sprintf("db:\n  driver: postgres\n  url_file: %s\n", missingFile)).
		storeConfig(testLogger()); err == nil || !strings.Contains(err.Error(), missingFile) {
		t.Errorf("storeConfig: postgres + missing url_file = %v, want an error naming %s", err, missingFile)
	}
	got = mapDB(load(fmt.Sprintf("db:\n  url_file: %s\n", missingFile)))
	if got.URL != "" {
		t.Errorf("memory + missing url_file carried URL %q, want it tolerated as no DSN", got.URL)
	}

	// pool_size lands as the int; a non-integer names itself.
	if got := mapDB(load("db:\n  pool_size: 20\n")); got.PoolSize != 20 {
		t.Errorf("storeConfig().PoolSize = %d, want 20", got.PoolSize)
	}
	if _, err := load("db:\n  pool_size: 20x\n").storeConfig(testLogger()); err == nil ||
		!strings.Contains(err.Error(), "20x") {
		t.Errorf("storeConfig with pool_size 20x = %v, want an error naming %q", err, "20x")
	}

	// The default: the committed manifest's value, memory, with no DSN and no pool size. This is
	// the pre-WP97 behaviour the e2e harness and every off-pod run still execute.
	def := mapDB(defaultConfig())
	if def.Driver != store.DriverMemory || def.URL != "" || def.PoolSize != 0 {
		t.Errorf("defaultConfig().storeConfig() = %q/%q/%d, want memory/\"\"/0",
			def.Driver, def.URL, def.PoolSize)
	}
}
