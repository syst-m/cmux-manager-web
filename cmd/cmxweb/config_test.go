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
