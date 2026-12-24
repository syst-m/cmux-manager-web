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
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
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
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-one"), "")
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
	for _, bad := range []string{"", "exec_5b088f67", "u_1a2b3c4d", "rt_", "ts_", "rt_zzz", "rt_", "Rt_c81a"} {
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
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-two"), frame.Pid)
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
	a, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-a"), "")
	if a == nil || a.id != frame.Pid {
		t.Fatalf("machine A's session did not resolve by its own key: %+v (pid %q)", a, frame.Pid)
	}

	// Machine B — same subject — presenting machine A's session id.
	b, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-b"), frame.Pid)
	if b == nil {
		t.Fatal("wsExecResolve on machine B returned no session")
	}
	if b == a || b.id == a.id {
		t.Errorf("machine B's dial with A's token resolved session %q — a resume token must not cross machines", b.id)
	}
	if want := fixture.subject.ID + "\x00sess-b"; b.key != want {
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
