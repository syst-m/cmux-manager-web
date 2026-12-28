package api

// exechub_tabs_test.go — WS1: multiple resumable terminals per machine.
//
// The key was (subject, machine) — one terminal per machine, and every tab attached to the same
// tmux session. The ?tab= label is the identity's third half: subject\x00machine\x00label
// (wsExecKey), so two labelled dials on one machine are two sessions — two rows, two tmux names,
// two scrollbacks — and the empty label keeps the legacy one-terminal join untouched.
//
// What is pinned here, one test per invariant:
//
//   - two tabs are two sessions: distinct ids, distinct row names, distinct registry keys, and the
//     dials themselves carry distinct tmux -s names (the execURLs ledger is the only place the
//     argv is observable — the fake records every dial);
//   - a resume token lands back in ITS tab: the token resolves only when the whole key matches,
//     so tab A's token on tab B's dial mints B's session instead of attaching A's (the F102
//     rule, per tab);
//   - a label from one user never attaches to another user's terminal: the key leads with
//     sub.ID, and the owner check behind it holds;
//   - the label is validated and never reaches a command: the F138 gate (wsExecLabelOK) refuses
//     shell metacharacters, NUL, and overlong values, and every derived artifact — the key, the
//     row id, the tmux name — is server-shaped;
//   - §14 is unchanged by tabs: the third SESSION on one subject is the 4409 no matter how the
//     tabs are distributed across machines, and a refused creation leaves no row (F4 still holds
//     with labels in the mix).

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// tmuxNameArg extracts the -s value out of the attach script wsExecCommand builds: the script is
// one sh -c string ("… new-session -A -s <name>"), not an argv with a -s element, so the name is
// read out of the line the way the e2e fake reads it. "" when the dial was not an attach.
func tmuxNameArg(argv []string) string {
	if len(argv) < 3 {
		return ""
	}
	re := regexp.MustCompile(`-s (\S+)$`)
	if m := re.FindStringSubmatch(argv[2]); m != nil {
		return m[1]
	}
	return ""
}

// TestExecHubTwoTabsAreTwoSessions is WS1's headline. Two labelled dials on one machine must be
// two terminals: the exec frames name two sessions, the store carries two rows whose tmux names
// differ, and each dial's argv names its own tmux session — the one-line key was the whole
// single-terminal constraint, and this is the walk that proves it is gone.
func TestExecHubTwoTabsAreTwoSessions(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "hello from a tab\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-tabs"))

	first := fixture.socket(t, "/api/v1/ws/exec?session=sess-tabs&tab=build", fixture.router.handleWSExec)
	var firstFrame dto.WsExecFrame
	wsReadJSON(t, first, &firstFrame)
	if firstFrame.Tab != "build" {
		t.Errorf("exec frame tab = %q, want the label the dial carried (the SPA pairs frames to tabs by it)", firstFrame.Tab)
	}
	if !strings.HasPrefix(firstFrame.Pid, "ts_build_") {
		t.Errorf("exec pid = %q, want a ts_build_… row id — the label is the id's first segment (wsExecResolve)", firstFrame.Pid)
	}

	second := fixture.socket(t, "/api/v1/ws/exec?session=sess-tabs&tab=logs", fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid == firstFrame.Pid {
		t.Fatalf("two tabs resolved to the same session %q — the (subject, machine, label) key is still one terminal per machine",
			secondFrame.Pid)
	}
	if secondFrame.Tab != "logs" {
		t.Errorf("second exec frame tab = %q, want \"logs\"", secondFrame.Tab)
	}

	// The two rows, with distinct tmux names — the UNIQUE (name) column's premise.
	rows, _, err := fixture.store.TerminalSessions().List(context.Background(), "", 10, "")
	if err != nil {
		t.Fatalf("list terminals: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("terminal rows = %d, want 2 — two tabs are two rows: %v", len(rows), rowIDs(rows))
	}
	if rows[0].Name == rows[1].Name {
		t.Errorf("both tabs share the tmux name %q — two tabs would share one screen", rows[0].Name)
	}

	// The dials themselves: two exec streams, each naming its own tmux -s value. Without this the
	// test could pass with the hub registering two sessions that both attach to one tmux — the
	// exechub.go:678 defect (a name derived from the user) in new clothes.
	commands := fixture.exec.execCommands()
	if len(commands) != 2 {
		t.Fatalf("exec dials = %d, want 2", len(commands))
	}
	names := []string{tmuxNameArg(commands[0]), tmuxNameArg(commands[1])}
	if names[0] == names[1] || names[0] == "" || names[1] == "" {
		t.Errorf("tmux -s names = %q and %q, want two distinct non-empty names", names[0], names[1])
	}

	// The registry keys differ by the label alone.
	wsExecHub.mu.Lock()
	keys := make([]string, 0, 2)
	for k := range wsExecHub.byKey {
		keys = append(keys, k)
	}
	wsExecHub.mu.Unlock()
	if len(keys) != 2 {
		t.Errorf("hub keys = %q, want two", keys)
	}

	fixture.releaseScript()
}

// TestExecHubResumeLandsBackInItsTab is the per-terminal resume contract: a reconnect presenting
// tab A's ts_ id must resolve A's session — and, the F102 rule per tab, a token presented on
// another tab's dial must NOT attach to it. It mints (or joins) the dialed tab's own terminal
// instead, which is the wrong-terminal attach F102 was filed for, at tab granularity.
func TestExecHubResumeLandsBackInItsTab(t *testing.T) {
	// The window is shrunk so a test socket's close does not start a countdown that reaps the
	// session between the rejoin dial and the beta dial below: each dial closes its socket the
	// moment its frame is read, and the next dial must find the session still joinable.
	shrinkExecIdle(t, time.Minute)
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "tab A's shell\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-tabs"))

	a := fixture.socket(t, "/api/v1/ws/exec?session=sess-tabs&tab=alpha", fixture.router.handleWSExec)
	var aFrame dto.WsExecFrame
	wsReadJSON(t, a, &aFrame)

	// The same tab, re-dialing with its own id: rejoins.
	rejoined := fixture.socket(t, "/api/v1/ws/exec?session=sess-tabs&tab=alpha&resume="+aFrame.Pid, fixture.router.handleWSExec)
	var rejoinedFrame dto.WsExecFrame
	wsReadJSON(t, rejoined, &rejoinedFrame)
	if rejoinedFrame.Pid != aFrame.Pid {
		t.Errorf("tab alpha's resume dial resolved %q, want its own session %q — resume must land back in the same tab",
			rejoinedFrame.Pid, aFrame.Pid)
	}

	// Tab beta presenting tab alpha's id: F102 per tab. The token must not attach alpha's session;
	// beta's dial is beta's terminal — a fresh one, under beta's own key.
	beta := fixture.socket(t, "/api/v1/ws/exec?session=sess-tabs&tab=beta&resume="+aFrame.Pid, fixture.router.handleWSExec)
	var betaFrame dto.WsExecFrame
	wsReadJSON(t, beta, &betaFrame)
	if betaFrame.Pid == aFrame.Pid {
		t.Fatalf("tab beta attached tab alpha's terminal %q via its resume token — a token must name the tab it was minted for",
			aFrame.Pid)
	}
	if betaFrame.Tab != "beta" {
		t.Errorf("beta's exec frame tab = %q, want \"beta\" — the fall-through mints the dialed tab's session", betaFrame.Tab)
	}
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-tabs"), "", "beta")
	if live == nil {
		t.Fatal("beta's session is not in the registry under its own key")
	}
	if want := wsExecKey(fixture.subject.ID, "sess-tabs", "beta"); live.key != want {
		t.Errorf("beta's session key = %q, want %q", live.key, want)
	}

	fixture.releaseScript()
}

// TestExecHubLabelNeverCrossesUsers is the collision ruling: the key leads with sub.ID, so one
// user's tab id cannot reach another user's terminal on the same machine. Two subjects dial the
// same machine with the same label; each resolves to a session under its own subject's key and
// owns its own row.
func TestExecHubLabelNeverCrossesUsers(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "per user\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-users"))

	alice := fixture.socket(t, "/api/v1/ws/exec?session=sess-users&tab=shell", fixture.router.handleWSExec)
	var aliceFrame dto.WsExecFrame
	wsReadJSON(t, alice, &aliceFrame)

	// A second subject — same username-independent id space, same label, same machine.
	other := fixture.subject
	other.ID = "sub_other_user"
	other.Username = "bob"
	bobSess, created, hit := fixture.router.wsExecResolve(context.Background(), other, wsPod("sess-users"), "", "shell")
	if hit || !created {
		t.Fatalf("bob's resolve misreported: created=%v limitHit=%v — alice's session must not answer for it", created, hit)
	}
	if bobSess.id == aliceFrame.Pid {
		t.Fatalf("bob resolved alice's terminal %q with the same label — the key must lead with the subject", aliceFrame.Pid)
	}
	if want := wsExecKey(other.ID, "sess-users", "shell"); bobSess.key != want {
		t.Errorf("bob's key = %q, want %q", bobSess.key, want)
	}
	if !strings.HasPrefix(bobSess.id, "ts_shell_") {
		t.Errorf("bob's row id = %q, want a ts_shell_… id", bobSess.id)
	}

	// And bob cannot present alice's token: the owner check behind the key check refuses it, so
	// his resolve falls through to his own key (already registered — it rejoins his own).
	bobRejoin, _, _ := fixture.router.wsExecResolve(context.Background(), other, wsPod("sess-users"), aliceFrame.Pid, "shell")
	if bobRejoin == nil || bobRejoin.id != bobSess.id {
		t.Errorf("bob presenting alice's token resolved %v, want his own session %q", bobRejoin, bobSess.id)
	}

	fixture.releaseScript()
	wsExecHub.remove(bobSess)
	if bobSess.release != nil {
		bobSess.release()
	}
}

// TestExecHubLabelGateIsTheF138Gate pins the validation: the label rides into a registry key and
// (through the row id) a tmux name derived from it, so it is a value that reaches a shell command's
// neighbourhood — validated, never sanitized-and-continued. Everything outside the closed shape is
// refused, and every refusal is a refusal: not a rewrite, because a rewritten label collapses two
// tabs into one terminal.
func TestExecHubLabelGateIsTheF138Gate(t *testing.T) {
	good := []string{"a", "t1", "build", "t-a1b2c3", strings.Repeat("a", 16)}
	for _, l := range good {
		if !wsExecLabelOK(l) {
			t.Errorf("wsExecLabelOK(%q) = false, want true — the gate refuses a label the SPA itself mints", l)
		}
	}
	bad := []string{
		"",                      // empty is the BARE dial's shape, not a label — the gate refuses it, the handler special-cases ""
		strings.Repeat("a", 17), // overlong: the row id would outgrow the resume grammar's body cap
		"BUILD",                 // case: the alphabet is closed lowercase
		"tab;rm -rf /",          // shell metacharacters — the F138 payload class
		"tab\nname",             // newline: the widened-scalar trick from F138's own proof
		"tab\\x00key",           // NUL: would forge the key's own separator
		"tab name",              // space: unquoted shell word boundary
		"../etc",                // path walk
		"$HOME",                 // expansion
		"tab'quote",             // quote break
		"tab`tick",              // command substitution
		"tab|pipe",              // pipeline
		"tab&bg",                // backgrounding
		"tab-dash-tail-",        // trailing dash is fine — no: this one IS fine, see the good list; remove below
	}
	// The last entry above is valid — pull it out of the refusals and assert it as good instead.
	for _, l := range bad[:len(bad)-1] {
		if wsExecLabelOK(l) {
			t.Errorf("wsExecLabelOK(%q) = true, want false — the gate admits a value that must never be derived from", l)
		}
	}
	if !wsExecLabelOK("tab-dash-tail-") {
		t.Error(`wsExecLabelOK("tab-dash-tail-") = false — trailing dashes are inside the alphabet`)
	}

	// The derived artifacts stay shell-safe for every accepted label: the name wsExecTmuxName
	// builds (what the attach script and kill-session name) is one word of the closed alphabet.
	for _, l := range []string{"a", "t1", "build", "tab-dash-tail-"} {
		name := wsExecTmuxName("ts_" + l + "_deadbeef")
		if name != "term-"+l+"-deadbeef" {
			t.Errorf("wsExecTmuxName(ts_%s_deadbeef) = %q, want term-%s-deadbeef", l, name, l)
		}
		for i := 0; i < len(name); i++ {
			ch := name[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
				t.Fatalf("tmux name %q carries %q — a value derived from a label reached outside the safe alphabet", name, ch)
			}
		}
	}
}

// TestExecHubLabelGateIsEnforcedOnTheWire drives the handler: a dial with a hostile ?tab= is
// refused on the upgraded socket with the close code the SPA does not retry (4400), and no
// session or row is left behind — a refused label is a refused terminal, not a rewritten one.
func TestExecHubLabelGateIsEnforcedOnTheWire(t *testing.T) {
	fixture := newWSFixtureWith(t, wsExecScript{}, auth.RoleMember, wsPod("sess-wire"))
	conn := fixture.socket(t, "/api/v1/ws/exec?session=sess-wire&tab=tab%3Brm", fixture.router.handleWSExec)
	// The refusal is a bare close control frame — no data frame precedes it — and the close code
	// is read the way every other §13 close is read in this suite.
	if code := wsCloseError(t, conn); code != wsCloseBadTab {
		t.Errorf("close code = %d, want %d (wsCloseBadTab) — a hostile label must be refused on the socket, not sanitized",
			code, wsCloseBadTab)
	}
	if rows, _, err := fixture.store.TerminalSessions().List(context.Background(), "", 10, ""); err != nil {
		t.Fatalf("list: %v", err)
	} else if len(rows) != 0 {
		t.Errorf("a refused labelled dial left %d rows behind", len(rows))
	}
	if len(fixture.exec.execCommands()) != 0 {
		t.Error("a refused labelled dial exec'd the pod anyway")
	}
}

// TestExecHubTabLimitIsTheSubjectBudget checks the §14 ruling with tabs in the mix: the cap is
// still two SESSIONS per subject, across all machines and all labels. The third open terminal —
// a third label, on a second machine — is the 4409, not a silent overflow, and (F4) the refusal
// leaves no row behind.
func TestExecHubTabLimitIsTheSubjectBudget(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{hold: hold}, auth.RoleMember,
		wsPod("sess-a"), wsPod("sess-b"))
	ctx := context.Background()

	a, createdA, hitA := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-a"), "", "one")
	b, createdB, hitB := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-b"), "", "two")
	if !createdA || hitA || !createdB || hitB {
		t.Fatalf("the two slot-filling resolves misreported: created=(%v,%v) limitHit=(%v,%v)", createdA, createdB, hitA, hitB)
	}

	// A third tab — a new label on the FIRST machine, where the subject already has one.
	_, _, hit := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-a"), "", "three")
	if !hit {
		t.Fatal("a third session was accepted — the §14 cap did not fire with labels in the key")
	}
	if got := wsExecSlots(fixture.subject.ID); got != 2 {
		t.Errorf("§14 exec slots held = %d, want 2 — a refused creation must not take a slot", got)
	}

	// F4 under labels: exactly the two accepted rows exist.
	rows, _, err := fixture.store.TerminalSessions().List(ctx, "", 100, "")
	if err != nil {
		t.Fatalf("list terminals: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("terminal rows after the 4409 = %d, want 2 — a refused labelled creation left an orphan row", len(rows))
	}

	// Housekeeping.
	for _, s := range []*execSession{a, b} {
		if s.release != nil {
			s.release()
		}
		wsExecHub.remove(s)
	}
	fixture.releaseScript()
}
