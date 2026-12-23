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
