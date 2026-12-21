// Package auth is the authentication and authorization surface: the route-group table that decides
// which gate a request passes, and the three credential paths behind it (OIDC, local credentials,
// API tokens).
//
// docs/api.md §2 models it on pgsql-insights' internal/api/auth.go: "a table of route groups, not
// one global middleware". The table lives in routes.go as data; the credential logic lives in
// oidc.go / local.go / token.go behind one Authenticator interface so a handler asks one question
// ("who is this request, and may it do this") without knowing which credential produced the answer.
//
// v1 scope: the OIDC RP is a stub with real signatures (docs/plan.md M2 — M3 fills bodies), local
// credentials read the Secret shape api.md §2.3 names, and tokens are verified against an injected
// source rather than a database (internal/store is v1.1).
package auth

import (
	"fmt"
	"strings"
)

// Mode is a credential policy for one route group — the value of --auth and --auth-metrics
// (docs/api.md §2.1).
type Mode string

const (
	// ModeOIDC accepts OIDC session cookies only.
	ModeOIDC Mode = "oidc"
	// ModeLocal accepts local credentials (the bcrypt Secret of api.md §2.3) and their tokens only.
	ModeLocal Mode = "local"
	// ModeBoth accepts either credential path — the value an operator runs once freeidp is up and
	// the bootstrap users still exist.
	ModeBoth Mode = "both"
	// ModeToken accepts API tokens only (deploy/plain-yaml/10-config.yaml lists it in
	// `auth.mode: oidc | local | token`, and docs/observability.md §1.2 names it as the hardened
	// --auth-metrics value: `--auth-metrics=token` with bearerTokenSecret: cmux-manager-web-auth).
	// It is api.md §2.4's policy expressed as a mode: no browser sessions, scripts only.
	ModeToken Mode = "token"
	// ModeOff disables the gate for the group. It is the only value that lets an unauthenticated
	// request through. It has always been the open group's and the metrics group's natural value;
	// the app group took it in WP50: an off app group serves the SPA unauthenticated, which is the
	// e2e profile that makes the login form fillable in a browser (docs/testing/matrix.md's G4) —
	// and the shape of a self-hosted install that fronts itself. A typo still cannot land here:
	// ParseMode's closed set above is the check that was ever guarding against that.
	ModeOff Mode = "off"
	// ModeNone is the spelling the Deployment uses for the metrics group
	// (deploy/plain-yaml/30-deployment.yaml passes --auth-metrics=none). It is an alias of ModeOff,
	// not a fifth policy: api.md §2.1's value set is oidc|local|both|off, and the manifest's `none`
	// is the same policy under the other word. Normalising it in ParseMode is what keeps contract 4
	// from being a CrashLoopBackOff.
	ModeNone Mode = "none"
)

// ParseMode normalises a flag value. Unknown values are an error rather than a default: api.md §2.1
// says "unset or invalid is a startup error — the default must be a real mode, never silently
// open", because a typo that silently opens the app group turns a deploy into an exposure.
func ParseMode(s string) (Mode, error) {
	switch Mode(strings.ToLower(strings.TrimSpace(s))) {
	case ModeOIDC:
		return ModeOIDC, nil
	case ModeLocal:
		return ModeLocal, nil
	case ModeToken:
		return ModeToken, nil
	case ModeBoth:
		return ModeBoth, nil
	case ModeOff:
		return ModeOff, nil
	case ModeNone:
		return ModeOff, nil
	default:
		return "", fmt.Errorf("auth: unknown mode %q (want oidc|local|token|both|off|none)", s)
	}
}

// MustParseMode is the flag-wiring form: it panics on an invalid value, which is what main.go wants
// before the server starts (a bad flag is a startup error, not a runtime one).
func MustParseMode(s string) Mode {
	m, err := ParseMode(s)
	if err != nil {
		panic(err)
	}
	return m
}

// ValidateFor rejects the one contradiction the value set can still express: a mode the group has no
// flag to carry. api.md §2.1's table gives the open group no flag at all — it is always off — so the
// open group is the only one that can refuse a mode. The app group accepts all six: off included,
// since WP50. "An app group set to off serves the SPA unauthenticated" was this function's refusal
// reason; WP50 turned it into the profile — the e2e harness's auth.mode: off server (the login form
// becomes fillable, docs/testing/matrix.md's G4) and a legitimate shape for a self-hosted install.
// Typos were never ValidateFor's job; ParseMode's closed set is what stops `lokal` from landing.
func ValidateFor(group Group, mode Mode) error {
	switch group {
	case GroupOpen:
		if mode != ModeOff {
			return fmt.Errorf("auth: group %s has no gate (api.md §2.1); mode %q is a contradiction", group, mode)
		}
		return nil
	case GroupMetrics:
		// Prometheus scrapes with no token (api.md §2.1), so the shipped value is off/none; oidc and
		// local are legal for a hardened install that fronts /metrics with a sidecar.
		return nil
	case GroupApp:
		// Every mode is legal: oidc|local|token|both gate the app, and off serves it open. The row
		// stays in the switch so the pair table in mode_test.go — open refuses everything but off,
		// metrics and app accept everything — reads as three deliberate answers, not two.
		return nil
	default:
		return fmt.Errorf("auth: unknown route group %q", group)
	}
}

// Accepts reports whether mode accepts a credential of kind k. A nil/zero credential is accepted
// only by ModeOff — that is the distinction between "no credentials required" and "credentials
// required and absent", which is what makes 401 vs 403 decidable (api.md §2.6).
func (m Mode) Accepts(k CredentialKind) bool {
	if m == ModeOff {
		return k == KindNone
	}
	switch k {
	case KindOIDC:
		return m == ModeOIDC || m == ModeBoth
	case KindLocal:
		return m == ModeLocal || m == ModeBoth
	case KindToken:
		// API tokens (api.md §2.4) exist for scripts in both single-source modes: a cluster running
		// --auth=oidc still needs Bearer access, or every scripted call has to hold a cookie jar.
		return true
	case KindNone:
		return false
	default:
		return false
	}
}
