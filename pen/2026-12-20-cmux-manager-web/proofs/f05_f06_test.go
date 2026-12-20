package proofs

// Proof file for two of the audit's Medium findings, kept apart from harness_test.go so the
// original engagement file stays byte-identical to what was first published:
//
//	TestF05_CABundleErrorSwallowed      F-05  internal/auth/oidc.go:120-132
//	TestF06_APITokenRoleDefaultsToAdmin F-06  internal/auth/token.go:137-165, internal/auth/local.go:168-175

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// selfSignedCAPEM returns a syntactically valid one-certificate PEM, generated rather than
// hard-coded so the proof does not depend on a certificate that can expire.
func selfSignedCAPEM(t *testing.T) string {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          big.NewInt(7),
		Subject:               pkix.Name{CommonName: "cmxweb-proof-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, pub, priv)
	if err != nil {
		t.Fatalf("x509.CreateCertificate: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// TestF05_CABundleErrorSwallowed proves F-05: NewOIDCRP's doc comment promises that "an unreadable
// bundle is a construction error surfaced by New, not a silently weakened client", but the
// constructor has no error to surface (oidc.go:120 returns only *OIDCRP) and its body discards the
// one it gets (oidc.go:128, `if pool, err := caPool(cfg.CABundle); err == nil && pool != nil`).
//
// The observable consequence is that every CA-bundle failure mode other than "no bundle configured"
// leaves the token-exchange client on the *system* root pool — the exact configuration the type's own
// doc comment (oidc.go:20-27) rejects as making the issuer check decorative.
func TestF05_CABundleErrorSwallowed(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(good, []byte(selfSignedCAPEM(t)), 0o600); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	empty := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(empty, []byte("not a PEM block\n"), 0o600); err != nil {
		t.Fatalf("write empty bundle: %v", err)
	}
	missing := filepath.Join(dir, "missing.pem")

	base := func(bundle string) auth.OIDCConfig {
		return auth.OIDCConfig{
			Issuer:           "https://10.10.111.140",
			AuthorizationURL: "https://10.10.111.140/authorize",
			TokenURL:         "https://10.10.111.140/token",
			ClientID:         "cmux-manager-web",
			CABundle:         bundle,
		}
	}

	t.Run("readable bundle installs the pinned pool", func(t *testing.T) {
		rp := auth.NewOIDCRP(base(good))
		tr, ok := rp.Client().Transport.(*http.Transport)
		if !ok {
			t.Fatalf("Transport = %T, want *http.Transport (the pinned path)", rp.Client().Transport)
		}
		if tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil {
			t.Fatalf("TLSClientConfig = %+v, want a non-nil RootCAs (the mounted bundle)", tr.TLSClientConfig)
		}
		if tr.TLSClientConfig.MinVersion != tls.VersionTLS12 {
			t.Errorf("MinVersion = %d, want tls.VersionTLS12 (%d)", tr.TLSClientConfig.MinVersion, tls.VersionTLS12)
		}
	})

	// The two failure modes caPool can return (unreadable file, file with no certificates) both
	// produce err != nil, and both are dropped: the resulting client has Transport == nil, i.e.
	// http.DefaultTransport with the system root pool.
	for _, tc := range []struct{ name, bundle string }{
		{"unreadable bundle (caPool: read CA bundle: no such file)", missing},
		{"bundle with no certificates (caPool: contains no certificates)", empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp := auth.NewOIDCRP(base(tc.bundle))
			if rp.Client().Transport != nil {
				t.Fatalf("Transport = %T, want nil: with the pin dropped the client falls back to the "+
					"system pool, and NewOIDCRP returned no error to tell anyone", rp.Client().Transport)
			}
			if rp.Config().CABundle != tc.bundle {
				t.Fatalf("Config().CABundle = %q, want %q — the config still advertises a pin the client is not using",
					rp.Config().CABundle, tc.bundle)
			}
		})
	}

	// The same constructor with no bundle at all is the documented fallback, and it is
	// indistinguishable from the two error cases above: that is the finding. A caller cannot tell
	// "no pin configured" from "pin configured but unreadable" by inspecting the RP.
	t.Run("no bundle configured is indistinguishable from an unreadable one", func(t *testing.T) {
		bare := auth.NewOIDCRP(base(""))
		unreadable := auth.NewOIDCRP(base(missing))
		if (bare.Client().Transport == nil) != (unreadable.Client().Transport == nil) {
			t.Fatalf("configured-but-unreadable and unconfigured clients differ, contradicting the finding")
		}
		if bare.Config().CABundle == unreadable.Config().CABundle {
			t.Fatalf("expected the configs to differ (one names a bundle, one does not)")
		}
	})
}

// TestF06_APITokenRoleDefaultsToAdmin proves F-06 (CWE-1188, insecure default): a bearer token
// minted from the auth Secret is admin unless the Secret carries an explicit `admin-role`, and the
// shipped manifests never set that key (deploy/templates/10-config.yaml.tmpl:140-141 defines
// oidc-client-secret and admin-token only; deploy/plain-yaml/10-config.yaml:149-150 mirrors it).
// The same default is on the local-account path (local.go:168).
func TestF06_APITokenRoleDefaultsToAdmin(t *testing.T) {
	const rawToken = "cmxweb_0123456789abcdef0123456789abcdef"

	t.Run("no admin-role key → the token is admin", func(t *testing.T) {
		ts, err := auth.TokenStoreFromSecretData(map[string][]byte{
			"admin-token":    []byte(rawToken),
			"admin-username": []byte("svc-backup"),
		})
		if err != nil {
			t.Fatalf("TokenStoreFromSecretData: %v", err)
		}
		sub, err := ts.Lookup(t.Context(), rawToken)
		if err != nil {
			t.Fatalf("Lookup: %v", err)
		}
		if sub.Role != auth.RoleAdmin {
			t.Fatalf("role = %q, want %q — the default for an unspecified role", sub.Role, auth.RoleAdmin)
		}
		if sub.Credential != auth.KindToken {
			t.Errorf("credential = %q, want %q", sub.Credential, auth.KindToken)
		}
	})

	t.Run("an explicit read-only role is honoured (so the fix is a config line, not a code change)",
		func(t *testing.T) {
			ts, err := auth.TokenStoreFromSecretData(map[string][]byte{
				"admin-token":    []byte(rawToken),
				"admin-username": []byte("svc-backup"),
				"admin-role":     []byte("read-only"),
			})
			if err != nil {
				t.Fatalf("TokenStoreFromSecretData: %v", err)
			}
			sub, err := ts.Lookup(t.Context(), rawToken)
			if err != nil {
				t.Fatalf("Lookup: %v", err)
			}
			if sub.Role != auth.RoleReadOnly {
				t.Fatalf("role = %q, want %q", sub.Role, auth.RoleReadOnly)
			}
		})

	t.Run("the shipped Secret value is empty, so the bearer path is currently dark", func(t *testing.T) {
		// deploy/templates/10-config.yaml.tmpl:141 ships admin-token: "". An empty value is the
		// disabled path rather than an error — which is why F-06 is latent on the live box and not
		// actively exploitable today.
		ts, err := auth.TokenStoreFromSecretData(map[string][]byte{"admin-token": []byte("")})
		if err != nil {
			t.Fatalf("TokenStoreFromSecretData(empty): %v", err)
		}
		if _, err := ts.Lookup(t.Context(), rawToken); err == nil {
			t.Fatalf("Lookup against an empty store succeeded, want ErrUnauthenticated")
		}
	})

	t.Run("the local-account path carries the same default", func(t *testing.T) {
		// local.go:168-175: role := RoleAdmin unless the Secret sets admin-role.
		users, err := auth.LoadSecretData(map[string][]byte{
			"admin-username": []byte("ops"),
			"admin-password": []byte("not-a-real-password"),
		})
		if err != nil {
			t.Fatalf("LoadSecretData: %v", err)
		}
		if len(users) != 1 {
			t.Fatalf("len(users) = %d, want 1", len(users))
		}
		if users[0].Role != auth.RoleAdmin {
			t.Fatalf("role = %q, want %q", users[0].Role, auth.RoleAdmin)
		}
	})
}
