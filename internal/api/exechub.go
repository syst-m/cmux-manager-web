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
// session object — one ExecStream, keyed by (subject, machine) — owns the tmux attach and the pump,
// and the sockets are interchangeable viewers of it: every open terminal tab for the same subject and
// machine attaches to the *same* session, and the single Stdout pump fans its reads out to every
// attached socket. The fan is safe because wsConn's mutex serialises writes per socket, so N
// concurrent writes from one pump never race a gorilla connection.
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
//	                consumes nothing, and a third session per subject is the 4409
//
// Lifetime: the session outlives its sockets. Detach — a closed tab, a dropped connection — drops
// one viewer; the stream stays open because tmux holds the shell's bytes. The session ends only
// when the shell exits or the Kubernetes side dies, and the pump reports that the one way it can:
// an `exit` frame and a 1000 close on every remaining socket. A reconnect with the session's
// resume token (or a plain re-dial at the same subject + machine) rejoins the fan mid-run.

// execSession is one terminal: the stream, its identity, and the list of sockets currently attached.
// Identity is minted once at creation and never changes — a session that ends gets a fresh row and
// a fresh identity when the next attach starts it again.
type execSession struct {
	id      string // the terminal-session row's id: the pid the `exec` frame carries
	name    string // the tmux session name (-s); unique per row so Put's UNIQUE holds
	appuser string // the tmux socket's owner half: -L cmux-<appuser>
	token   string // resume token a reconnecting socket presents via ?resume=
	owner   auth.Subject
	key     string // subject\x00machine — the address a live session answers to
	started time.Time

	// mu guards the mutable half below. It is never held while acquiring wsExecHub.mu or
	// wsStreams.mu: the registry is locked first (wsExecResolve) or not at all (the end path and
	// abort release before or after taking this one, never both at once).
	mu        sync.Mutex
	attached  []*execAttachment
	stream    *kube.ExecStream
	streamErr error // the stream's error, set at end by the pump's Wait
	ended     bool
	openErr   error  // the creator's failed dial, set by abort
	release   func() // the §14 slot this session took at creation; called at end

	// ready is closed once the stream opens (adopt) or the open failed (abort). A socket that
	// resolved a session another handler is still dialing waits on it before attaching.
	ready chan struct{}
}

// execAttachment is one socket's seat in the fan: the conn, plus the container the socket resolved —
// the value the detach row's target names.
type execAttachment struct {
	conn      *wsConn
	container string
}

// attach seats one socket in the fan. Idempotent in effect: the end path drains the list, so an
// attachment racing the end is removed by its own handler's detach below.
func (s *execSession) attach(a *execAttachment) {
	s.mu.Lock()
	s.attached = append(s.attached, a)
	s.mu.Unlock()
}

// detach unseats one socket. A write failure in fanOut and the handler's own end-of-reads agree on
// this one removal, and either can arrive first.
func (s *execSession) detach(conn *wsConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, a := range s.attached {
		if a.conn == conn {
			s.attached = append(s.attached[:i], s.attached[i+1:]...)
			return
		}
	}
}

// endedNow reports whether the session's shell has exited. Callers hold wsExecHub.mu when they ask,
// so the two locks nest hub-first, the one order resolve and the end path never invert.
func (s *execSession) endedNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ended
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
// detach when its own read loop ends.
func (s *execSession) fanOut(data []byte) {
	s.mu.Lock()
	attached := slices.Clone(s.attached)
	s.mu.Unlock()
	for _, a := range attached {
		if err := a.conn.write(websocket.BinaryMessage, data); err != nil {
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
	s.mu.Unlock()
	close(s.ready)
	go s.pump(r)
}

// abort unwinds a creation whose dial failed. The session was registered before the dial (a joiner
// may already be waiting on ready), so abort takes it back out, gives its §14 slot back, and lets
// the waiters learn the open failed.
func (s *execSession) abort(err error) {
	s.mu.Lock()
	s.openErr = err
	s.mu.Unlock()
	wsExecHub.remove(s)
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
	s.mu.Unlock()

	wsExecHub.remove(s)
	if s.release != nil {
		s.release()
	}

	code, known := kube.ExecExitCode(streamErr)
	for _, a := range attached {
		if known {
			_ = a.conn.writeJSON(dto.WsExitFrame{
				WsFrame: wsEnvelope("exit"), Type: "exit", ExitCode: code,
			})
		}
		a.conn.closeCode(wsCloseNormal, "exec session ended")
	}
}

// ——— the hub ———

// wsExecHub is the registry of live sessions, keyed twice: by (subject, machine) for a socket that
// rejoins with no token at all, and by resume token for one that carries it. Package-level for the
// same reason wsStreams is: Router's struct belongs to router.go, and a session outlives any one
// socket's request.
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
// creates it on first contact. A token that resolves wins over the bare key; an ended session is
// gone from both maps already (the pump removed it), and the ended check catches the window
// between its end and its removal. The two bools answer what the handler does next: `created` —
// this call dialed the stream and must adopt it — and `limitHit` — §14 refused the session, so the
// close is 4409 and the row was never registered.
func (r *Router) wsExecResolve(ctx context.Context, sub auth.Subject, pod *corev1.Pod, token string) (*execSession, bool, bool) {
	key := sub.ID + "\x00" + pod.Name
	wsExecHub.mu.Lock()
	if token != "" {
		// F102: the token resolves only against the machine it was minted on.
		// In-place navigation between two machines' terminals used to produce
		// /ws/exec?session=B&resume=<A's id>, and the owner check alone let it
		// resolve to machine A's session: a wrong-terminal attach and a wrong
		// audit row under the same subject. A token from another machine now
		// falls through to the byKey lookup for the requested machine.
		if s, ok := wsExecHub.byToken[token]; ok && !s.endedNow() && s.owner.ID == sub.ID && s.key == key {
			wsExecHub.mu.Unlock()
			return s, false, false
		}
	}
	if s, ok := wsExecHub.byKey[key]; ok && !s.endedNow() {
		wsExecHub.mu.Unlock()
		return s, false, false
	}

	// Creation. Identity is minted here, once: with a Store the id is the ts_ row's id and the pid
	// the exec frame carries is that row's — M7's table reads like a terminal registry for the
	// first time. Without one (a hand-assembled Router) the id falls back to wsExecID, the
	// per-socket mint WP29 put here and M10 stops using.
	appuser := wsAppUser(sub)
	sess := &execSession{
		appuser: appuser,
		token:   wsNewResumeToken(),
		owner:   sub,
		key:     key,
		started: now(),
		ready:   make(chan struct{}),
	}
	if r.deps.Store != nil {
		sess.id = store.NewID("ts")
		// The name is derived from the row's id so the UNIQUE (name) column holds across session
		// lifetimes: every session gets a fresh row, and the row's id is what makes it fresh.
		sess.name = "term-" + sess.id[len("ts_"):]
		// LastSeenAt rides along with the creation: the row is the terminal's record, and "seen"
		// at least here means "started". Put mints CreatedAt itself.
		_ = r.deps.Store.TerminalSessions().Put(ctx, store.TerminalSession{
			ID:         sess.id,
			Name:       sess.name,
			Socket:     "cmux-" + appuser,
			Machine:    pod.Name,
			Namespace:  pod.Namespace,
			Owner:      sub.Username,
			LastSeenAt: now(),
		})
	} else {
		sess.id = wsExecID()
		sess.name = "term-" + sess.id[len("exec_"):]
	}

	// §14 re-read (D4/D5's exec budget): the limit counts SESSIONS, taken here at creation and
	// returned at end by the pump. A socket attaching to a counted session consumes nothing, so
	// two tabs on one terminal cost one slot and a third session costs the 4409.
	release := wsAcquireStream(sub.ID, wsChannelExec, wsExecLimit)
	if release == nil {
		// Not registered — the limit refused the creation before it could leak an entry.
		wsExecHub.mu.Unlock()
		return sess, true, true
	}
	sess.release = release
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
