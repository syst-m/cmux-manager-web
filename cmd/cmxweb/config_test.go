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

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/auth"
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

// TestPrometheusCacheSetsBothTTLs is WP64's F1, the config half. `prometheus.cache` is one published
// key and collector.Config has two TTL fields; the mapping used to write the parsed value to
// InstantTTL only, so the range form never saw the operator's number and answered from collector's
// default while the file said otherwise. The fix routes the value through SetCacheTTL. Both arms
// matter: a stated value must land in *both* fields (the regression arm — reverting RangeTTL to the
// collector default fails this one by name), and an unset key must stay unset, because
// SetCacheTTL's <=0 no-op plus Config.Normalize is what keeps an unconfigured deploy on
// data-flow.md §5's 15s/60s pair instead of collapsing the range TTL onto the instant default.
func TestPrometheusCacheSetsBothTTLs(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte("prometheus:\n  cache: 30s\n"), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	cfg, err := loadFile(file)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	got, err := cfg.collectorConfig(testLogger())
	if err != nil {
		t.Fatalf("collectorConfig: %v", err)
	}
	if got.InstantTTL != 30*time.Second {
		t.Errorf("collectorConfig().InstantTTL = %v, want 30s", got.InstantTTL)
	}
	if got.RangeTTL != 30*time.Second {
		t.Errorf("collectorConfig().RangeTTL = %v, want 30s — one `cache` key sets both TTLs; "+
			"a range-only value is the F1 regression", got.RangeTTL)
	}

	// The unset key: a bare config (not defaultConfig(), which seeds `cache: 15s`) parses to 0,
	// SetCacheTTL no-ops, and Normalize fills collector's own defaults.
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
