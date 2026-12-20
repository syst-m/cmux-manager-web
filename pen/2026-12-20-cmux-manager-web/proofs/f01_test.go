// File f01_test.go holds the proof for finding F-01, split out from harness_test.go so
// that fixing F-01 can update this proof without moving every other finding's proof with
// it. The shared helpers it uses (jwt, do, mustRouter, adminToken, ns) stay in
// harness_test.go and remain package-visible.
package proofs

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// TestF01_OIDCIdTokenSignatureNotVerified proves what auth.OIDCRP.Verify enforces. At the audit
// it proved the pre-remediation shape: no signature check at all, and each claim check conditional
// on the claim being present — a token that omitted a claim skipped the matching check instead of
// failing it. WP27's interim fix flipped the proof to assert the fixed behaviour: `alg` must be
// RS256 or ES256 (the HS256/none downgrade pair is rejected), `iss`/`exp`/`sub` are mandatory
// claims, and an empty signature segment is rejected outright.
//
// One row still accepts: the RS256 baseline under the garbage signature "Z2FyYmFnZQ". The
// signature is not yet verified against the JWKS — M3 adds the key fetch — so a correctly shaped
// token with a wrong-but-allowlisted signature still passes. That residual is F-01's M3 half and
// is named in the WP27 report.
func TestF01_OIDCIdTokenSignatureNotVerified(t *testing.T) {
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()
	hdrNone := map[string]any{"alg": "none", "typ": "JWT"}
	hdrRS256 := map[string]any{"alg": "RS256", "typ": "JWT", "kid": "key-1"}
	good := map[string]any{
		"iss": "https://10.10.111.140", "aud": "cmux-manager-web", "sub": "u-1",
		"email": "u@example", "name": "U", "groups": []string{"freeidp.admin"}, "exp": future,
	}
	with := func(kv map[string]any) map[string]any {
		m := map[string]any{}
		for k, v := range good {
			m[k] = v
		}
		for k, v := range kv {
			m[k] = v
		}
		return m
	}
	without := func(keys ...string) map[string]any {
		m := map[string]any{}
		for k, v := range good {
			skip := false
			for _, k2 := range keys {
				if k == k2 {
					skip = true
				}
			}
			if !skip {
				m[k] = v
			}
		}
		return m
	}

	cases := []struct {
		name    string
		hdr     map[string]any
		claims  map[string]any
		sig     string
		wantErr bool
	}{
		// The baseline: a well-formed token with a bogus signature is accepted — signature
		// verification is the M3 half of F-01, and this row is the documented residual.
		{"RS256 header, garbage signature", hdrRS256, good, "Z2FyYmFnZQ", false},
		// WP27/F-01: the downgrade pair flips to rejected.
		{"alg:none, empty signature", hdrNone, good, "", true},
		{"alg:HS256 header, garbage signature", map[string]any{"alg": "HS256", "typ": "JWT"}, good, "AAAA", true},
		// WP27/F-01: iss/exp/sub are mandatory — omitting a claim fails it.
		{"iss omitted → rejected (mandatory claim)", hdrRS256, without("iss"), "Z2FyYmFnZQ", true},
		{"exp omitted → rejected (mandatory claim)", hdrRS256, without("exp"), "Z2FyYmFnZQ", true},
		{"aud omitted → rejected (checked whenever client_id is configured)", hdrRS256, without("aud"), "Z2FyYmFnZQ", true},
		// The checks that do run when the claim is present.
		{"exp in the past → rejected", hdrRS256, with(map[string]any{"exp": past}), "Z2FyYmFnZQ", true},
		{"wrong iss → rejected", hdrRS256, with(map[string]any{"iss": "https://other.idp"}), "Z2FyYmFnZQ", true},
		{"wrong aud → rejected", hdrRS256, with(map[string]any{"aud": "some-other-client"}), "Z2FyYmFnZQ", true},
		{"empty sub → rejected", hdrRS256, with(map[string]any{"sub": ""}), "Z2FyYmFnZQ", true},
		// Structural: only the segment count is validated.
		{"two segments → rejected", hdrRS256, good, "", false}, // built below, see note
	}

	rp, err := auth.NewOIDCRP(auth.OIDCConfig{
		Issuer: "https://10.10.111.140", ClientID: "cmux-manager-web",
		AuthorizationURL: "https://10.10.111.140/authorize", TokenURL: "https://10.10.111.140/token",
	})
	if err != nil {
		t.Fatalf("auth.NewOIDCRP: %v", err)
	}

	for _, tc := range cases {
		if tc.name == "two segments → rejected" {
			continue // handled separately: jwt() always emits three segments
		}
		t.Run(tc.name, func(t *testing.T) {
			tok := jwt(t, tc.hdr, tc.claims, tc.sig)
			claims, err := rp.Verify(context.Background(), tok)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("want Verify(%s…) to fail, got claims %+v", tc.hdr["alg"], claims)
				}
				return
			}
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if claims.Subject != "u-1" {
				t.Fatalf("sub = %q, want u-1", claims.Subject)
			}
			if auth.RoleFromGroups(claims.Groups) != auth.RoleAdmin {
				t.Fatalf("groups %v → role %q, want admin", claims.Groups, auth.RoleFromGroups(claims.Groups))
			}
		})
	}

	t.Run("two segments → rejected", func(t *testing.T) {
		hb := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
		pb := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"u"}`))
		if _, err := rp.Verify(context.Background(), hb+"."+pb); err == nil {
			t.Fatal("want a 2-segment token to be rejected")
		}
	})

	// The audience check stays gated on the *config* after the fix: with ClientID empty, a token
	// issued for a different client validates. That gate is deliberate — a deploy that never
	// consults OIDC (auth.go builds NewOIDCRP(cfg.OIDC) for every mode) must not fail construction
	// or verification over a partial oidc block — and this sub-test pins that it survived F-01.
	t.Run("empty ClientID in config → any audience accepted", func(t *testing.T) {
		other, err := auth.NewOIDCRP(auth.OIDCConfig{Issuer: "https://10.10.111.140"})
		if err != nil {
			t.Fatalf("auth.NewOIDCRP: %v", err)
		}
		tok := jwt(t, hdrRS256, map[string]any{
			"iss": "https://10.10.111.140", "aud": "a-different-client", "sub": "u-2",
			"exp": future,
		}, "Z2FyYmFnZQ")
		if _, err := other.Verify(context.Background(), tok); err != nil {
			t.Fatalf("Verify with empty ClientID: %v", err)
		}
	})

	// The four-group vocabulary the role mapping accepts, so a forged groups claim is the privilege
	// lever once the token is unsigned.
	t.Run("groups→role mapping", func(t *testing.T) {
		for _, g := range []string{"freeidp.admin", "admin", "FREEIDP.Admin"} {
			if got := auth.RoleFromGroups([]string{g}); got != auth.RoleAdmin {
				t.Errorf("RoleFromGroups([%q]) = %q, want admin", g, got)
			}
		}
		if got := auth.RoleFromGroups([]string{"dev", "everyone"}); got != auth.RoleReadOnly {
			t.Errorf("RoleFromGroups([dev everyone]) = %q, want read-only", got)
		}
	})
}

// The F-02 proof — TestF02_OpenRedirectAndAdminSessionFromUnsignedToken — lives in
// harness_test.go with the rest of the HTTP-surface findings; it was split out of this file's
// neighbour comment during the 8ae17c2 split and its full doc comment travels with the test.
