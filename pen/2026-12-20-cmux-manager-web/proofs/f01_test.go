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

// TestF01_OIDCIdTokenSignatureNotVerified proves that auth.OIDCRP.Verify
// (internal/auth/oidc.go:335-355) never checks the JWS signature, and that each of the three
// checks it does run is conditional on the claim being present — so a token that omits a claim
// skips the matching check instead of failing it.
//
// The signature segment is never read: every accepted token below carries the signature
// "Z2FyYmFnZQ" ("garbage"), which no RS256 key over this payload would produce.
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
		// The baseline: a well-formed token with a bogus signature is accepted → no sig check.
		{"RS256 header, garbage signature", hdrRS256, good, "Z2FyYmFnZQ", false},
		{"alg:none, empty signature", hdrNone, good, "", false},
		{"alg:HS256 header, garbage signature", map[string]any{"alg": "HS256", "typ": "JWT"}, good, "AAAA", false},
		// Each check is conditional: omit the claim and the check disappears.
		{"iss omitted → issuer check skipped", hdrRS256, without("iss"), "Z2FyYmFnZQ", false},
		{"exp omitted → expiry check skipped", hdrRS256, without("exp"), "Z2FyYmFnZQ", false},
		{"aud omitted → rejected (unlike iss/exp this check is gated on the config, not the claim)", hdrRS256, without("aud"), "Z2FyYmFnZQ", true},
		// The checks that do run when the claim is present.
		{"exp in the past → rejected", hdrRS256, with(map[string]any{"exp": past}), "Z2FyYmFnZQ", true},
		{"wrong iss → rejected", hdrRS256, with(map[string]any{"iss": "https://other.idp"}), "Z2FyYmFnZQ", true},
		{"wrong aud → rejected", hdrRS256, with(map[string]any{"aud": "some-other-client"}), "Z2FyYmFnZQ", true},
		{"empty sub → rejected", hdrRS256, with(map[string]any{"sub": ""}), "Z2FyYmFnZQ", true},
		// Structural: only the segment count is validated.
		{"two segments → rejected", hdrRS256, good, "", false}, // built below, see note
	}

	rp := auth.NewOIDCRP(auth.OIDCConfig{
		Issuer: "https://10.10.111.140", ClientID: "cmux-manager-web",
		AuthorizationURL: "https://10.10.111.140/authorize", TokenURL: "https://10.10.111.140/token",
	})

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

	// The audience check is gated on the *config* too: with ClientID empty, a token issued for a
	// different client validates. internal/auth/auth.go:296 builds NewOIDCRP(cfg.OIDC) for every
	// mode, and OIDCConfig.ClientID is only required by Validate() when OIDC is consulted — so this
	// is the shape a --auth=local deploy with a partial oidc block ends up with.
	t.Run("empty ClientID in config → any audience accepted", func(t *testing.T) {
		other := auth.NewOIDCRP(auth.OIDCConfig{Issuer: "https://10.10.111.140"})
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

// ————————————————————————— F-02 —————————————————————————

// TestF02_OpenRedirectAndAdminSessionFromUnsignedToken chains F-01 with the callback's unvalidated
// redirect (internal/api/login.go:36 → internal/api/login.go:89-95).
//
// The IdP stub answers POST /token with a forged, unsigned id_token whose groups claim says
// freeidp.admin. The attacker calls GET /login?returnTo=https://evil.example/steal (the SPA's only
// login link sends no returnTo — web/src/api/client.ts:267 — but any link, bookmark, or redirect
// from an earlier gated visit supplies it), then replays the callback URL with the code and state
// the attacker already holds. The router answers 302 with Location: the attacker's URL and sets
