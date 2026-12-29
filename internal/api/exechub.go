package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// exechub.go — M10's exec hub: /ws/exec's 1:1 pipe becomes a 1:N persistent session.
//
// WP29 built the bridge: one socket, one kube.ExecStream, one output pump, and a lifecycle where the
// socket's death tore the stream down and took the shell with it. M10 splits those two halves. The
// session object — one ExecStream, keyed by (subject, machine, tab label) — owns the tmux attach
// and the pump, and the sockets are interchangeable viewers of it: every open socket for the same
// terminal attaches to the *same* session, and the single Stdout pump fans its reads out to every
// attached socket. The fan is safe because wsConn's mutex serialises writes per socket, so N
// concurrent writes from one pump never race a gorilla connection.
//
// WS1 turned the key's last half into a feature: a ?tab= label makes a dial address one *terminal*,
// not one machine. Two labelled dials on one machine are two sessions with two rows, two tmux
// sessions, and two scrollbacks; the empty label keeps the legacy one-terminal-per-machine join, so
// a bare dial and a label-1 dial are different terminals and nothing about the bare path changed.
//
// What the pieces become:
//
//	wsExecCommand   the argv is no longer "/bin/sh" — it is tmux -L cmux-<appuser> new-session -A -s
//	                <name>, with D5's history-limit set explicitly through a -f config file the
//	                script writes first (the default 2000-line scrollback is too small for a
//	                terminal that is now meant to persist)
//	handleWSExec    resolves the subject + machine (+ an optional ?resume= token) to a session,
//	                creates and dials it on first contact, and thereafter just attaches
//	pid             no longer minted per socket — it IS the session object's id, which is the id of
//	                its store.TerminalSessions() row (M7's ts_ rows, this the first reader of that
//	                repo from the API), so the pid an `exec` frame carries is stable for the
//	                session's whole life and survives every reconnect
//	wsExecLimit     §14 re-reads it as a cap on SESSIONS: a socket attaching to a counted session
//	                consumes nothing, and a third session per subject is the 4409. Tabs multiply
//	                sessions per machine but NOT the budget: the cap stays 2 per subject across
//	                all of a subject's terminals on all machines — WS1 did not raise it. A third
//	                open terminal gets the 4409, which is the leak bound the spec's "more means a
//	                leaked terminal is a leaked fleet" was written to impose
//
// Lifetime: the session outlives its sockets. Detach — a closed tab, a dropped connection — drops
// one viewer; the stream stays open because tmux holds the shell's bytes. The session ends when
// the shell exits, when the Kubernetes side dies, or — F116 — when it has had no socket attached
// for wsExecIdleAfter, and the pump reports any of those the one way it can: an `exit` frame and
// a 1000 close on every remaining socket. A reconnect with the session's resume token (or a plain
// re-dial at the same subject + machine) rejoins the fan mid-run.
//
// Why the third end exists (F116). fd8eb9d took the stream off the request context so a closed tab
// stopped killing its terminal, and that was right about the coupling and incomplete about the
// lifetime: nothing the manager owned ended a session. `tmux new-session -A` keeps the server and
// its shell alive with zero clients by design, and the SPDY stream is the only thing holding a
// client attached — so a session with no sockets lived until the shell exited or the pod died. The
// cost was not theoretical: §14's two exec slots were taken at creation and released only by the
// pump, so two abandoned tabs held both of a subject's slots for the life of the process, and every
// later dial answered 4409 to a slot that was never coming back. The hub therefore owns the
// stream's context and reaps a session that has been idle long enough (exechub.go's own attach /
// detach / armIdle / reap). What the reap is NOT: it ends the manager's stream and returns the
// slot; it does not kill the tmux session on the machine, so the shell the user typed into is
// still there for the next attach to find, and DELETE /api/v1/terminals/{id} stays the way to end
// one for good.

// execSession is one terminal: the stream, its identity, and the list of sockets currently attached.
// Identity is minted once at creation and never changes — a session that ends gets a fresh row and
// a fresh identity when the next attach starts it again.
type execSession struct {
	id      string // the terminal-session row's id: the pid the `exec` frame carries
	name    string // the tmux session name (-s); unique per row so Put's UNIQUE holds
	appuser string // the tmux socket's owner half: -L cmux-<appuser>
	token   string // resume token a reconnecting socket presents via ?resume=
	owner   auth.Subject
	key     string // subject\x00machine\x00label — the address a live session answers to
	label   string // the tab label the key ends with, for the default name; "" for a keyless session
	started time.Time

	// mu guards the mutable half below. It is never held while acquiring wsExecHub.mu or
	// wsStreams.mu: the registry is locked first (wsExecResolve) or not at all (the end path and
	// abort release before or after taking this one, never both at once).
	//
	// (idle is armed twice now — adopt at creation, F5, and detach when the seat list empties —
	// and disarmed by attach, abort, and the pump's end. Every arming site holds mu.)
	mu        sync.Mutex
	attached  []*execAttachment
	stream    *kube.ExecStream
	streamErr error // the stream's error, set at end by the pump's Wait
	ended     bool
	openErr   error  // the creator's failed dial, set by abort
	release   func() // the §14 slot this session took at creation; called at end

	// dropRow removes this session's ts_ row from the store; wsExecResolve sets it when the row's
	// Put succeeds, and abort calls it (F4). A creation whose dial failed
	// holds neither a slot, nor a registry entry, nor a row — a session that never opened is not a
	// terminal anyone can name a delete with. It never fires for a LIVE session's row: the reaper's
	// and the shell's end path deliberately leave the row (markTerminalSeen's ruling — it is
	// DELETE's only handle to kill the tmux session with).
	dropRow func()

	// The two halves of F116's lifetime. ctx/cancel are the hub's own context: the stream is dialed
	// on it, so cancelling it ends the stream the way the shell exiting does, through the pump's
	// normal end path — never through a side channel that skips remove()/release(). idle is the
	// timer adopt arms at creation (F5) and detach re-arms when the last socket leaves, and
	// reaping is the flag that says the timer
	// fired and the session is on its way out: a resolve that reads it mints a fresh session
	// instead of handing back one that is already dead.
	ctx    context.Context
	cancel context.CancelFunc
	idle   *time.Timer
	reaped bool

	// row is the ts_ terminal-session row this session's id names, kept so a later attach can put
	// the same row back with a fresh LastSeenAt without a read (see markTerminalSeen).
	row store.TerminalSession

	// ready is closed once the stream opens (adopt) or the open failed (abort). A socket that
	// resolved a session another handler is still dialing waits on it before attaching.
	ready chan struct{}
}

// execAttachment is one socket's seat in the fan: the conn, the container the socket resolved — the
// value the detach row's target names — and F123's ordering gate.
//
// The gate exists because nothing else orders the frames on a fresh socket. The pump starts at
// adopt, and the handler writes the `exec` frame — the one carrying the pid the client persists
// (F98) — a few lines later; in between, fanOut and the pump's end path can already write output
// and exit frames to this same socket. wsConn's mutex serialises the writes so frames never
// interleave corruptly, but it cannot say which frame was *first*, and a terminal that renders
// bytes before it knows which session it is watching is the F123 defect.
//
// The seat therefore starts unprimed, and every session-side frame for it — the pump's output, the
// exit frame, the closing close — is queued until the handler has written the exec frame and
// primed the seat, at which point the queue drains in order. Queuing rather than merely moving
// the exec write earlier is the load-bearing choice: output is not held anywhere before attach
// (kube.ExecStream's "queue" is the resize queue; Stdout is an unbuffered pipe the pump drains
// as bytes arrive, and fanOut writes only to seats already in the list), so the one-line move
// would trade a frame-ordering flake for silently dropped first bytes — the same bytes the pump
// has already read off the pipe by the time the seat joins the fan.
type execAttachment struct {
	conn      *wsConn
	container string

	// mu guards the primed flag and the queue below. It is never held while taking the session's
	// mu (the fan clones the seat list under s.mu and delivers outside it, hub-first) and never
	// held across a conn write except in prime, where holding it is what orders a late direct
	// write behind the queue it raced.
	primed  bool
	pending []func() error
	mu      sync.Mutex
}

// deliverBinary writes one chunk of terminal bytes to the socket, or — before the seat's exec
// frame is out — queues it behind the frames the session has already produced for this socket.
// The pump's buffer is reused across reads, so the queued copy is made here, not by the caller.
// The returned error is the write's own; a queued frame reports nil and surfaces its error at
// prime. Callers unseat the socket on a failed write, the rule fanOut always had.
func (a *execAttachment) deliverBinary(data []byte) error {
	a.mu.Lock()
	if a.primed {
		a.mu.Unlock()
		return a.conn.write(websocket.BinaryMessage, data)
	}
	chunk := make([]byte, len(data))
	copy(chunk, data)
	a.pending = append(a.pending, func() error { return a.conn.write(websocket.BinaryMessage, chunk) })
	a.mu.Unlock()
	return nil
}

// deliver queues or writes one freshly-allocated session-side frame (the exit frame, the close):
// same rule as deliverBinary, for callers whose data is not a reused buffer.
func (a *execAttachment) deliver(fn func() error) error {
	a.mu.Lock()
	if a.primed {
		a.mu.Unlock()
		return fn()
	}
	a.pending = append(a.pending, fn)
	a.mu.Unlock()
	return nil
}

// prime opens the gate: the seat's exec frame is on the wire, so everything the session queued
// for this socket drains in the order it was produced, and later frames write straight through.
// The drain runs under the mutex so a fanOut that arrives mid-drain cannot slip its write ahead
// of the queue it raced. The returned error is the first queued write's failure — a socket that
// failed a queued write is a gone socket, unseated the way fanOut's failures are.
func (a *execAttachment) prime() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.primed = true
	var firstErr error
	for _, fn := range a.pending {
		if err := fn(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	a.pending = nil
	return firstErr
}

// held reports how many frames the closed gate is holding — the observable the unit test reads to
// say the gate held rather than wrote. Tests only; nothing in the server calls it.
func (a *execAttachment) held() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.pending)
}

// attach seats one socket in the fan. Idempotent in effect: the end path drains the list, so an
// attachment racing the end is removed by its own handler's detach below. A socket arriving is also
// what cancels the idle timer — the whole reason the window is a window and not a countdown from
// creation: a tab that reloads in two seconds must not lose the terminal it is reloading into.
func (s *execSession) attach(a *execAttachment) {
	s.mu.Lock()
	s.attached = append(s.attached, a)
	s.disarmIdleLocked()
	s.mu.Unlock()
}

// detach unseats one socket. A write failure in fanOut and the handler's own end-of-reads agree on
// this one removal, and either can arrive first. When the last socket leaves, the session starts
// its idle countdown — F116: nothing else in the manager ends one.
func (s *execSession) detach(conn *wsConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.attached {
		if a.conn == conn {
			s.attached = append(s.attached[:i], s.attached[i+1:]...)
			if len(s.attached) == 0 {
				s.armIdleLocked()
			}
			return
		}
	}
}

// armIdleLocked starts the countdown that ends an unattended session, replacing any timer already
// running. Callers hold s.mu.
func (s *execSession) armIdleLocked() {
	if s.ended || s.reaped {
		// Nothing to keep alive: the shell is gone or the reaper is already closing the stream.
		return
	}
	s.disarmIdleLocked()
	s.idle = time.AfterFunc(wsExecIdleAfter, s.reap)
}

// disarmIdleLocked stops the countdown, if one is running. Callers hold s.mu.
func (s *execSession) disarmIdleLocked() {
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
}

// reap is the idle timer's callback: with no socket attached for wsExecIdleAfter, end the session by
// closing the stream it dialed on. Closing is the ordinary end — the pump's Stdout read fails, the
// pump runs its own closing protocol (remove, release, the exit frame to whoever is left), and the
// §14 slot comes back exactly as it does when the shell exits. The stream is closed outside the
// lock: Close waits for the stream to finish, and holding s.mu across that would freeze the fan.
//
// The two conditions it re-checks are the races the timer cannot see. A socket that attached after
// the timer was armed cancelled it under s.mu, so this only fires for a session that really is
// empty; a socket that attached *while* the callback was being scheduled finds s.reaped already set
// and its handler turns it away (handleWSExec's reapedNow check) rather than joining a corpse.
func (s *execSession) reap() {
	s.mu.Lock()
	if s.ended || s.reaped {
		s.idle = nil
		s.mu.Unlock()
		return
	}
	if len(s.attached) > 0 {
		// A socket beat the callback to the door. Start the countdown again from now rather than
		// leaving the session with no timer at all — which would be the immortal session back.
		s.disarmIdleLocked()
		s.idle = time.AfterFunc(wsExecIdleAfter, s.reap)
		s.mu.Unlock()
		return
	}
	s.reaped = true
	s.idle = nil
	stream := s.stream
	s.mu.Unlock()

	if stream != nil {
		_ = stream.Close() // ends the stream; the pump's end path unregisters and releases
	}
	if s.cancel != nil {
		s.cancel() // belt and braces: the stream's own ctx wraps this one, and a nil stream has none
	}
}

// reapedNow reports whether the idle reaper has taken this session. It is the flag a joining socket
// checks after attaching: resolve may have handed it back a heartbeat before the timer fired.
func (s *execSession) reapedNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reaped
}

// joinable reports whether the session is still one a new socket may join: its shell has not exited
// and the reaper has not started to close it. Callers hold wsExecHub.mu when they ask, so the two
// locks nest hub-first, the one order resolve and the end path never invert.
func (s *execSession) joinable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.ended && !s.reaped
}

// openError reports what a failed creation left behind, for a joining socket that woke on ready to
// find the session had died before it ever opened.
func (s *execSession) openError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openErr
}

// fanOut writes one chunk of terminal bytes to every attached socket. A write failure means that
// socket is gone (a closed tab stops reading); it is unseated here and its handler reports the
// detach when its own read loop ends. A seat whose exec frame has not gone out yet does not fail
// and does not lose the bytes: the chunk queues behind its gate (F123), and its error, if any,
// surfaces when the gate opens.
func (s *execSession) fanOut(data []byte) {
	s.mu.Lock()
	attached := slices.Clone(s.attached)
	s.mu.Unlock()
	for _, a := range attached {
		if err := a.deliverBinary(data); err != nil {
			s.detach(a.conn)
		}
	}
}

// stdinWrite pushes one keystroke chunk into the shell. Between resolve and adopt the stream is
// nil and the write is dropped: a joiner in that window is seconds behind at most, and the
// alternative — blocking the read loop on a session its own handler is not dialing — is worse.
func (s *execSession) stdinWrite(data []byte) (int, error) {
	s.mu.Lock()
	stream := s.stream
	s.mu.Unlock()
	if stream == nil {
		return 0, nil
	}
	return stream.Stdin.Write(data)
}

// resize forwards one `resize` frame. Like stdinWrite it tolerates the adopt window: the queue the
// resize lands in belongs to the stream, and kube.ExecStream owns it from before the dial.
func (s *execSession) resize(cols, rows uint16) error {
	s.mu.Lock()
	stream := s.stream
	s.mu.Unlock()
	if stream == nil {
		return nil
	}
	return stream.Resize(cols, rows)
}

// adopt hands the session the stream it just dialed and starts the pump. It is the creator's
// half of the ready handshake: whoever closed the window, everyone waiting for the session to
// open is released here.
func (s *execSession) adopt(stream *kube.ExecStream, r *Router) {
	s.mu.Lock()
	s.stream = stream
	// F5: the countdown is armed here — at creation, the moment the stream exists — not only when
	// a later detach empties the seat list. A session whose creator unwinds between this call and
	// attach (a panic; net/http recovers per connection and stays alive) would otherwise hold its
	// §14 slot, its registry entry, and its ExecStream for the life of the process — two of those
	// lock the subject out of exec permanently, the F116 deadlock by a different door. The timer
	// costs nothing on the normal path: attach disarms on the first viewer (a few statements after
	// adopt, no I/O between), and abort disarms on a failed dial. Arming is also what makes any
	// early return added in that window safe — the countdown is already running, so the trap the
	// finding names (a silent immortal session no test fails) is closed.
	s.armIdleLocked()
	s.mu.Unlock()
	close(s.ready)
	go s.pump(r)
}

// abort unwinds a creation whose dial failed. The session was registered before the dial (a joiner
// may already be waiting on ready), so abort takes it back out, gives its §14 slot back, deletes
// the row the creation wrote (F4 — a session that never opened leaves no orphan behind), and lets
// the waiters learn the open failed.
func (s *execSession) abort(err error) {
	s.mu.Lock()
	s.openErr = err
	s.disarmIdleLocked()
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel() // the hub's own ctx has no stream to wait for and no one left to hold it open
	}
	wsExecHub.remove(s)
	if s.dropRow != nil {
		s.dropRow() // F4: the refused-or-failed creation's row goes with the slot and the entry
	}
	if s.release != nil {
		s.release()
	}
	close(s.ready)
}

// pump is the session's single reader of Stdout and the only fan. It ends when the shell exits or
// the Kubernetes side dies — never when a socket leaves — and the end is the session's whole
// closing protocol: an `exit` frame with the shell's code where the code is known, then a 1000
// close on every remaining socket, then the deregistration and the §14 slot back.
func (s *execSession) pump(r *Router) {
	buf := make([]byte, 32*1024)
	for {
		n, readErr := s.stream.Stdout.Read(buf)
		if n > 0 {
			s.fanOut(buf[:n])
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrClosedPipe) {
				r.wsLog().Warn("ws/exec output pump ended", slog.String("error", readErr.Error()))
			}
			break
		}
	}

	// At EOF the stream's error is already set (finish writes it before it closes Stdout), so the
	// Wait here cannot block: it reads the settled error.
	streamErr := s.stream.Wait()
	s.mu.Lock()
	s.ended = true
	s.streamErr = streamErr
	attached := s.attached
	s.attached = nil
	// The shell is gone, so an idle countdown armed by a detach before it is counting down to
	// nothing. Stopped here rather than left to fire into an ended session.
	s.disarmIdleLocked()
	s.mu.Unlock()

	wsExecHub.remove(s)
	if s.release != nil {
		s.release()
	}
	// The session's own context has nothing left to hold open — the stream ended, whoever ended it.
	// Cancelling here is tidiness rather than necessity today (the parent is context.Background,
	// which tracks no children), and it is the difference between a leak and not one if that
	// parent ever becomes a server-scoped context.
	if s.cancel != nil {
		s.cancel()
	}

	// The end frames go through each seat's gate like any other session-side frame (F123): a shell
	// that ends while its creator's handler has not yet written the exec frame must not deliver an
	// exit frame — or a close — ahead of it. A seat that never primes is a seat whose handler is
	// already reporting its own end (the reaped reconnect path closes the socket itself), and the
	// queued frames die with it.
	code, known := kube.ExecExitCode(streamErr)
	for _, a := range attached {
		if known {
			_ = a.deliver(func() error {
				return a.conn.writeJSON(dto.WsExitFrame{
					WsFrame: wsEnvelope("exit"), Type: "exit", ExitCode: code,
				})
			})
		}
		_ = a.deliver(func() error {
			a.conn.closeCode(wsCloseNormal, "exec session ended")
			return nil
		})
	}
}

// markTerminalSeen puts the session's ts_ row back with a fresh LastSeenAt. F116's second lie: the row was
// written once at creation and never touched again, so /api/v1/terminals — the only registry a user
// has of what is holding their two slots — could not tell a terminal that is running from one that
// ended hours ago. An attach is the one moment the server knows for certain that a human is in
// front of the terminal, so that is where the row is stamped.
//
// What this deliberately does NOT do is delete the row when the session ends. The reaper ends the
// manager's stream and leaves the tmux session running on the machine (that is what keeps a reload
// reattaching the same shell), and the row's name+socket are the only handle DELETE
// /api/v1/terminals/{id} has to kill it with — deleting the row on end would trade a stale row for
// an orphan that can no longer be named. Marking the row's liveness and modelling it as state is a
// schema question (TerminalSession has no field that can say "ended" without an api.md/openapi
// change), not something the hub can settle alone.
func (r *Router) markTerminalSeen(ctx context.Context, sess *execSession) {
	if r.deps.Store == nil || !strings.HasPrefix(sess.row.ID, "ts_") {
		return
	}
	row := sess.row
	row.LastSeenAt = now()
	_ = r.deps.Store.TerminalSessions().Put(ctx, row)
}

// dialContext is the context the session's stream is dialed on: the hub's own, cancelled by the idle
// reaper or by abort, and never by the request that happened to open it first (F116).
//
// The one-line accessor exists so handleWSExec's call site does not pass a context expression that
// looks request-derived — contextcheck would be right to complain if it were, and the whole point of
// the hub's context is that it must not be.
// It is not guarded by s.mu because it never changes after wsExecResolve builds the session: the
// context is minted once, at creation, and what changes over a session's life is whether it has been
// cancelled — which is not a field to read.
func (s *execSession) dialContext() context.Context { return s.ctx }

// ——— the hub ———

// wsExecHub is the registry of live sessions, keyed twice: by (subject, machine, label) for a
// socket that rejoins with no token at all, and by resume token for one that carries it.
// Package-level for the same reason wsStreams is: Router's struct belongs to router.go, and a
// session outlives any one socket's request.
var wsExecHub = &execHubRegistry{
	byKey:   make(map[string]*execSession),
	byToken: make(map[string]*execSession),
}

type execHubRegistry struct {
	mu      sync.Mutex
	byKey   map[string]*execSession
	byToken map[string]*execSession
}

// snapshot returns every registered session — the test fixture's way of ending whatever exec
// sessions a finished test left open.
func (h *execHubRegistry) snapshot() []*execSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*execSession, 0, len(h.byKey))
	for _, s := range h.byKey {
		out = append(out, s)
	}
	return out
}

// remove unregisters one session from both maps, identity-checked so an entry a new session has
// already taken under the same key is left alone.
func (h *execHubRegistry) remove(s *execSession) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cur, ok := h.byKey[s.key]; ok && cur == s {
		delete(h.byKey, s.key)
	}
	if cur, ok := h.byToken[s.token]; ok && cur == s {
		delete(h.byToken, s.token)
	}
	// The row id is a second key into the same entry (F97): a ts_ resume resolves it, so it is
	// removed here too — identity-checked the same way, and skipped when there is no id (a
	// hand-assembled Router has none, and wsExecID's exec_ id is never a resume token).
	if s.id != "" && strings.HasPrefix(s.id, "ts_") {
		if cur, ok := h.byToken[s.id]; ok && cur == s {
			delete(h.byToken, s.id)
		}
	}
}

// wsExecResolve is the hub's entry point: it names the session a /ws/exec connect belongs to and
// creates it on first contact. A token that resolves wins over the key lookup; an ended session is
// gone from both maps already (the pump removed it), and the ended check catches the window
// between its end and its removal. The two bools answer what the handler does next: `created` —
// this call dialed the stream and must adopt it — and `limitHit` — §14 refused the session, so the
// close is 4409 and the row was never registered.
//
// WS1: a key is the three-part identity subject\x00machine\x00label (wsExecKey). Two labels on
// one machine are two terminals — two keys, two rows, two tmux sessions, two scrollbacks — while
// the empty label is the keyless dial: bare, legacy, and always the same terminal. A label is
// validated (wsExecLabelOK, enforced in handleWSExec before the upgrade) and never reaches a
// command: it lives in the key and the row id only, and the tmux name is derived from the row id
// (F138's rule — values that reach a shell are shaped by the server, never caller text).
func (r *Router) wsExecResolve(ctx context.Context, sub auth.Subject, pod *corev1.Pod, token, label string) (*execSession, bool, bool) {
	key := wsExecKey(sub.ID, pod.Name, label)
	wsExecHub.mu.Lock()
	if token != "" {
		// F102: the token resolves only against the terminal it was minted for —
		// same subject, same machine, same label. In-place navigation between
		// two machines' terminals used to produce /ws/exec?session=B&resume=<A's
		// id>, and the owner check alone let it resolve to machine A's session:
		// a wrong-terminal attach and a wrong audit row under the same subject.
		// With labels (WS1) the same shape applies per tab: tab A's token on
		// tab B's dial falls through to B's own key lookup and mints B's
		// session, never A's. The label is part of the key the token's session
		// carries, so one equality covers all three halves.
		if s, ok := wsExecHub.byToken[token]; ok && s.joinable() && s.owner.ID == sub.ID && s.key == key {
			wsExecHub.mu.Unlock()
			return s, false, false
		}
	}
	if s, ok := wsExecHub.byKey[key]; ok && s.joinable() {
		wsExecHub.mu.Unlock()
		return s, false, false
	}

	// Creation. Identity is minted here, once: with a Store the id is the ts_ row's id and the pid
	// the exec frame carries is that row's — M7's table reads like a terminal registry for the
	// first time. Without one (a hand-assembled Router) the id falls back to wsExecID, the
	// per-socket mint WP29 put here and M10 stops using.
	//
	// WS1: the label never reaches a command. It rides the key and the row id only; the tmux name
	// is derived from the id (F138's rule — caller text is shaped by the server, never substituted
	// into a shell), and the label is validated (wsExecLabelOK, enforced pre-resolve in
	// handleWSExec) before any of it happens.
	appuser := wsAppUser(sub)
	sess := &execSession{
		appuser: appuser,
		token:   wsNewResumeToken(),
		owner:   sub,
		key:     key,
		label:   label,
		started: now(),
		ready:   make(chan struct{}),
	}
	if r.deps.Store != nil {
		// WS1: the row id carries the label — ts_<label>_<mint>. The label is
		// validated (handleWSExec refused anything outside [a-z0-9-]{1,16} before
		// this is reached; the mint path below is the only writer) and the
		// separator makes the seam parse-free: the id is a registry key and a
		// resume token, never a path, a shell word, or a tmux name. The tmux
		// session name stays derived from the full id, so two rows' names — and
		// two tabs' tmux sessions — stay distinct.
		id := store.NewID("ts")
		if label != "" {
			id = "ts_" + label + "_" + id[len("ts_"):]
		}
		sess.id = id
		// The name is derived from the row's id so the UNIQUE (name) column holds across session
		// lifetimes: every session gets a fresh row, and the row's id is what makes it fresh.
		// (The literal derivation matches POST /api/v1/terminals' own line — "term-" + the id
		// after the prefix — and wsExecTmuxName agrees with it on every labelless id, which is
		// every id POST mints; the labelled id's separator becomes a dash so the tmux name is
		// one [a-z0-9-] word.)
		sess.name = wsExecTmuxName(id)
		// LastSeenAt rides along with the creation: the row is the terminal's record, and "seen"
		// here means "started". markTerminalSeen puts the same row back on every attach, so the field
		// stops meaning "started once" and starts meaning "last in front of a terminal".
		// CreatedAt is stamped here rather than left to Put so the session can put the row back
		// whole — both drivers overwrite created_at on a conflict, and a touch must not move it.
		sess.row = store.TerminalSession{
			ID:         sess.id,
			Name:       sess.name,
			Socket:     "cmux-" + appuser,
			Machine:    pod.Name,
			Namespace:  pod.Namespace,
			Owner:      sub.Username,
			CreatedAt:  now(),
			LastSeenAt: now(),
		}
		// The row is deliberately NOT written here (F4). It used to be, before the §14 slot below
		// was taken — so every refused creation left a permanent ts_ row behind, and the SPA
		// retries a 4409 every three seconds, so refused dials grew the index without bound (and
		// GET /api/v1/terminals showed every one). The Put moved below, after the slot is accepted;
		// dropRow is set with it, so abort can undo it if the dial fails.
	} else {
		sess.id = wsExecID()
		sess.name = wsExecTmuxName(sess.id)
	}

	// §14 re-read (D4/D5's exec budget): the limit counts SESSIONS, taken here at creation and
	// returned at end by the pump. A socket attaching to a counted session consumes nothing, so
	// two tabs on one terminal cost one slot and a third session costs the 4409.
	release := wsAcquireStream(sub.ID, wsChannelExec, wsExecLimit)
	if release == nil {
		// Not registered — the limit refused the creation before it could leak an entry, and (F4)
		// before it could leak a row: the Put below is the only writer, and it never ran.
		wsExecHub.mu.Unlock()
		return sess, true, true
	}
	sess.release = release
	// F4: the row is written only once the hub has accepted the session. A failed Put is tolerated
	// the way it always was — the session runs without its registry row, and markTerminalSeen's
	// guard skips a touch — but dropRow is set unconditionally so abort's delete is a no-op
	// (ErrNotFound) rather than a missing call on the success path.
	if r.deps.Store != nil {
		_ = r.deps.Store.TerminalSessions().Put(ctx, sess.row)
		// The delete runs on a context of its own, not the request's: abort can fire after the
		// handler that caused it has returned, and an orphan row is exactly what this closure
		// exists to prevent. The nolint is the fix, not a way around the linter — contextcheck
		// wants the context propagated, and there is no request to propagate: the session's
		// unwind outlives every request that could have started it. The error is ignored — the
		// session is being unwound either way, and the reaper's row-retention ruling is about
		// LIVE sessions, which this is not.
		sess.dropRow = func() { //nolint:contextcheck // the hub's own cleanup context, by design — see above
			_ = r.deps.Store.TerminalSessions().Delete(context.Background(), sess.row.ID)
		}
	}
	// F116: the stream's lifetime belongs to the hub, not to any one request. The ctx handed to
	// ExecStream is one the hub owns and cancels — at the session's end, by the idle reaper or by
	// abort — so the stream outlives the socket that dialed it (fd8eb9d's fix) *and* has an owner
	// that can end it (this one). Creating it after the slot is taken keeps the limit-hit path from
	// leaving a context behind, and the request context is still used above for the row's Put: the
	// row is written once the slot is accepted, which is a request-time act.
	sess.ctx, sess.cancel = context.WithCancel(context.Background())
	wsExecHub.byKey[key] = sess
	wsExecHub.byToken[sess.token] = sess
	// F97: the row id is registered as a second key so a reattach carrying the ts_ id the front
	// end holds resolves through the same branch the rt_ token uses, rather than 4402ing at the
	// shape check and falling back to the key-join.
	if strings.HasPrefix(sess.id, "ts_") {
		wsExecHub.byToken[sess.id] = sess
	}
	wsExecHub.mu.Unlock()
	return sess, true, false
}

// wsExecKey builds the hub's key: subject\x00machine\x00label. The subject leads — the scoping
// property the (subject, machine) key had — so one user's label can never collide with another's,
// and the label is the third half that makes two tabs on one machine two terminals (WS1). NUL is
// the separator because it cannot appear in any of the three parts: the subject id and pod name are
// server-side, and a label is [a-z0-9-] (wsExecLabelOK).
func wsExecKey(subID, podName, label string) string {
	return subID + "\x00" + podName + "\x00" + label
}

// wsExecLabelOK is the validation gate on ?tab=, F138's class treated as such: the label is a
// caller-supplied string that rides into a registry key (the row id), so it is validated to a
// closed alphabet and a length before anything is derived from it, and is never text-substituted
// into a command — the tmux name comes from the row id, not the label. 1..16 chars of
// [a-z0-9-]: the SPA's label is "t" plus a short suffix; the length bound keeps the row id —
// and with it the ts_ token §13.1's grammar admits (a 64-char body cap) — well inside the shape
// the resume path accepts. Anything else is a bad request, not a sanitized fallback: a silently
// rewritten label would collapse two tabs into one terminal, which is the defect being fixed.
func wsExecLabelOK(label string) bool {
	if len(label) == 0 || len(label) > 16 {
		return false
	}
	for i := 0; i < len(label); i++ {
		ch := label[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
			continue
		}
		return false
	}
	return true
}

// wsExecTmuxName derives the tmux session name from a session id — the one derivation, shared by
// both mint paths (Store-backed ts_ and hand-assembled exec_) and by POST /api/v1/terminals'
// convention ("term-" + the id after the prefix). The id is server-minted hex plus (for a
// labelled session) the validated label, so the name is a word that is safe unquoted in the
// attach script and in terminalKillCommand's kill-session -t; it is never the label alone.
// Labelless ids keep the exact legacy shape (term-<hex>); a labelled id's separator becomes a
// dash so the name stays one [a-z0-9-] word.
func wsExecTmuxName(id string) string {
	suffix := id[strings.IndexByte(id, '_')+1:]
	return "term-" + strings.ReplaceAll(suffix, "_", "-")
}

// wsExecLabelSuffix is the ts_ id half of the labelled row id: wsExecResolve minted "ts_<label>_"
// before the random body, so the label is the first _-separated segment after the prefix. Used
// only to render a list label on the wire (terminals.go); nothing here parses a caller's string.
func wsExecLabelSuffix(id string) string {
	rest := strings.TrimPrefix(id, "ts_")
	if label, _, found := strings.Cut(rest, "_"); found && wsExecLabelOK(label) {
		return label
	}
	return ""
}

// wsAppUser is the appuser the tmux socket is named for: the subject's username, sanitized to the
// characters that are safe unquoted in the attach script (which names the socket -L cmux-<appuser>
// so Alice and Bob on a shared machine get different tmux servers) and to something recognizable
// when the token's subject has none.
func wsAppUser(sub auth.Subject) string {
	name := sub.Username
	if name == "" {
		name = "user-" + sub.ID
	}
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); i++ {
		ch := name[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
			ch == '.' || ch == '_' || ch == '-' {
			b.WriteByte(ch)
			continue
		}
		b.WriteByte('-')
	}
	return b.String()
}

// wsExecIdleAfter is how long an exec session may go with no socket attached before the hub ends it:
// the countdown adopt arms at creation (F5) and detach re-arms, and the only thing in the manager
// that ends a session on a timer.
//
// The window comes from the in-repo precedent — wsLogsIdleAfter is five minutes for the same reason
// — and it is a var for the same reason too, so a test can shrink it instead of waiting. Five
// minutes is a reload margin of three orders of magnitude: a page reload re-dials in under a second
// and the attach cancels the countdown, e2e journey 19 reloads inside a 25-second window, and the
// SPA's 4409 retry is three seconds. Anything shorter would start reaping terminals a user is
// reading; anything longer holds the subject's two §14 slots that much longer after they walk away.
//
// What it bounds is the manager's end, not the machine's: the tmux session on the pod keeps running
// (see the reap comment), so the cost of a long window is a slot, not a destroyed shell.
var wsExecIdleAfter = 5 * time.Minute

// wsExecHistoryLimit is D5's explicit scrollback. tmux's default is 2000 lines, which a terminal
// that M10 means to persist scrolls away in seconds of a chatty build; the attach script sets this
// instead, and sets it on the tmux server itself (set -g) so it holds for every session on it.
const wsExecHistoryLimit = 20000

// wsExecCommand builds the argv /ws/exec attaches: the D4/D5 terminal command every §13.3 socket
// lands on, the same one whether the socket is one of a hundred tabs or the first.
//
//	tmux -L cmux-<appuser> new-session -A -s <name>
//
// -A is the persistence: attach if the session exists, create it if it does not — so a reconnect
// after a dropped socket reattaches to the very shell the first tab started. -L scopes the tmux
// server to the appuser, which is what keeps two users on one shared machine off each other's
// sessions; it and the rest must share the argv line, because a tmux without the socket flag would
// attach to whatever server happens to be default.
//
// history-limit is the piece the argv cannot carry as a flag: tmux has no command-line option for
// a server option. The script writes it to a config file and passes -f, one file per session so
// two concurrent creations never truncate the file the other is reading. If the container's /tmp
// is not writable the file simply is not there and -f is dropped — the terminal attaches with the
// default scrollback rather than dying on an unreadable config. (The config-file route over
// detached-create + set-option + attach because it keeps -A in the argv itself: create-then-
// attach in three execs would multiply the pods/exec calls per session.)
func wsExecCommand(appuser, name string) []string {
	conf := "/tmp/cmux-tmux-" + name + ".conf"
	script := fmt.Sprintf(
		"printf 'set -g history-limit %d\\n' > %s 2>/dev/null || true; "+
			"conf=''; if [ -r %s ]; then conf='-f %s'; fi; "+
			"tmux $conf -L cmux-%s new-session -A -s %s",
		wsExecHistoryLimit, conf, conf, conf, appuser, name,
	)
	return []string{"sh", "-c", script}
}
