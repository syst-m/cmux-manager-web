package proofs

// Proof file for two of the audit's Medium findings, kept apart from harness_test.go by the
// engagement's file split (commit 8ae17c2). The function names are the audit's original ones so
// report.md's citations still resolve; after the WP27 remediation each proof asserts the FIXED
// behaviour the comments narrate:
//
//	TestF05_CABundleErrorSwallowed      F-05  NewOIDCRP returns (*OIDCRP, error); an unreadable
//	                                         CA bundle is a construction error, not a system pool
//	TestF06_APITokenRoleDefaultsToAdmin F-06  unset admin-role means read-only, and the manifests
//	                                         carry admin-role: admin explicitly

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

// TestF05_CABundleErrorSwallowed proves F-05 (the name is the audit's: the constructor used to
// swallow the caPool error). At the audit the constructor returned only *OIDCRP and discarded the
// one error it had, so every CA-bundle failure mode other than "no bundle configured" left the
// token-exchange client on the *system* root pool — the configuration the type's own doc comment
// rejects as making the issuer check decorative.
//
// WP27's fix changed the signature: NewOIDCRP now returns (*OIDCRP, error), and an unreadable
// bundle is a construction error. The proof inverts accordingly — the two failure modes return a
// nil RP and an error, "no bundle" stays the silent (nil, nil) fallback, and the audit's
// indistinguishability finding becomes the assertion that the two cases are finally told apart.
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
		rp, err := auth.NewOIDCRP(base(good))
		if err != nil {
			t.Fatalf("NewOIDCRP: %v", err)
		}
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
	// produce err != nil — and both are now surfaced: the constructor returns nil, err.
	for _, tc := range []struct{ name, bundle string }{
		{"unreadable bundle (caPool: read CA bundle: no such file)", missing},
		{"bundle with no certificates (caPool: contains no certificates)", empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp, err := auth.NewOIDCRP(base(tc.bundle))
			if err == nil {
				t.Fatalf("NewOIDCRP(%s) returned no error, want the construction error — the swallow is back", tc.bundle)
			}
			if rp != nil {
				t.Fatalf("NewOIDCRP returned rp %+v alongside the error; want nil so the caller cannot hold a "+
					"half-built RP that claims a pin it never loaded", rp)
			}
		})
	}

	// The same constructor with no bundle at all is the documented fallback: (nil, nil), no pin,
	// system pool. Where the audit found it *indistinguishable* from an unreadable bundle is now
	// the assertion that the two cases are told apart — error versus no error.
	t.Run("no bundle configured is distinguishable from an unreadable one", func(t *testing.T) {
		bare, err := auth.NewOIDCRP(base(""))
		if err != nil {
			t.Fatalf("NewOIDCRP(no bundle): %v, want the (nil, nil) fallback", err)
		}
		if bare.Client().Transport != nil {
			t.Fatalf("Transport = %T, want nil: no pin configured means the system pool", bare.Client().Transport)
		}
		unreadable, err := auth.NewOIDCRP(base(missing))
		if err == nil {
			t.Fatalf("NewOIDCRP(unreadable bundle): err = nil, want the construction error")
		}
		if unreadable != nil {
			t.Fatalf("unreadable pin returned a non-nil RP alongside the error")
		}
	})
}

// TestF06_APITokenRoleDefaultsToAdmin proves F-06 (CWE-1188, insecure default). At the audit a
// bearer token minted from the auth Secret was admin unless the Secret carried an explicit
// `admin-role` — and the shipped manifests never set that key, so every caller of a leaked
// admin-token was an admin. WP27's fix inverted the default on both paths that build the credential
// from the Secret (token.go and local.go now start at `role := RoleReadOnly`), and the templates
// set `admin-role: admin` explicitly so the live deploy keeps its behaviour.
func TestF06_APITokenRoleDefaultsToAdmin(t *testing.T) {
	const rawToken = "cmxweb_0123456789abcdef0123456789abcdef"

	t.Run("no admin-role key → the token is read-only", func(t *testing.T) {
		// The flip: unset admin-role means read-only, not admin. Least privilege is the default.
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
		if sub.Role != auth.RoleReadOnly {
			t.Fatalf("role = %q, want %q — an unspecified role must no longer be admin", sub.Role, auth.RoleReadOnly)
		}
		if sub.Credential != auth.KindToken {
			t.Errorf("credential = %q, want %q", sub.Credential, auth.KindToken)
		}
	})

	t.Run("an explicit role is honoured, so the fix is a default and not a straitjacket", func(t *testing.T) {
		// Both directions: the deployed manifests set admin-role: admin to keep the live box an
		// admin, and an operator who wants the old read-only posture can still say so explicitly.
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
		adminTS, err := auth.TokenStoreFromSecretData(map[string][]byte{
			"admin-token":    []byte(rawToken),
			"admin-username": []byte("svc-backup"),
			"admin-role":     []byte("admin"),
		})
		if err != nil {
			t.Fatalf("TokenStoreFromSecretData(admin-role: admin): %v", err)
		}
		adminSub, err := adminTS.Lookup(t.Context(), rawToken)
		if err != nil {
			t.Fatalf("Lookup: %v", err)
		}
		if adminSub.Role != auth.RoleAdmin {
			t.Fatalf("role with admin-role: admin = %q, want %q", adminSub.Role, auth.RoleAdmin)
		}
	})

	t.Run("the shipped Secret value is empty, so the bearer path is currently dark", func(t *testing.T) {
		// The template ships admin-token: "" until an operator sets it. An empty value is the
		// disabled path rather than an error — which is why F-06 was latent on the live box and
		// not actively exploitable at the audit.
		ts, err := auth.TokenStoreFromSecretData(map[string][]byte{"admin-token": []byte("")})
		if err != nil {
			t.Fatalf("TokenStoreFromSecretData(empty): %v", err)
		}
		if _, err := ts.Lookup(t.Context(), rawToken); err == nil {
			t.Fatalf("Lookup against an empty store succeeded, want ErrUnauthenticated")
		}
	})

	t.Run("the local-account path carries the same default", func(t *testing.T) {
		// The flat-pair path of the auth Secret, fixed on the same day: role starts at read-only
		// and admin-role lifts it.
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
		if users[0].Role != auth.RoleReadOnly {
			t.Fatalf("role = %q, want %q", users[0].Role, auth.RoleReadOnly)
		}
		admins, err := auth.LoadSecretData(map[string][]byte{
			"admin-username": []byte("ops"),
			"admin-password": []byte("not-a-real-password"),
			"admin-role":     []byte("admin"),
		})
		if err != nil {
			t.Fatalf("LoadSecretData(admin-role: admin): %v", err)
		}
		if len(admins) != 1 || admins[0].Role != auth.RoleAdmin {
			t.Fatalf("role with admin-role: admin = %+v, want admin", admins)
		}
	})
}
