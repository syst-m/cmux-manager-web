package api

// exechub_test.go — M10's exec hub, pinned at the two properties the hub exists for.
//
// WP29's tests (ws_test.go) own the §13.3 protocol over one socket: the exec frame, resize, exit,
// the audit rows. These own what M10 added on top — that a session is a thing with N viewers, and
// that its identity is the store row, not the socket:
//
//   - two sockets on one (subject, machine) see the same output: one pump fans the session's Stdout
//     to every attached conn, and a fan that reaches only one of them fails here;
//   - the pid an exec frame carries is the ts_ terminal-session row's id — M7's table read from the
//     API for the first time — and it survives a reconnect, because the row outlives the socket.
//
// The fixture is ws_test.go's: same fake executor, same hold channel, same subject. The hold
// channel is what makes the fan testable — the shell prints exactly once, after both sockets are
// attached, and both must see it.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// TestExecHubTwoSocketsSeeTheSameOutput opens two sockets on one subject + machine and lets the
// shell print once. Both must resolve to the same session (one tmux, one stream — not two dials)
// and both must receive the same bytes: the single fan is the entire 1:N claim.
func TestExecHubTwoSocketsSeeTheSameOutput(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{
		output: "bytes for every viewer\r\n",
		hold:   hold,
	}, auth.RoleMember, wsPod("sess-one"))
	path := "/api/v1/ws/exec?session=sess-one"

	first := fixture.socket(t, path, fixture.router.handleWSExec)
	var firstFrame dto.WsExecFrame
	wsReadJSON(t, first, &firstFrame)

	// The second tab: it must rejoin the running session rather than dial a second terminal.
	second := fixture.socket(t, path, fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid != firstFrame.Pid {
		t.Errorf("second socket resolved to session %q, want the same session %q — two sockets on one session must be one terminal",
			secondFrame.Pid, firstFrame.Pid)
	}

	// The shell prints once, after both sockets are attached. The fan must deliver it to both.
	fixture.releaseScript()

	messageType, body := wsRead(t, first)
	if messageType != websocket.BinaryMessage || string(body) != "bytes for every viewer\r\n" {
		t.Errorf("first socket got (%d, %q), want binary %q", messageType, body, "bytes for every viewer\r\n")
	}
	messageType, body = wsRead(t, second)
	if messageType != websocket.BinaryMessage || string(body) != "bytes for every viewer\r\n" {
		t.Errorf("second socket got (%d, %q), want binary %q — a fan reaching one socket is the 1:1 pipe back",
			messageType, body, "bytes for every viewer\r\n")
	}

	// The shell exits; the end reaches both viewers too.
	var exit1, exit2 dto.WsExitFrame
	wsReadJSON(t, first, &exit1)
	wsReadJSON(t, second, &exit2)
	if exit1.ExitCode != 0 || exit2.ExitCode != 0 {
		t.Errorf("exit frames = %+v and %+v, want exitCode 0 on both", exit1, exit2)
	}
}

// TestExecHubPidIsTheTerminalSessionRowId pins the pid's provenance: it is the id of the
// store.TerminalSessions() row the session minted at creation — the terminal registry M7 built —
// and the row is readable back. Then the dropped socket's reconnect: the rejoined socket must
// print the same pid, because a reconnect swaps sockets, never the session's identity.
func TestExecHubPidIsTheTerminalSessionRowId(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{
		output: "hello\r\n",
		hold:   hold,
	}, auth.RoleMember, wsPod("sess-one"))
	path := "/api/v1/ws/exec?session=sess-one"

	first := fixture.socket(t, path, fixture.router.handleWSExec)
	var firstFrame dto.WsExecFrame
	wsReadJSON(t, first, &firstFrame)
	if !strings.HasPrefix(firstFrame.Pid, "ts_") {
		t.Errorf("exec pid = %q, want a ts_ terminal-session row id (pods/exec reports no process id, so the row stands in)",
			firstFrame.Pid)
	}

	// The row behind the pid: the terminal's record, written when the session was created.
	row, err := fixture.store.TerminalSessions().Get(context.Background(), firstFrame.Pid)
	if err != nil {
		t.Fatalf("TerminalSessions().Get(%q): %v", firstFrame.Pid, err)
	}
	if !strings.HasPrefix(row.Name, "term-") || row.Machine != "sess-one" ||
		row.Owner != "tester" || row.Socket != "cmux-tester" {
		t.Errorf("terminal row = %+v, want a term- name, machine sess-one, owner tester, socket cmux-tester", row)
	}

	// The tab drops; the next one rejoins by token.
	if err := first.Close(); err != nil {
		t.Fatalf("close the first socket: %v", err)
	}
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-one"), "", "")
	if live == nil {
		t.Fatal("wsExecResolve found no live session after the first socket closed — a detach killed the session")
	}
	second := fixture.socket(t, path+"&resume="+live.token, fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid != firstFrame.Pid {
		t.Errorf("rejoined session's pid = %q, want the dropped socket's %q — the row outlives the socket",
			secondFrame.Pid, firstFrame.Pid)
	}

	// The row still reads under the pid the rejoined socket printed: reconnect changed sockets.
	if _, err := fixture.store.TerminalSessions().Get(context.Background(), secondFrame.Pid); err != nil {
		t.Fatalf("TerminalSessions().Get(%q) after the reconnect: %v", secondFrame.Pid, err)
	}

	// And the rejoined session is the same running terminal: it prints, and the second socket sees it.
	fixture.releaseScript()
	messageType, body := wsRead(t, second)
	if messageType != websocket.BinaryMessage || string(body) != "hello\r\n" {
		t.Errorf("output after reconnect = (%d, %q), want binary %q", messageType, body, "hello\r\n")
	}
}

// TestExecHubRowIdResumeIsNotRejected is F97's guard. The front end's only handle to a terminal is
// the ts_ row id — the pid the exec frame carries and /api/v1/terminals answers — so a reload dials
// ?resume=ts_…. The shape check §13.1 turns 4402 on used to admit only rt_, which is the live path's
// per-state token, so the one token the page actually has was rejected before wsExecResolve ever
// saw it: every reattach paid 4402 and rejoined through the (subject, machine) key-join instead.
// Neither test layer could see it — vitest stubs the socket, and the e2e fake answers LIST/GET/watch
// only — so the guard lives here, at the two places the bug was: the grammar and the registry.
func TestExecHubRowIdResumeIsNotRejected(t *testing.T) {
	// The grammar half: both ids the server can hand out are well-formed, and neither of the
	// things it cannot hand out is.
	if !wsValidResumeToken("rt_c81a4f2e9b7d") {
		t.Error(`wsValidResumeToken("rt_…") = false — the live path's token was rejected`)
	}
	if !wsValidResumeToken("ts_9f2c8a4e1b6d") {
		t.Error(`wsValidResumeToken("ts_…") = false — the row id the page holds was rejected, so a reload 4402s`)
	}
	// WS1: a labelled session's id carries the label at the front — ts_<label>_<hex> — and the
	// grammar must admit exactly that shape, or every reload of a labelled tab pays 4402.
	if !wsValidResumeToken("ts_build_9f2c8a4e1b6d") {
		t.Error(`wsValidResumeToken("ts_build_…") = false — the labelled row id the page holds was rejected (WS1)`)
	}
	for _, bad := range []string{"", "exec_5b088f67", "u_1a2b3c4d", "rt_", "ts_", "rt_zzz", "rt_", "Rt_c81a",
		// WS1: shapes the server cannot mint — a second seam, an out-of-alphabet label, no hex tail.
		"ts_build_extra_9f2c8a4e", "ts_Build_9f2c8a4e1b6d", "ts_build_", "ts_9f2c8a4e1b6d_extra"} {
		if wsValidResumeToken(bad) {
			t.Errorf("wsValidResumeToken(%q) = true, want false — the grammar admits a token the server cannot issue", bad)
		}
	}

	// The registry half: a session created here is reachable by the row id, and the row id the exec
	// frame prints resolves to the same session as the internal token does.
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "row-id resume\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-two"))
	seeded := fixture.socket(t, "/api/v1/ws/exec?session=sess-two", fixture.router.handleWSExec)
	var frame dto.WsExecFrame
	wsReadJSON(t, seeded, &frame)
	if !strings.HasPrefix(frame.Pid, "ts_") {
		t.Fatalf("exec pid = %q, want a ts_ row id", frame.Pid)
	}
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-two"), frame.Pid, "")
	if live == nil {
		t.Fatal("wsExecResolve(row id) found no session — the ts_ id is not registered as a resume key")
	}
	if live.id != frame.Pid {
		t.Errorf("resolved session id = %q, want the row id the frame printed %q", live.id, frame.Pid)
	}
	if live.token == "" || live.token == frame.Pid {
		t.Errorf("session token = %q, want its own rt_ token distinct from the row id %q", live.token, frame.Pid)
	}
	if err := seeded.Close(); err != nil {
		t.Fatalf("close the socket: %v", err)
	}
	// The end path must clear the second key, not only the token's — otherwise a dead row id stays
	// in byToken for the life of the process. remove() is the pump's own deregistration; if the end
	// path already ran on the close above it is an idempotent no-op, and either way both keys go.
	wsExecHub.remove(live)
	if _, ok := wsExecHub.byToken[frame.Pid]; ok {
		t.Errorf("byToken still holds the row id %q after remove() — it clears only the rt_ key", frame.Pid)
	}
	if _, ok := wsExecHub.byToken[live.token]; ok {
		t.Errorf("byToken still holds the token %q after remove()", live.token)
	}
}

// ——— F116: the session persists, and then it ends ———
//
// Both halves live here because they are one lifetime, and neither is testable without a fake executor
// that honours context cancellation: the hub's whole claim about a session is expressed in the
// context its stream was dialed on, and a fake that ignores it (every fake until this file) makes a
// session look immortal no matter what the hub does.

// wsExecSlots is the §14 counter the hub takes a slot from at creation and gives back at end — the
// thing a user actually runs out of. Read under its own mutex, never held across an assertion.
func wsExecSlots(subject string) int {
	wsStreams.mu.Lock()
	defer wsStreams.mu.Unlock()
	return wsStreams.counts[subject][wsChannelExec]
}

// shrinkExecIdle reclaims the idle window for the duration of one test. The window is five minutes
// because that is how long a human may leave a terminal alone; a test that waited it would be a test
// nobody runs, so — exactly as wsLogsIdleAfter's comment says of itself — it is a var.
func shrinkExecIdle(t *testing.T, window time.Duration) {
	t.Helper()
	old := wsExecIdleAfter
	wsExecIdleAfter = window
	t.Cleanup(func() { wsExecIdleAfter = old })
}

// wsAwait polls until cond holds or the deadline passes, and reports the outcome so a caller can
// assert on it rather than sleeping a fixed amount and hoping.
func wsAwait(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

// TestExecHubSessionOutlivesItsRequestContext is the persistence half of fd8eb9d, and the guard it
// shipped without. The stream must be dialed on a context that is NOT the request's: cancelling the
// request the way net/http does when the handler returns must leave the session registered and its
// §14 slot held. Reverting the hub to context.WithoutCancel(req.Context()) keeps this green —
// WithoutCancel also survives a cancelled request — and reverting it to req.Context() itself, with
// the fake now honouring cancellation, ends the session here and fails on both assertions.
func TestExecHubSessionOutlivesItsRequestContext(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "still here\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-one"))
	path := "/api/v1/ws/exec?session=sess-one"

	conn, cancelRequest := fixture.socketWithRequestContext(t, path, fixture.router.handleWSExec)
	var frame dto.WsExecFrame
	wsReadJSON(t, conn, &frame)

	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-one"), "", "")
	if live == nil {
		t.Fatal("wsExecResolve found no session for the socket that just attached")
	}

	// The request ends — the handler's ServeHTTP is about to return, which is exactly when net/http
	// cancels the context a request-dialed stream would be riding.
	cancelRequest()

	// The session and its slot survive it. A stream dialed on req.Context() is cancelled here and
	// its pump unwinds: the session leaves the hub and the slot comes back, which is what this
	// assertion is watching for. The window is the real idle window, so nothing else can end it.
	time.Sleep(200 * time.Millisecond)
	if !wsExecHubHasFrame(live.id) {
		t.Error("the session left the hub when its request context was cancelled — the stream is riding the request again (the fd8eb9d bug)")
	}
	if got := wsExecSlots(fixture.subject.ID); got != 1 {
		t.Errorf("§14 exec slots held = %d, want 1 — the session's slot must not be released while the session is live", got)
	}

	// And the terminal is still a terminal: the bytes the shell prints reach the attached socket.
	fixture.releaseScript()
	messageType, body := wsRead(t, conn)
	if messageType != websocket.BinaryMessage || string(body) != "still here\r\n" {
		t.Errorf("output after the request ended = (%d, %q), want binary %q", messageType, body, "still here\r\n")
	}
}

// TestExecHubIdleSessionIsReapedAndItsSlotReturns is F116's guard, both halves of the fix in one
// walk: a session with no sockets attached is ended by the hub after the idle window, and the §14
// slot comes back — which is the difference between "Alice closed two tabs" and "Alice can never
// open a terminal again". Remove the reaper (detach stops arming the timer) and this fails on the
// first assertion; the follow-on dial is the user-visible claim, so a reaper that unregisters
// without releasing would still fail it.
func TestExecHubIdleSessionIsReapedAndItsSlotReturns(t *testing.T) {
	shrinkExecIdle(t, 50*time.Millisecond)
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{hold: hold}, auth.RoleMember,
		wsPod("sess-one"), wsPod("sess-two"))
	path := "/api/v1/ws/exec?session=sess-one"

	first := fixture.socket(t, path, fixture.router.handleWSExec)
	var frame dto.WsExecFrame
	wsReadJSON(t, first, &frame)
	if got := wsExecSlots(fixture.subject.ID); got != 1 {
		t.Fatalf("§14 exec slots held after the attach = %d, want 1", got)
	}

	// The tab closes. The session must NOT die with it — that is fd8eb9d — and must not live
	// forever either: the countdown starts when the last socket leaves.
	if err := first.Close(); err != nil {
		t.Fatalf("close the first socket: %v", err)
	}
	if !wsAwait(3*time.Second, func() bool { return wsExecSlots(fixture.subject.ID) == 0 }) {
		t.Errorf("the idle session's §14 slot is still held (%d), want 0 — a reaped terminal that never gives its slot back is the F116 deadlock",
			wsExecSlots(fixture.subject.ID))
	}
	if wsExecHubHasFrame(frame.Pid) {
		t.Error("the reaped session is still in the hub — the idle timer ended nothing")
	}

	// The slot is a slot only if a new session can take it: this is the dial that used to answer
	// 4409 forever, on a different machine as often as on this one.
	second := fixture.socket(t, "/api/v1/ws/exec?session=sess-two", fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid == frame.Pid {
		t.Errorf("the new dial resolved to the reaped session %q — the hub handed back a corpse", frame.Pid)
	}
	fixture.releaseScript()
}

// wsExecHubHasFrame reports whether the hub still holds the session whose exec frame carried pid.
func wsExecHubHasFrame(pid string) bool {
	for _, s := range wsExecHub.snapshot() {
		if s.id == pid {
			return true
		}
	}
	return false
}

// TestExecHubReattachCancelsTheCountdown is the race the reaper must not win. A detach arms the
// timer; an attach that lands before it fires is what the timer is for cancelling, and the window it
// has to survive is a reload — a second, not five minutes. Here the second tab arrives inside a
// generous window and then the session must outlive three windows of it: if the countdown survives
// the reattach, the terminal dies under a reader and F116 is back wearing a different bug.
func TestExecHubReattachCancelsTheCountdown(t *testing.T) {
	shrinkExecIdle(t, 400*time.Millisecond)
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "seen by the second tab\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-one"))
	path := "/api/v1/ws/exec?session=sess-one"

	first := fixture.socket(t, path, fixture.router.handleWSExec)
	var frame dto.WsExecFrame
	wsReadJSON(t, first, &frame)
	if err := first.Close(); err != nil {
		t.Fatalf("close the first socket: %v", err)
	}

	// The reload, inside the window: the countdown is armed and running when this dial attaches.
	second := fixture.socket(t, path+"&resume="+frame.Pid, fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid != frame.Pid {
		t.Fatalf("the reload resolved to session %q, want the session it is reloading into %q", secondFrame.Pid, frame.Pid)
	}

	// Three windows later, with a socket attached the whole time: still the same live session.
	time.Sleep(3 * 400 * time.Millisecond)
	if !wsExecHubHasFrame(frame.Pid) {
		t.Error("the session was reaped while a socket was attached — the idle timer survived the reattach")
	}
	if got := wsExecSlots(fixture.subject.ID); got != 1 {
		t.Errorf("§14 exec slots held = %d, want 1 for the session a socket is attached to", got)
	}

	// And it is still a working terminal, not a husk the reaper left registered.
	fixture.releaseScript()
	messageType, body := wsRead(t, second)
	if messageType != websocket.BinaryMessage || string(body) != "seen by the second tab\r\n" {
		t.Errorf("output to the reattached socket = (%d, %q), want binary %q", messageType, body, "seen by the second tab\r\n")
	}
}

// TestExecHubReapedSessionIsNotHandedBack pins the other side of the reaper's race: a resolve that
// runs after the idle reaper claimed the session must mint a fresh one instead of handing back a
// session whose stream is closed. Without the reaped flag on joinable(), the hub answers with a
// corpse and the joining socket prints an exec frame for a terminal that can never send a byte.
func TestExecHubReapedSessionIsNotHandedBack(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{hold: hold}, auth.RoleMember, wsPod("sess-one"))

	seeded := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	var frame dto.WsExecFrame
	wsReadJSON(t, seeded, &frame)
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-one"), "", "")
	if live == nil {
		t.Fatal("wsExecResolve found no live session")
	}

	live.mu.Lock()
	live.reaped = true
	live.mu.Unlock()

	fresh, created, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-one"), "", "")
	if fresh == live {
		t.Error("a session the reaper claimed was handed back to a new socket — resolve must treat it as gone")
	}
	if !created {
		t.Error("the resolve reported no creation for a reaped session — the hub did not mint a fresh one")
	}
	if fresh != nil && fresh.id != "" && fresh.id != live.id {
		// The fall-through minted a session no handler owns — no dial, no pump, no one to end it.
		// Unwind its slot and its registry entries by hand, exactly as the cross-machine test above
		// unwinds its own fall-through.
		if fresh.release != nil {
			fresh.release()
		}
		if fresh.cancel != nil {
			fresh.cancel()
		}
		wsExecHub.remove(fresh)
	}
	wsExecHub.remove(live)
	if err := seeded.Close(); err != nil {
		t.Fatalf("close the socket: %v", err)
	}
}

// TestExecHubResumeTokenDoesNotCrossMachines is F102's guard. In-place navigation between two
// machines' terminals produced /ws/exec?session=B&resume=<A's id>, and the byToken branch checked
// only the owner — the token resolved to machine A's session: a wrong-terminal attach, "rejoined ·
// session <A>" printed on B's page, and an audit row carrying A's pid under B's attach. Same
// subject, so not privilege — but the hub now requires the session's key (subject + machine) to
// match the requested machine, and a token from another machine falls through to the byKey lookup
// for the machine actually dialed. Drop `s.key == key` from the byToken branch and this test is
// the one that dies.
func TestExecHubResumeTokenDoesNotCrossMachines(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{output: "row-id resume\r\n", hold: hold},
		auth.RoleMember, wsPod("sess-a"), wsPod("sess-b"))

	// Machine A's session, minted the way the hub mints it: one bare dial.
	seeded := fixture.socket(t, "/api/v1/ws/exec?session=sess-a", fixture.router.handleWSExec)
	var frame dto.WsExecFrame
	wsReadJSON(t, seeded, &frame)
	if !strings.HasPrefix(frame.Pid, "ts_") {
		t.Fatalf("exec pid = %q, want a ts_ row id", frame.Pid)
	}
	a, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-a"), "", "")
	if a == nil || a.id != frame.Pid {
		t.Fatalf("machine A's session did not resolve by its own key: %+v (pid %q)", a, frame.Pid)
	}

	// Machine B — same subject — presenting machine A's session id.
	b, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-b"), frame.Pid, "")
	if b == nil {
		t.Fatal("wsExecResolve on machine B returned no session")
	}
	if b == a || b.id == a.id {
		t.Errorf("machine B's dial with A's token resolved session %q — a resume token must not cross machines", b.id)
	}
	if want := wsExecKey(fixture.subject.ID, "sess-b", ""); b.key != want {
		t.Errorf("resolved session key = %q, want machine B's key %q", b.key, want)
	}

	// Housekeeping: end A's socket, and unwind the session B's fall-through minted
	// (it was resolved directly, so no pump owns it — release its §14 slot and deregister it
	// before the fixture's snapshot cleanup walks the registry).
	if err := seeded.Close(); err != nil {
		t.Fatalf("close the socket: %v", err)
	}
	wsExecHub.remove(a)
	if b.release != nil {
		b.release()
	}
	wsExecHub.remove(b)
}

// TestExecSeatHoldsOutputUntilExecFrame is F123's contract at the mechanism level, and the only
// exec-ordering test that fails *deterministically* against a tree without the gate: the pump's
// output is fanned to an attached seat whose exec frame has not gone out, and the seat must hold
// it — nothing reaches the client until prime runs after the exec write.
//
// The wire-level hammer (TestWSExecFirstFrameIsExecEveryTime in ws_test.go) asserts the same
// contract through the real handler, but the attach→exec window it races is microseconds wide, so
// an un-gated tree fails it only sometimes. This test drives fanOut and prime by hand, so the
// ordering question is asked with the window pinned wide open: without the gate the frame is on
// the wire before the test ever writes the exec frame, and the first assertion below fails every
// run.
func TestExecSeatHoldsOutputUntilExecFrame(t *testing.T) {
	// One real socket, driven from both ends: the server side is the seat's conn, the client side
	// is what the browser would read.
	ready := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := wsUpgrader.Upgrade(w, req, nil)
		if err == nil {
			ready <- conn
		}
	}))
	t.Cleanup(server.Close)

	client := wsDial(t, server.URL, "/")
	var serverConn *websocket.Conn
	select {
	case serverConn = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the test server never accepted the upgrade")
	}
	t.Cleanup(func() { _ = serverConn.Close() })

	// The bare session: fanOut and the seat's gate touch nothing but mu and the seat list, so a
	// session with no stream behind it is enough to drive them — and no pump exists to race here.
	sess := &execSession{id: "ts_gate", ready: make(chan struct{})}
	close(sess.ready)
	seat := &execAttachment{conn: &wsConn{conn: serverConn}, container: "app"}
	sess.attach(seat)

	// The pump's first chunk, before the handler has written the exec frame: the closed gate must
	// hold it on the seat, not on the wire. A direct write (the pre-F123 fanOut) empties nothing
	// into the queue and puts the bytes on the wire first — this line fails on exactly that tree,
	// every run. The queue is inspected rather than the wire because gorilla corrupts a connection
	// whose read times out ("all future reads will return an error"), and a "nothing arrived yet"
	// check can only be a timeout.
	sess.fanOut([]byte("early bytes\r\n"))
	if held := seat.held(); held != 1 {
		t.Fatalf("fanOut with the gate closed queued %d frames, want 1 — the chunk went to the wire "+
			"ahead of the exec frame, F123's ordering gap is open", held)
	}

	// The handler's half: the exec frame goes out first, then the gate opens and everything the
	// session produced for this seat drains behind it, in order.
	if err := seat.conn.writeJSON(dto.WsExecFrame{
		WsFrame: wsEnvelope("exec"), Type: "exec", Pid: sess.id,
	}); err != nil {
		t.Fatalf("write the exec frame: %v", err)
	}
	if err := seat.prime(); err != nil {
		t.Fatalf("prime the seat: %v", err)
	}
	if held := seat.held(); held != 0 {
		t.Fatalf("prime left %d frames queued, want 0 — the drain must empty the gate", held)
	}

	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	messageType, body := wsRead(t, client)
	if messageType != websocket.TextMessage || !strings.Contains(string(body), `"type":"exec"`) {
		t.Errorf("first frame after prime = (%d, %q), want the exec text frame", messageType, body)
	}
	messageType, body = wsRead(t, client)
	if messageType != websocket.BinaryMessage || string(body) != "early bytes\r\n" {
		t.Errorf("second frame after prime = (%d, %q), want the held output as binary — the gate must buffer, not drop", messageType, body)
	}
}

// ——— F4: a session the hub never accepted must leave no row ———
//
// wsExecResolve wrote the ts_ row before taking the §14 slot, so every refused creation — the
// 4409 a subject gets on the third dial — left a permanent row behind, and the SPA retries 4409
// every three seconds, so the refused dials grew the index without bound. abort had the same
// shape: a creation whose dial failed unwound the registry and the slot but kept its row.

// TestExecHubLimitHitLeavesNoTerminalRow is F4's first guard. Both §14 slots are held, a third
// dial is refused, and the store must still carry exactly the two accepted sessions' rows — the
// refused one wrote nothing.
func TestExecHubLimitHitLeavesNoTerminalRow(t *testing.T) {
	fixture := newWSFixtureWith(t, wsExecScript{}, auth.RoleMember,
		wsPod("sess-a"), wsPod("sess-b"), wsPod("sess-c"))
	ctx := context.Background()
	a, createdA, hitA := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-a"), "", "")
	b, createdB, hitB := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-b"), "", "")
	if !createdA || hitA || !createdB || hitB {
		t.Fatalf("the two slot-filling resolves misreported: created=(%v,%v) limitHit=(%v,%v)", createdA, createdB, hitA, hitB)
	}

	_, _, limitHit := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-c"), "", "")
	if !limitHit {
		t.Fatal("the third resolve was not refused — the §14 limit did not fire and the test is measuring nothing")
	}

	rows, _, err := fixture.store.TerminalSessions().List(ctx, "", 100, "")
	if err != nil {
		t.Fatalf("list terminals: %v", err)
	}
	if len(rows) != 2 {
		t.Errorf("terminal rows after a 4409 = %d, want 2 — the refused creation left an orphan ts_ row (F4): %v",
			len(rows), rowIDs(rows))
	}

	// Housekeeping: the two accepted sessions keep no slot, registry entry, or row behind.
	for _, s := range []*execSession{a, b} {
		if s.release != nil {
			s.release()
		}
		wsExecHub.remove(s)
	}
}

// TestExecHubAbortDeletesTerminalRow is F4's second guard. A creation whose dial fails (abort is
// the handler's call on ExecStream error) must leave neither a slot, nor a registry entry, nor
// the row: a session that never opened is not a terminal anyone can name a delete with.
func TestExecHubAbortDeletesTerminalRow(t *testing.T) {
	fixture := newWSFixtureWith(t, wsExecScript{}, auth.RoleMember, wsPod("sess-a"))
	ctx := context.Background()
	sess, created, hit := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-a"), "", "")
	if !created || hit {
		t.Fatalf("resolve misreported: created=%v limitHit=%v", created, hit)
	}
	if _, err := fixture.store.TerminalSessions().Get(ctx, sess.id); err != nil {
		t.Fatalf("the created session's row is not in the store: %v", err)
	}

	sess.abort(errors.New("dial failed"))

	if _, err := fixture.store.TerminalSessions().Get(ctx, sess.id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row after abort: err = %v, want ErrNotFound — a creation that never opened left an orphan row (F4)", err)
	}
	if got := wsExecSlots(fixture.subject.ID); got != 0 {
		t.Errorf("§14 slots held after abort = %d, want 0", got)
	}
	if wsExecHubHasFrame(sess.id) {
		t.Error("the aborted session is still in the hub")
	}
}

// rowIDs renders a row slice for a failure message.
func rowIDs(rows []store.TerminalSession) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID + "(" + r.Namespace + ")"
	}
	return out
}

// ——— F5: a session created and never attached must still end ———

// TestExecHubCreatedSessionIsReapedWhenNeverAttached is F5's guard. The hub arms the idle
// countdown only from detach — when a seat list empties — so a session whose creator unwinds
// between adopt and attach (a panic; net/http recovers per connection and stays alive) holds its
// §14 slot and its registry entry forever. This drives the creator's half by hand: resolve, dial,
// adopt — and then no attach at all, the window the finding names. Without a countdown armed at
// creation the session sits in the hub with its slot for the life of the process, and two of
// those lock the subject out of exec permanently (the F116 deadlock by a different door).
func TestExecHubCreatedSessionIsReapedWhenNeverAttached(t *testing.T) {
	shrinkExecIdle(t, 50*time.Millisecond)
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{hold: hold}, auth.RoleMember, wsPod("sess-ghost"))
	ctx := context.Background()
	sess, created, hit := fixture.router.wsExecResolve(ctx, fixture.subject, wsPod("sess-ghost"), "", "")
	if !created || hit {
		t.Fatalf("resolve misreported: created=%v limitHit=%v", created, hit)
	}

	// The handler's dial and adopt — everything handleWSExec does between resolve and the first
	// attach, minus the attach itself. The hold keeps the stream (and therefore the session) open
	// so the only thing that can end it is the countdown.
	stream, err := fixture.router.deps.Kube.ExecStream(sess.dialContext(), kube.ExecRequest{
		Pod:     "sess-ghost",
		Command: wsExecCommand(sess.appuser, sess.name),
		Actor:   fixture.subject.ID,
		TTY:     true,
	})
	if err != nil {
		sess.abort(err)
		t.Fatalf("ExecStream for the never-attached session: %v", err)
	}
	sess.adopt(stream, fixture.router)

	if !wsAwait(3*time.Second, func() bool { return wsExecSlots(fixture.subject.ID) == 0 }) {
		t.Errorf("the never-attached session still holds its §14 slot (%d) — a creator that never attaches "+
			"leaves an immortal session (F5)", wsExecSlots(fixture.subject.ID))
	}
	if wsExecHubHasFrame(sess.id) {
		t.Error("the never-attached session is still in the hub — nothing reaped it (F5)")
	}
}
