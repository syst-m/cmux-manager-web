package auth

// mode_test.go — the credential policies of api.md §2.1 and which group each one is legal for.
//
// Two failure classes are what this pins. The first is a typo that silently opens the app group:
// ParseMode must reject unknown values rather than default, because "unset or invalid is a startup
// error" is auth's rule and a silently-open app group is an exposure, not a bug. The second is a
// policy bug rather than a typo — an app group set to off while the metrics group is gated — which is
// what ValidateFor exists to refuse.

import (
	"strings"
	"testing"
)

func TestParseModeAcceptedSet(t *testing.T) {
	// api.md §2.1's value set is oidc|local|both|off, plus `token` (observability.md §1.2's hardened
	// --auth-metrics value) and `none` as the Deployment's spelling of off.
	for _, tc := range []struct {
		in   string
		want Mode
	}{
		{"oidc", ModeOIDC},
		{"local", ModeLocal},
		{"token", ModeToken},
		{"both", ModeBoth},
		{"off", ModeOff},
		// ModeNone is an alias of ModeOff, not a fifth policy: deploy/plain-yaml/30-deployment.yaml
		// passes --auth-metrics=none and a strict parser would CrashLoopBackOff the pod.
		{"none", ModeOff},
		{"OIDC", ModeOIDC},
		{"Local", ModeLocal},
		{"  token\n", ModeToken},
		{"NONE", ModeOff},
		{"Off", ModeOff},
		{"Both", ModeBoth},
	} {
		got, err := ParseMode(tc.in)
		if err != nil {
			t.Errorf("ParseMode(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseModeRejectsEverythingElse(t *testing.T) {
	// Every one of these is a value that could plausibly be typed into a manifest. None may fall
	// through to a default: a parser that returns ModeOff for "opne" turns a typo into an open app.
	for _, in := range []string{
		"", " ", "\n", "open", "opne", "auto", "required", "session", "cookie", "basic",
		"oidc-token", "lokal", "rw", "admin", "TRUE", "1", "oidc|local", "offx", "nonono",
	} {
		got, err := ParseMode(in)
		if err == nil {
			t.Errorf("ParseMode(%q) = %q, want an error", in, got)
		}
	}
	// The error names the value and the accepted set, so a CrashLoopBackOff log line is actionable.
	_, err := ParseMode("opne")
	if err == nil || !strings.Contains(err.Error(), "opne") {
		t.Errorf("ParseMode(\"opne\") error = %v, want it to name the rejected value", err)
	}
	for _, want := range []string{"oidc", "local", "token", "both", "off", "none"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseMode error %q does not list %q among the valid modes", err, want)
		}
	}
}

func TestMustParseMode(t *testing.T) {
	// The flag-wiring form: valid returns, invalid panics (a bad flag is a startup error, not a
	// runtime one). A MustParseMode that returned a zero Mode on error would hand main an empty mode.
	if got := MustParseMode("oidc"); got != ModeOIDC {
		t.Errorf("MustParseMode(\"oidc\") = %q, want %q", got, ModeOIDC)
	}
	if got := MustParseMode("none"); got != ModeOff {
		t.Errorf("MustParseMode(\"none\") = %q, want %q", got, ModeOff)
	}
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Error("MustParseMode(\"bogus\") did not panic, want a startup panic")
			}
		}()
		if got := MustParseMode("bogus"); got != "" {
			t.Errorf("MustParseMode(\"bogus\") returned %q before panicking", got)
		}
	}()
}

func TestValidateForGroupModePairs(t *testing.T) {
	// The open group has no flag at all — it is always off — so any other mode there is a
	// contradiction. The app group accepts every mode (WP50 made off legal for it: the e2e
	// auth.mode: off profile). Metrics accepts anything.
	for _, tc := range []struct {
		group  Group
		mode   Mode
		wantOK bool
		why    string
	}{
		{GroupOpen, ModeOff, true, "the open group's only legal mode"},
		{GroupOpen, ModeNone, false, "none is ParseMode's alias; ValidateFor works on normalised modes"},
		{GroupOpen, ModeOIDC, false, "a gated open group is how a distroless pod fails its liveness probe"},
		{GroupOpen, ModeToken, false, "open means no credentials"},
		{GroupOpen, ModeBoth, false, "open means no credentials"},
		{GroupOpen, ModeLocal, false, "open means no credentials"},
		{GroupMetrics, ModeOff, true, "the shipped value: Prometheus scrapes with no token"},
		{GroupMetrics, ModeNone, true, "the Deployment's spelling"},
		{GroupMetrics, ModeOIDC, true, "a hardened install may front /metrics with a sidecar"},
		{GroupMetrics, ModeLocal, true, "same"},
		{GroupMetrics, ModeToken, true, "observability.md §1.2's hardened --auth-metrics"},
		{GroupMetrics, ModeBoth, true, "same"},
		{GroupApp, ModeOff, true, "WP50: off is the e2e profile — the SPA serves unauthenticated"},
		// The raw `none` spelling passes here for a second reason now: ValidateFor compares against
		// ModeOff, and ModeNone is a distinct value — but even after WP50 made app/off legal there is
		// no row that would refuse either spelling on the app group. New never hits this because
		// ParseMode normalises none→off first (see TestNewValidatesEveryModeAtStartup); the
		// asymmetry with the GroupOpen row above — which rejects ModeNone — predates WP50.
		{GroupApp, ModeNone, true, "ValidateFor sees the un-normalised alias; only ParseMode maps it to off"},
		{GroupApp, ModeOIDC, true, ""},
		{GroupApp, ModeLocal, true, ""},
		{GroupApp, ModeToken, true, ""},
		{GroupApp, ModeBoth, true, ""},
		{Group("orbit"), ModeOff, false, "an unknown group is not a gate anyone configured"},
		{Group(""), ModeOff, false, "an empty group name is not one of the three"},
	} {
		err := ValidateFor(tc.group, tc.mode)
		if tc.wantOK && err != nil {
			t.Errorf("ValidateFor(%q, %q) = %v, want nil (%s)", tc.group, tc.mode, err, tc.why)
		}
		if !tc.wantOK && err == nil {
			t.Errorf("ValidateFor(%q, %q) = nil, want an error (%s)", tc.group, tc.mode, tc.why)
		}
	}
	// The app/off pair is the one WP50 flipped, so it gets the explicit assertion the whole table
	// used to end on: app + off must be nil, and app + off/none must survive New end to end.
	if err := ValidateFor(GroupApp, ModeOff); err != nil {
		t.Errorf("ValidateFor(app, off) = %v, want nil since WP50", err)
	}
}

func TestModeAcceptsCredentialKinds(t *testing.T) {
	// The full grid. "A nil/zero credential is accepted only by ModeOff" is the line between "no
	// credentials required" and "credentials required and absent", which is what makes 401 vs 403
	// decidable (api.md §2.6).
	for _, tc := range []struct {
		mode Mode
		kind CredentialKind
		want bool
	}{
		{ModeOff, KindNone, true},
		{ModeOff, KindOIDC, false},
		{ModeOff, KindLocal, false},
		{ModeOff, KindToken, false},
		{ModeOff, CredentialKind(""), false},
		{ModeOff, CredentialKind("made-up"), false},

		{ModeOIDC, KindOIDC, true},
		{ModeOIDC, KindToken, true}, // api.md §2.4: a cluster on --auth=oidc still needs Bearer access
		{ModeOIDC, KindLocal, false},
		{ModeOIDC, KindNone, false},
		{ModeOIDC, CredentialKind(""), false},

		{ModeLocal, KindLocal, true},
		{ModeLocal, KindToken, true},
		{ModeLocal, KindOIDC, false},
		{ModeLocal, KindNone, false},

		{ModeBoth, KindOIDC, true},
		{ModeBoth, KindLocal, true},
		{ModeBoth, KindToken, true},
		{ModeBoth, KindNone, false},
		{ModeBoth, CredentialKind("made-up"), false},

		{ModeToken, KindToken, true},
		{ModeToken, KindOIDC, false},
		{ModeToken, KindLocal, false},
		{ModeToken, KindNone, false},
		{ModeToken, CredentialKind(""), false},

		// ModeNone reaches Accepts only if a caller skipped ParseMode: it is not ModeOff as a value,
		// so it falls through to the generic branch. Pinning it keeps the alias's scope documented —
		// normalisation happens in ParseMode, nowhere else.
		{ModeNone, KindToken, true},
		{ModeNone, KindNone, false},
		{ModeNone, KindOIDC, false},

		// The zero Mode behaves the same way: the `m == ModeOff` short-circuit only fires for the
		// literal "off", so an empty mode falls through to the generic branch and accepts a token.
		// Nothing constructs a Mode without ParseMode, but a zero-value Authenticator built by hand
		// would accept Bearer credentials, and that is worth knowing before it is called a bug.
		{Mode(""), KindToken, true},
		{Mode(""), KindNone, false},
		{Mode(""), KindOIDC, false},
		{Mode(""), KindLocal, false},
	} {
		if got := tc.mode.Accepts(tc.kind); got != tc.want {
			t.Errorf("Mode(%q).Accepts(%q) = %v, want %v", tc.mode, tc.kind, got, tc.want)
		}
	}
}
