package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// ws.go — api.md §13 (v1): the three WebSocket routes.
//
// They are the only routes in the table that are not request/response, which is why they are a file of
// their own rather than folded into sessions.go or config.go: each one answers 101 and then owns a
// bidirectional protocol with frame schemas the spec defines in x-asyncapi blocks, and none of that
// protocol is expressible through response.go's writeBody.
//
// M2 shipped these as three notImplemented bodies whose comments named what each was waiting on. WP29
// supplies all three at once, because the three dependencies were one design: the upgrade itself (one
// gorilla/websocket call, promoted from an indirect require in the same commit), the frame types —
// which are dto's, so a handler marshals a declared shape instead of inventing a wire format the spec
// already fixes — and the kube-side streaming API behind two of them.
//
// Three pieces of plumbing are shared and therefore live here exactly once:
//
//	wsUpgrader  one upgrade policy (same-origin) and §13's custom close codes
//	wsConn      one socket with one writer — gorilla allows one concurrent write, every channel has two
//	wsStreams   §14's per-subject concurrent-stream budget (2 exec, 4 logs)
//
// The three protocols themselves stay separate: §13.1 is a pub/sub with a resume buffer, §13.2 is a
// batched relay of one upstream reader, §13.3 is a byte bridge. What they share is the socket, not the
// protocol.

// wsProtocolVersion is the "v" every §13 frame carries. It is a constant rather than a per-frame
// literal because a client that receives anything else (live.ts checks `frame.v !== 1`) drops the
// frame, so the value is part of the wire contract.
const wsProtocolVersion = 1

// §13's custom close codes. The set is closed: a close reason the spec does not name is a reason the
// SPA has no branch for, and live.ts switches on exactly these.
const (
	wsCloseAuthFailed     = 4401 // auth failed
	wsCloseResumeRejected = 4402 // resume token rejected
	wsCloseRoleDenied     = 4403 // role denied
	wsCloseBadTab         = 4400 // WS1: ?tab= label outside the [a-z0-9-]{1,16} shape
	wsCloseStreamLimit    = 4409 // per-user stream limit hit (§14)
	// wsCloseNormal is the standard 1000, used for the two ends §13 gives no custom code for: a
	// live client silent past §13.1's 90 s, and an exec whose shell exited.
	wsCloseNormal = websocket.CloseNormalClosure
)

// §13.2's batching and §13.1's timing, as the spec states them.
const (
	// wsLogBatchMaxLines and wsLogBatchWindow are §13.2's "max 200 lines or 250ms, whichever first":
	// one frame per line is 4,000 frames a minute for a chatty agent and a JSON-parse death spiral in
	// the browser.
	wsLogBatchMaxLines = 200
	wsLogBatchWindow   = 250 * time.Millisecond

	// wsLogDefaultTail is the tailLines a /ws/logs connect uses when the client names none — the
	// openapi LogTail default, and the value the SPA's Logs page asks for explicitly.
	wsLogDefaultTail = 200

	// wsLogMaxLineBytes bounds one log line. A container that prints 1 MB of nothing is a real
	// workload, and bufio.Scanner's 64 KB default would end the stream over it.
	wsLogMaxLineBytes = 1 << 20

	// §13.1's heartbeat and debounce: a protocol ping every 30 s, a client silent for 90 s is dropped,
	// and the informer state is debounced at 2 s.
	wsLivePingInterval = 30 * time.Second
	wsLiveSilence      = 90 * time.Second
	wsLivePollInterval = 2 * time.Second

	// wsLiveRingMax is §13.1's resume buffer size per resource ("the last 500 frames or 5 minutes,
	// whichever fills first").
	wsLiveRingMax    = 500
	wsLiveRingWindow = 5 * time.Minute

	// wsLiveAuditLimit is how many audit records a live `audit` snapshot carries — §1.4's list default.
	wsLiveAuditLimit = 50

	// wsWriteTimeout bounds one socket write, so a client that stops reading cannot pin a handler
	// goroutine forever with an unwritable socket.
	wsWriteTimeout = 10 * time.Second
)

// The two §14 per-subject WebSocket budgets. §14 lists no cap for /ws/live, so live is the unlimited
// branch of wsAcquireStream rather than an invented number.
const (
	wsExecLimit = 2
	wsLogsLimit = 4
)

// The §13.2 end reasons, named once so a handler cannot typo one and the SPA's switch cannot miss one.
const (
	wsEndPodReplaced  = "pod_replaced"
	wsEndLogTruncated = "log_truncated"
	wsEndIdle         = "idle"
)

// wsLogsIdleAfter is how long a log stream may produce nothing before the server ends it with
// reason "idle". §13.2 names the reason but not the window; five minutes matches the live stream's
// own patience and is a var so a test can shrink it instead of waiting.
var wsLogsIdleAfter = 5 * time.Minute

// wsExecCommand — the argv /ws/exec attaches — moved to exechub.go with M10. It is now a function
// of (appuser, name) building the `tmux -L cmux-<appuser> new-session -A -s <name>` line with D5's
// explicit history-limit; here it was a plain var ("/bin/sh") because WP29's 1:1 pipe had one
// session per socket and nothing to parameterize.

// ——— the socket ———

// wsMaxInboundFrame is F6's bound on one inbound WebSocket frame, and the only unbounded read path
// this app had: REST bodies are capped by maxRequestBytes (response.go), but ReadMessage allocates
// the whole frame, so one member looping oversized frames would otherwise buffer them in the manager.
//
// The number is chosen from what a legitimate frame can be, not picked. §13.3's inbound frames are a
// `resize` JSON envelope (a few dozen bytes) and terminal stdin — and xterm.js batches keystrokes
// and pastes into small chunks, which is what ReadBufferSize's 4096 already assumes on the fast
// path. 1 MiB is ~256× that, and it matches the two caps the codebase already rules a legitimate
// wire payload by: maxRequestBytes (1 MiB, the REST body cap) and wsLogMaxLineBytes (1 MiB, the
// largest single log line the app will carry). A client sending one frame larger than this is
// either broken or attacking, and the limit makes gorilla fail the read — which ends that socket's
// read side the way a dead peer does, without taking the exec session's stream with it.
const wsMaxInboundFrame = 1 << 20 // 1 MiB, matching maxRequestBytes and wsLogMaxLineBytes

// wsUpgrader is the one upgrade policy every §13 route shares.
var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 32 * 1024,
	// CheckOrigin: same-origin only. §13 says nothing about origins, and both of gorilla's defaults
	// are wrong here: the permissive one lets any page open a terminal into the cluster using the
	// visitor's cookie, and the strict one (reject every cross-origin) breaks a deployment whose SPA
	// is served from a host that differs from the API's by a prefix.
	CheckOrigin: wsSameOrigin,
}

// wsUpgrade is the upgrade every §13 handler performs: wsUpgrader's policy, then F6's frame bound
// stamped on the connection it yields. The bound has to live on the conn — gorilla's Upgrader
// carries no ReadLimit field — so it is set here, in one place, rather than at each of the three
// call sites where a new route could forget it.
func (r *Router) wsUpgrade(w http.ResponseWriter, req *http.Request) (*websocket.Conn, error) {
	conn, err := wsUpgrader.Upgrade(w, req, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(wsMaxInboundFrame)
	return conn, nil
}

// wsSameOrigin accepts a request whose Origin host is the request's own host, and accepts a missing
// Origin at all: curl, a Go dialer in a test, and a native client send none, and §13 authenticates
// them through the same cookie/Bearer path as REST (§2).
func wsSameOrigin(req *http.Request) bool {
	origin := req.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, req.Host)
}

// wsConn serialises writes to one socket. gorilla allows a single concurrent writer, and every §13
// channel has at least two — the pump that produces frames and the heartbeat that pings — so the mutex
// is not defensive, it is the requirement.
type wsConn struct {
	mu     sync.Mutex
	conn   *websocket.Conn
	closed bool
}

// write sends one frame, setting a write deadline so an unread socket surfaces as an error rather than
// a goroutine parked forever inside WriteMessage.
func (c *wsConn) write(messageType int, body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return websocket.ErrCloseSent
	}
	if err := c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout)); err != nil {
		return fmt.Errorf("api: ws write deadline: %w", err)
	}
	if err := c.conn.WriteMessage(messageType, body); err != nil {
		return fmt.Errorf("api: ws write: %w", err)
	}
	return nil
}

// writeJSON sends one §13 control frame: the dto value marshalled to the {"v":1,"type":…} shape.
func (c *wsConn) writeJSON(frame any) error {
	body, err := json.Marshal(frame)
	if err != nil {
		return fmt.Errorf("api: encode ws frame %T: %w", frame, err)
	}
	return c.write(websocket.TextMessage, body)
}

// ping is §13.1's protocol heartbeat. A failed ping means the client is gone, which is how the live
// loop learns it before its own 90 s silence window closes.
func (c *wsConn) ping() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return websocket.ErrCloseSent
	}
	return c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(wsWriteTimeout))
}

// closeCode ends the session with one of §13's close codes and the reason the client logs. Writing the
// close control message is what lets the browser's onclose see the code — live.ts branches on 4402 and
// 4403, and a bare conn.Close() would report 1005 and lose the reason.
func (c *wsConn) closeCode(code int, reason string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	_ = c.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason), time.Now().Add(wsWriteTimeout))
	c.mu.Unlock()
	_ = c.conn.Close()
}

// wsControl is one frame off a socket's read side: its type plus the raw payload. The reader decodes
// only the envelope, so each handler unmarshals the typed frame it cares about instead of guessing
// which of dto's ten arrived.
type wsControl struct {
	messageType int    // websocket.TextMessage or websocket.BinaryMessage
	body        []byte // the frame payload
	kind        string // for a parseable text frame, its "type"; "" for binary or non-JSON text
}

// wsReadFrames drains one socket's read side into out, and closes out when the socket dies. It is the
// single reader every handler needs; gorilla permits exactly one concurrent reader, so the handler
// that calls it must not also read.
func wsReadFrames(c *wsConn, out chan<- wsControl) {
	defer close(out)
	for {
		messageType, body, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		control := wsControl{messageType: messageType, body: body}
		if messageType == websocket.TextMessage {
			var envelope dto.WsFrame
			if json.Unmarshal(body, &envelope) == nil && envelope.V == wsProtocolVersion {
				control.kind = envelope.Type
			}
		}
		out <- control
	}
}

// wsEnvelope builds the {"v":1,"type":…} half of a frame. Every dto frame embeds WsFrame *and*
// re-declares Type; the outer field is the one encoding wins on, so a handler sets both — the embedded
// one carries `v`, and leaving its Type empty would be a field the spec declares and the encoder omits.
func wsEnvelope(frameType string) dto.WsFrame {
	return dto.WsFrame{V: wsProtocolVersion, Type: frameType}
}

// wsErrorFrame is §13's error frame, the one shape all three channels share.
func wsErrorFrame(code, message string) dto.WsErrorFrame {
	return dto.WsErrorFrame{
		WsFrame: wsEnvelope("error"), Type: "error", Code: code, Message: message,
	}
}

// ——— §14's per-subject stream budget ———

// wsStreamChannels name the three §13 streams for the budget's bookkeeping.
const (
	wsChannelLive = "live"
	wsChannelLogs = "logs"
	wsChannelExec = "exec"
)

// wsStreams counts live sockets per subject and channel. It is package-level because Router's struct
// belongs to router.go, which this wave does not own; a package var is the same counter with a
// narrower declaration site, and §14's budgets are per subject rather than per router.
var wsStreams = struct {
	mu     sync.Mutex
	counts map[string]map[string]int
}{counts: make(map[string]map[string]int)}

// wsAcquireStream takes one slot of subject's budget for channel, or returns nil when the limit is
// reached. A limit <= 0 means unlimited and still returns a release, so every caller has one shape.
func wsAcquireStream(subject, channel string, limit int) func() {
	if subject == "" || limit <= 0 {
		return func() {}
	}
	wsStreams.mu.Lock()
	if wsStreams.counts[subject][channel] >= limit {
		wsStreams.mu.Unlock()
		return nil
	}
	if wsStreams.counts[subject] == nil {
		wsStreams.counts[subject] = make(map[string]int)
	}
	wsStreams.counts[subject][channel]++
	wsStreams.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			wsStreams.mu.Lock()
			defer wsStreams.mu.Unlock()
			if wsStreams.counts[subject] == nil {
				return
			}
			if wsStreams.counts[subject][channel]--; wsStreams.counts[subject][channel] <= 0 {
				delete(wsStreams.counts[subject], channel)
			}
			if len(wsStreams.counts[subject]) == 0 {
				delete(wsStreams.counts, subject)
			}
		})
	}
}

// wsSessionPod is the socket-side twin of sessions.go's sessionPod: it resolves the `session`
// identifier the two pre-upgrade §13 handlers (/ws/exec, /ws/logs) address and answers the same
// three branches sessionPod answers — 404 for an unknown name, the §1.3 envelope for anything the
// resolver raises, and — F1, the branch that was simply missing here — 404 for a pod whose
// namespace falls outside the caller's grant set. The last is the by-id enumeration-oracle ruling
// (sessionPod's comment states the rule) applied to the query string instead of the path: a
// member's "not yours" is a plain "no such session", never a denial that confirms the machine
// exists in another tenant's namespace. It runs *before* the upgrade on purpose: once 101 is on
// the wire there is no status code left to answer with, and the only remaining channels are a close
// code (which live.ts branches on — 4401/4402/4403 have their own meanings) and the audit log.
//
// It is not sessionPod itself, and cannot be: sessionPod takes the identifier from pathParam(req,
// "id"), the {id} of a REST route, while these handlers carry theirs in the `?session=` query, and
// reusing it would mean either forging a path parameter or forking it anyway. sessionPod's
// response writing *is* reusable shape — both handlers want the same pre-upgrade 404 body — so the
// helper resolves, scopes, and writes the two misses; what it takes as a parameter is only where
// the name came from.
//
// The scope it applies is r.sessionScope: nil for an admin or an anonymous (--auth off) caller,
// who pass every namespace; a non-nil set for an authenticated member, whose grant set is the
// whole ruling. Admins are unscoped by construction (sessionScope returns nil before reading
// Namespaces), so this cannot lock the admin fleet out.
func (r *Router) wsSessionPod(w http.ResponseWriter, req *http.Request, asked string) (*corev1.Pod, bool) {
	pod, err := r.resolvePod(asked)
	if err != nil {
		if kube.IsNotFound(err) {
			notFound(w, req, "session", asked)
			return nil, false
		}
		WriteAuthError(w, req, err)
		return nil, false
	}
	if scope := r.sessionScope(req); scope != nil && !scope[pod.Namespace] {
		// The same 404, naming the same caller's own string, as the unknown-name branch above:
		// one shape of answer for "absent" and "not yours", so the socket path is no oracle that
		// distinguishes them.
		notFound(w, req, "session", asked)
		return nil, false
	}
	return pod, true
}

// ——— §13.3 /api/v1/ws/exec ———

// handleWSExec is GET /api/v1/ws/exec (api.md §13.3, member): xterm.js over a socket bridged to the
// Kubernetes pods/exec SPDY stream with tty=true — the load-bearing parameter, because without it
// Kubernetes gives four multiplexed streams where xterm expects one merged byte stream.
//
// M10 gave the pipe a session (exechub.go): what this handler attaches is a wsExecHub session — one
// tmux, one ExecStream, one output fan — and the socket is one viewer of it. The subject, the
// machine name it names, the optional ?tab= label (WS1 — the third half of the terminal identity),
// and the ?resume= token it may carry say which session; first contact dials the stream through
// wsExecCommand, and every later contact attaches to whatever is already running. Detach — this socket closing — drops one viewer and nothing more: the session outlives
// its sockets, and the pump reports the end the one way it can, with the `exit` frame and a 1000
// close on every remaining socket.
//
// Binary frames are raw terminal bytes both ways; the one structured client frame is `resize`, which
// queues until the exec is attached (kube.ExecStream owns the queue, and building it before the stream
// starts is what makes the queue hold the SPA's opening resize instead of losing it). Inbound stdin is
// dropped server-side for a read-only subject (OQ-1) — with tty=true there is no read-only exec at the
// Kubernetes level, so the app's gate is the only place the rule can live.
//
// The audit half (F-07): router.go's auditWrite wrapper covers write methods only and this route is a
// GET, so the wrapper never sees it and the handler writes both rows itself through recordAction —
// exec.attach at attach, exec.detach when this socket closes: a row written after the shell exited
// reports the exit error; one written by a mid-run close reports a plain detach.
func (r *Router) handleWSExec(w http.ResponseWriter, req *http.Request) {
	query := req.URL.Query()
	session := query.Get("session")
	if session == "" {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "ws/exec requires a session query parameter")
		return
	}
	// The session is resolved before the upgrade so an unknown one is a 404 the client can read, not a
	// socket that dies after accepting it. resolvePod reads either spelling the API accepts — the
	// machine's name or the ordinal-0 pod its StatefulSet materialises (F109/F120) — so the socket a
	// page dials at the name it was handed does not depend on which of the two the URL carries. Both
	// error branches name the caller's own `session`. F1 added the third branch this route was
	// missing: wsSessionPod applies sessionScope here, so a pod in a namespace outside the caller's
	// grant set is the same pre-upgrade 404 an unknown one gets. (The comment that used to stand
	// here claimed the scope ruling lived "in the hub" — it never did: git log -S sessionScope is
	// empty on this file and on exechub.go, and a member could dial any watched namespace's pod.)
	pod, ok := r.wsSessionPod(w, req, session)
	if !ok {
		return
	}
	conn, err := r.wsUpgrade(w, req)
	if err != nil {
		r.wsLog().Warn("ws/exec upgrade failed", slog.String("error", err.Error()))
		return
	}
	c := &wsConn{conn: conn}
	// The connection is hijacked, so net/http does not own it and will not close it when the handler
	// returns: every path out of here has to. Before the hub made sessions persist the leak was one
	// hijacked connection per abandoned tab; with persistence, reload-and-reconnect is the normal
	// path and one leaked connection accumulates per reload. closeCode writes the close control
	// frame and closes on the paths that have a reason to say so; this is the floor under all of
	// them, including the ones where the peer is already gone and the write fails.
	defer func() { _ = conn.Close() }()
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		c.closeCode(wsCloseAuthFailed, "the request carries no authenticated subject")
		return
	}
	// The resume token: the shape check §13.1 turns 4402 on, serving exec alongside live. A
	// well-formed ts_ token the hub knows rejoins its session; anything else that is not a
	// well-formed token was not issued by this server, and the spec's instruction is to close
	// rather than guess.
	if resume := query.Get("resume"); resume != "" && !wsValidResumeToken(resume) {
		c.closeCode(wsCloseResumeRejected, "resume token is not a well-formed rt_ token")
		return
	}
	// WS1: ?tab= is the terminal identity's third half — see wsExecResolve. Validated here, before
	// anything is derived from it (F138's class): the label reaches a registry key (the row id), so
	// a closed alphabet and a length bound are the gate, not a sanitize-and-continue. The empty
	// label is the legacy bare dial; anything else outside the shape is refused post-upgrade with
	// 4400 — the handler owns the socket from here on, and 4400 is a code the SPA does not
	// retry, so the rejection is terminal rather than a reconnect loop.
	tab := query.Get("tab")
	if tab != "" && !wsExecLabelOK(tab) {
		c.closeCode(4400, "tab must be 1-16 characters of [a-z0-9-]")
		return
	}
	container := wsContainerName(pod, query.Get("container"))
	sess, created, limitHit := r.wsExecResolve(req.Context(), sub, pod, query.Get("resume"), tab)
	if limitHit {
		// §14, re-read by M10: the limit counts SESSIONS — "more means a leaked terminal is a
		// leaked fleet" — so this is a third session for the subject, not a third socket. Sockets
		// attaching to a counted session consume nothing and cannot trigger this close.
		//
		// WS1: with tabs a 4409 can also mean "you have two terminals open and asked for a third",
		// which no retry will fix — the SPA prints the reason once and stops rather than looping
		// (Terminal.tsx's F99 branch). The bare re-dial a client falls back to resolves the
		// keyless terminal, which is the same two-slot wall from the other side: the label
		// narrows which terminal, the budget is per subject across all of them.
		c.closeCode(wsCloseStreamLimit,
			fmt.Sprintf("the per-subject limit of %d concurrent exec sessions is reached", wsExecLimit))
		return
	}
	if created {
		// The stream's life is the SESSION's, not this handler's — exechub.go's own header: "the
		// session outlives its sockets … the stream stays open because tmux holds the shell's
		// bytes". Handing ExecStream req.Context() tied the two together: net/http cancels the
		// request context when this handler returns (the socket closing is what makes it return),
		// the SPDY dial went with it, the pump saw EOF and the hub dropped the session — so every
		// closed tab killed its terminal and every reload minted a fresh one, and the whole M10
		// reconnect protocol (resume tokens, byKey rejoin, tmux history) could never engage
		// against a real cluster.
		//
		// WithoutCancel (fd8eb9d) removed that coupling and left the stream with no owner at all:
		// nothing the manager had could end it, and a session with no sockets lived for the life of
		// the process holding both of its subject's §14 slots (F116). What the hub passes instead is
		// a context it owns — context.WithCancel(context.Background()), created in wsExecResolve —
		// so the stream still outlives the request AND has something that can close it: the idle
		// reaper, or abort on a failed dial. Both ends land in the pump's normal closing protocol.
		//
		// The nolint is the fix, not a way around the linter: contextcheck is right that this
		// context is not derived from the request, and it must not be. Both earlier shapes were
		// wrong in opposite directions — req.Context() killed the terminal with its socket, and
		// WithoutCancel(req.Context()) made the terminal immortal. The hub's own cancellable
		// context is the only one that is both.
		stream, err := r.deps.Kube.ExecStream(sess.dialContext(), kube.ExecRequest{ //nolint:contextcheck // the session's own context, by design — see above
			Pod:       session,
			Container: container,
			Command:   wsExecCommand(sess.appuser, sess.name),
			Actor:     sub.ID,
			TTY:       true, // §13.3: the merge that makes the bridge one byte stream.
		})
		if err != nil {
			// The reservation is returned with the failure: a session that never opened holds
			// neither a slot nor a registry entry after abort.
			sess.abort(err)
			if apierrors.IsForbidden(err) {
				// §13.3: "a denied pods/exec create closes 4403 before any SPDY call". The app's own
				// role gate lives in routes.go (a member row), so the denial this handler can observe
				// is the Kubernetes one, and it surfaces from the dial.
				c.closeCode(wsCloseRoleDenied, "pods/exec is denied for this subject")
				return
			}
			_ = c.writeJSON(wsErrorFrame("exec_failed", err.Error()))
			c.closeCode(wsCloseNormal, err.Error())
			return
		}
		sess.adopt(stream, r)
	} else {
		// A session another handler is still dialing: wait for it to open, and if its dial failed,
		// report it the way its creator would have.
		<-sess.ready
		if err := sess.openError(); err != nil {
			_ = c.writeJSON(wsErrorFrame("exec_failed", err.Error()))
			c.closeCode(wsCloseNormal, err.Error())
			return
		}
	}

	// The frame protocol's opening: one `exec` frame at attach. Its pid is the session's id — the
	// ts_ terminal-session row's id — so every socket of the session, and every socket that ever
	// rejoins it, prints the same "attached · pid …". Kubernetes reports no process id over
	// pods/exec; the row is what stands in for one.
	//
	// F123: the seat joins the fan gated, and the gate opens only once this frame is on the wire.
	// The pump has been running since adopt and can fan output to this socket in the window between
	// attach and this write — the mutex keeps the frames uncorrupted but never says which came
	// first, and the client reads the pid off the first one it is told is the exec frame. Queued
	// frames (output, and the exit frame if the shell dies in the window) drain behind this write,
	// in order, when prime runs below.
	seat := &execAttachment{conn: c, container: container}
	sess.attach(seat)
	if sess.reapedNow() {
		// F116's one race: resolve handed this socket back a session that the idle reaper closed in
		// the microseconds since — resolve checked joinable() a heartbeat too early. Attaching to it
		// would print an exec frame for a session with no stream behind it and then send nothing
		// ever, so the socket is turned away with the code the SPA already reconnects on. A fresh
		// dial mints a fresh session; nothing here is lost but the shell's scrollback, and only in
		// the window where that shell has been idle for five minutes.
		sess.detach(c)
		c.closeCode(wsCloseNormal, "exec session ended while reconnecting")
		return
	}
	r.markTerminalSeen(req.Context(), sess)
	_ = c.writeJSON(dto.WsExecFrame{
		WsFrame: wsEnvelope("exec"), Type: "exec", Pid: sess.id, StartedAt: rfc3339(sess.started),
		// WS1: the label the tab dialled under, so a client keeping N tabs open can pair
		// each frame's session with the tab that asked for it. Absent on a bare dial.
		Tab: sess.label,
	})
	// F123: the exec frame is out — open the seat's gate so the frames the session queued for this
	// socket (output, and the end frames if the shell already died) flow behind it, in order. A
	// failed queued write means the socket is gone; unseat it here the way fanOut unseats on a
	// failed write, and let the read loop end report the detach.
	if err := seat.prime(); err != nil {
		sess.detach(c)
	}
	r.recordAction(req, wsAuditEvent("exec.attach", sub, session, container, "ok",
		map[string]any{"pid": sess.id,
			"command": strings.Join(wsExecCommand(sess.appuser, sess.name), " ")}))

	// The socket's read side moves to its own goroutine; gorilla permits one reader and one writer,
	// and the pump on the write side is not this handler.
	controls := make(chan wsControl, 8)
	go wsReadFrames(c, controls)

	// OQ-1: a read-only subject gets a terminal it cannot type into. The frames are dropped here rather
	// than hidden in the UI because "the mobile client doesn't type" is a convention any websocat
	// bypasses.
	readOnly := sub.Role == auth.RoleReadOnly

	for control := range controls {
		resize, stdin := wsExecInbound(control, readOnly)
		if resize != nil {
			_ = sess.resize(uint16(resize.Cols), uint16(resize.Rows))
			continue
		}
		if len(stdin) > 0 {
			_, _ = sess.stdinWrite(stdin)
		}
	}

	// This socket died — closed by its user mid-run, or by the pump's close when the session ended.
	// It unseats from the fan and reports its detach. The session survives the close either way;
	// only the row differs: after the end it carries the exit error, mid-run it says "ok".
	sess.detach(c)
	sess.mu.Lock()
	ended, streamErr := sess.ended, sess.streamErr
	sess.mu.Unlock()
	result := "ok"
	if ended && streamErr != nil {
		result = "error"
	}
	extra := map[string]any{"pid": sess.id}
	if ended {
		code, known := kube.ExecExitCode(streamErr)
		if known {
			extra["exitCode"] = strconv.FormatInt(code, 10)
		}
		if streamErr != nil {
			extra["error"] = streamErr.Error()
		}
	}
	r.recordAction(req, wsAuditEvent("exec.detach", sub, session, container, result, extra))
}

// wsAuditEvent builds the §10 row §13.3 requires for an exec. The action names are logx's `exec.*`
// namespace (exec.attach, exec.detach) rather than the "ws.exec" auditActionForPath would derive from
// the route: that derivation only runs inside router.go's auditWrite wrapper, which covers write
// methods, and /ws/exec is a GET — so the handler names the action itself instead of inheriting a
// string the spec's namespace does not use.
func wsAuditEvent(action string, sub auth.Subject, session, container, result string, extra map[string]any) logx.AuditEvent {
	return logx.AuditEvent{
		Event:     action,
		Action:    action,
		Actor:     sub.ID,
		ActorMode: string(sub.Credential),
		Session:   session,
		Target:    session + "/" + container,
		Result:    result,
		Extra:     extra,
	}
}

// wsExecID mints an exec id. M10 promoted the `exec` frame's pid to the ts_ row's id — see
// wsExecResolve — so this no longer mints it per connect; what it mints is the id of a Router
// assembled without a Store, the one configuration with no terminal table to take a pid from.
func wsExecID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "exec_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "exec_" + hex.EncodeToString(b[:])
}

// wsExecInbound classifies one frame off an exec socket's read side into the two things §13.3 defines
// there: a `resize` to forward, or stdin bytes to write. It returns exactly one of the two.
//
// The third outcome is OQ-1's: a read-only subject's keystrokes are dropped server-side, because with
// tty=true Kubernetes has no read-only exec and the app's gate is the only place the rule can live.
//
// Text that is not a v1 envelope counts as stdin. §13.3's table now records that keystrokes ride either
// frame type (WP65 closed FOLLOW-UPS F17), and the handler accepts both because the SPA's xterm.js
// binding sends text (web/src/components/Terminal.tsx:107) — so neither side has to change. Text that
// *is* a v1 envelope but not a resize (a frame the client echoed back, say) is neither, and is dropped.
func wsExecInbound(control wsControl, readOnly bool) (*dto.WsResizeFrame, []byte) {
	if control.messageType == websocket.TextMessage {
		switch control.kind {
		case "resize":
			var resize dto.WsResizeFrame
			if json.Unmarshal(control.body, &resize) != nil || resize.Type != "resize" {
				return nil, nil
			}
			return &resize, nil
		case "":
			if readOnly {
				return nil, nil
			}
			return nil, control.body
		default:
			return nil, nil
		}
	}
	if readOnly {
		return nil, nil
	}
	return nil, control.body
}

// ——— §13.2 /api/v1/ws/logs ———

// handleWSLogs is GET /api/v1/ws/logs (api.md §13.2, read-only): the pods/log follow=true bridge,
// batched at max 200 lines or 250 ms, with the container switchable mid-stream through a
// WsSwitchFrame so the client never re-dials, and a stream-end frame carrying the reason.
func (r *Router) handleWSLogs(w http.ResponseWriter, req *http.Request) {
	query := req.URL.Query()
	session := query.Get("session")
	if session == "" {
		WriteErrorf(w, req, http.StatusBadRequest, "invalid_request", "ws/logs requires a session query parameter")
		return
	}
	// As in /ws/exec: either spelling resolves (F109/F120), the miss is a pre-upgrade 404 naming the
	// caller's own `session`, and F1 adds the scope ruling — a pod in a namespace outside the
	// caller's grant set is the same 404, before the upgrade, exactly as sessionPod answers it by id.
	// Everything below then reads the *pod*, so the stream and its re-reads cannot disagree about
	// which machine the socket is watching.
	pod, ok := r.wsSessionPod(w, req, session)
	if !ok {
		return
	}
	conn, err := r.wsUpgrade(w, req)
	if err != nil {
		r.wsLog().Warn("ws/logs upgrade failed", slog.String("error", err.Error()))
		return
	}
	c := &wsConn{conn: conn}
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		c.closeCode(wsCloseAuthFailed, "the request carries no authenticated subject")
		return
	}
	release := wsAcquireStream(sub.ID, wsChannelLogs, wsLogsLimit)
	if release == nil {
		c.closeCode(wsCloseStreamLimit,
			fmt.Sprintf("the per-subject limit of %d concurrent log streams is reached", wsLogsLimit))
		return
	}
	defer release()
	r.serveWSLogs(c, req, pod, query)
}

// serveWSLogs owns one log socket: it opens a container's stream, hands it to the pump, and on a
// container switch reopens the upstream read without touching the socket — §13.2's "the client
// connection never re-dials, it is independent of the k8s read it bridges".
func (r *Router) serveWSLogs(c *wsConn, req *http.Request, pod *corev1.Pod, query url.Values) {
	// pod.Name, not query's `session`. handleWSLogs resolved the caller's spelling already (F120), and
	// every read from here on must read the object that resolution landed on: re-reading the typed name
	// would look up a StatefulSet that is not a pod, miss, and report `pod_replaced` on a machine that
	// is sitting there perfectly well. `asked` is the name the caller typed; it reaches a message only,
	// so the socket says what the client asked for while everything it reads is the pod.
	session := pod.Name
	asked := query.Get("session")
	container := wsContainerName(pod, query.Get("container"))

	// §13.2's error path: previous=true with no previous instance is reported and then ignored — the
	// SPA "falls back to current logs with a toast", so the stream continues.
	if wsParamBool(query, "previous") && !wsHasPrevious(pod, container) {
		_ = c.writeJSON(wsErrorFrame("previous_unavailable",
			fmt.Sprintf("container %s in session %s has no previous instance", container, asked)))
	}

	controls := make(chan wsControl, 8)
	go wsReadFrames(c, controls)

	for {
		current, err := r.deps.Kube.GetPod(session)
		if err != nil {
			// The pod vanished between two reads: report the end the spec has for that and stop.
			_ = c.writeJSON(dto.WsEndFrame{
				WsFrame: wsEnvelope("end"), Type: "end", Reason: wsEndPodReplaced, Container: container,
			})
			c.closeCode(wsCloseNormal, "session "+asked+" is gone")
			return
		}
		lines, closer, err := r.openWSLogStream(req.Context(), wsLogQuery(query, session, container))
		if err != nil {
			_ = c.writeJSON(wsErrorFrame("log_unavailable", err.Error()))
			c.closeCode(wsCloseNormal, err.Error())
			return
		}
		endReason, switchedTo := r.pumpWSLogs(c, container, current.UID, lines, controls, query)
		_ = closer.Close()
		if switchedTo == "" {
			if endReason != "" {
				_ = c.writeJSON(dto.WsEndFrame{
					WsFrame: wsEnvelope("end"), Type: "end", Reason: endReason, Container: container,
				})
			}
			c.closeCode(wsCloseNormal, "log stream ended")
			return
		}
		container = switchedTo
	}
}

// pumpWSLogs runs one container's worth of §13.2: accumulate, flush at 200 lines or 250 ms, and stop
// at either a stream end or a container switch. It returns the end reason (empty when the client
// switched instead, or when the socket died mid-batch) and the container the client switched to (empty
// otherwise). The `switched` frame is written here because this is where the last line's timestamp —
// the frame's `since` — is known.
func (r *Router) pumpWSLogs(c *wsConn, container string, podUID types.UID, lines <-chan dto.LogLine, controls <-chan wsControl, query url.Values) (string, string) {
	batch := make([]dto.LogLine, 0, wsLogBatchMaxLines)
	ticker := time.NewTicker(wsLogBatchWindow)
	defer ticker.Stop()
	idle := time.NewTimer(wsLogsIdleAfter)
	defer idle.Stop()
	resetIdle := func() {
		if !idle.Stop() {
			select {
			case <-idle.C:
			default:
			}
		}
		idle.Reset(wsLogsIdleAfter)
	}

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := c.writeJSON(dto.WsLinesFrame{
			WsFrame: wsEnvelope("lines"), Type: "lines", Container: container, Lines: batch,
		})
		batch = batch[:0]
		return err
	}

	for {
		select {
		case line, ok := <-lines:
			if !ok {
				// The upstream read ended. Flush what is buffered first: a frame lost to a clean end is
				// a line the user never sees, and §13.2's end frame promises the stream's content.
				if err := flush(); err != nil {
					return "", ""
				}
				return r.wsLogEndReason(query.Get("session"), podUID), ""
			}
			batch = append(batch, line)
			resetIdle()
			if len(batch) >= wsLogBatchMaxLines {
				if err := flush(); err != nil {
					return "", ""
				}
			}
		case <-ticker.C:
			if err := flush(); err != nil {
				return "", ""
			}
		case <-idle.C:
			if err := flush(); err != nil {
				return "", ""
			}
			return wsEndIdle, ""
		case control, ok := <-controls:
			if !ok {
				return "", "" // the socket closed; there is nobody left to send to.
			}
			if control.kind != "switch" {
				continue
			}
			var sw dto.WsSwitchFrame
			if err := json.Unmarshal(control.body, &sw); err != nil || sw.Container == "" {
				continue
			}
			if err := flush(); err != nil {
				return "", ""
			}
			// §13.2's switched frame: `position` says whether the new stream starts at live tail or at
			// a since boundary — which is the caller's own `since` when it asked for one, and the
			// reason the new read is opened with the same window.
			switched := dto.WsSwitchedFrame{
				WsFrame: wsEnvelope("switched"), Type: "switched", Container: sw.Container, Position: "tail",
			}
			if since := query.Get("since"); since != "" {
				switched.Position = "since"
				switched.Since = since
			}
			_ = c.writeJSON(switched)
			return "", sw.Container
		}
	}
}

// wsLogEndReason names which §13.2 end reason a finished pods/log read reports.
//
// The spec offers pod_replaced, log_truncated and idle. idle is the timer's answer (the pump's own
// silence window), so a read that ended with data on the table is one of the other two: the pod is
// gone or its UID moved → pod_replaced, which is the signal the SPA auto-reconnects on. Anything else
// — the API server closed a follow stream that had not gone idle — reports log_truncated, the only
// remaining value that is not a lie. The spec's enum has no "the log simply ended" value.
//
// resolvePod, not GetPod: `session` here is whatever the query carried, and a miss answers
// pod_replaced — "the machine you were watching was replaced", the signal the SPA reconnects on.
// Under the set's spelling a bare GetPod always misses, so a clean stream end would have been
// reported as a replacement that never happened (F120). Resolving both spellings keeps the answer
// about the UID, which is the only thing this function is comparing.
func (r *Router) wsLogEndReason(session string, startUID types.UID) string {
	pod, err := r.resolvePod(session)
	if err != nil || pod.UID != startUID {
		return wsEndPodReplaced
	}
	return wsEndLogTruncated
}

// openWSLogStream opens one pods/log read and hands back the lines it produces, plus a closer that is
// safe to call from two places.
//
// The goroutine exists because the pump has to select over three sources (upstream lines, control
// frames, the batch timer) and a blocking Read cannot be selected over. Closing the returned closer is
// what ends a read early — a container switch does exactly that — and the goroutine's own Close is the
// same call, guarded so the underlying stream is closed once.
func (r *Router) openWSLogStream(ctx context.Context, req kube.PodLogsRequest) (<-chan dto.LogLine, io.Closer, error) {
	stream, err := r.deps.Kube.PodLogs(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	closer := &wsOnceCloser{closer: stream}
	lines := make(chan dto.LogLine)
	go func() {
		defer close(lines)
		defer func() { _ = closer.Close() }()
		scanner := bufio.NewScanner(stream)
		scanner.Buffer(nil, wsLogMaxLineBytes)
		for scanner.Scan() {
			line := wsParseLogLine(scanner.Text(), req.Timestamps)
			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	return lines, closer, nil
}

// wsOnceCloser makes a stream's Close safe from two callers: the pump that switches containers and the
// reader goroutine that ends when the read fails. kube's logStream deletes a metrics series in Close,
// and a double close of a real stream is an error worth not producing.
type wsOnceCloser struct {
	once   sync.Once
	closer io.Closer
}

func (c *wsOnceCloser) Close() error {
	var err error
	c.once.Do(func() { err = c.closer.Close() })
	return err
}

// wsParseLogLine turns one line of a pods/log stream into a dto.LogLine.
//
// With timestamps=true the API server prefixes each line with its RFC3339 instant and a space, which
// is the only way the DTO's `ts` can be truthful; without it the line is stamped with the server's
// clock. When the prefix parses, `stream` is read from the line — §13.2's frame example carries
// "stream": "stderr", so the field is a fact about the line, not an assumption — and `text` is the
// message alone.
//
// WP44: the prefix cut is sessions.go's parseLogLineParts, the REST tail's parser, so the two
// transports render one line the same way. Before WP44 this half cut only the timestamp, so its
// `text` still carried a leading "stdout " while the REST half's did not — the same pod's log
// rendered one way over REST and another over the WebSocket (WP43 reported it, and
// e2e/journeys/05-logs.spec.ts documents the divergence in its own comment).
//
// The unparseable fallback kept two differences, and WP66 settled the second. The line keeps its
// whole text in both parsers; `ts` still differs **by design** — the two halves read different
// clocks: the REST tail's timestamps all come from the line's own prefix, so a line the cut cannot
// split honestly has none, while a streaming socket knows when the line *arrived* even when the
// line is unlabelled, so it stamps the server's clock. And `stream` no longer differs: when no
// prefix can be read the stream is unknown, and the fallback answers "" exactly as the REST half
// does. It used to answer "stdout" — a confident guess standing in for a missing label — because
// the DTO declares the field and it had to be filled with something; the REST projection, which
// declared the same field, answered empty for the same case, and the REST half is the reason (F18).
func wsParseLogLine(text string, timestamps bool) dto.LogLine {
	if timestamps {
		if ts, stream, msg, ok := parseLogLineParts(text); ok {
			return dto.LogLine{Ts: rfc3339(ts), Stream: stream, Text: msg}
		}
	}
	return dto.LogLine{Ts: nowString(), Text: text}
}

// wsLogQuery builds the pods/log request for one container from the connect query string. The REST
// endpoint's parameters and the WS ones are the same set (openapi's LogContainer/LogTail/LogSince/
// LogPrevious), so one builder serves both shapes; Follow and Timestamps are what make the WS read a
// stream rather than a tail.
func wsLogQuery(query url.Values, session, container string) kube.PodLogsRequest {
	req := kube.PodLogsRequest{
		Pod:        session,
		Container:  container,
		Tail:       wsIntParam(query, "tail", wsLogDefaultTail),
		Previous:   wsParamBool(query, "previous"),
		Timestamps: true,
		Follow:     true,
	}
	if since, err := parseTimestamp(query.Get("since")); err == nil && !since.IsZero() {
		// kube derives sinceSeconds from a duration, so the window is "how far back", not the instant.
		req.Since = time.Since(since)
	}
	return req
}

// wsContainerName resolves an empty container parameter to the pod's first container, which is the
// same resolution kube.PodLogs performs — done here as well because the frames name the container and
// the frame's value has to be the resolved one, not the empty string the client sent.
func wsContainerName(pod *corev1.Pod, requested string) string {
	if requested != "" {
		return requested
	}
	if len(pod.Spec.Containers) == 0 {
		return ""
	}
	return pod.Spec.Containers[0].Name
}

// wsHasPrevious reports whether a container has a previous instance to serve with previous=true —
// which is what decides the spec's previous_unavailable error. pods/log answers previous=true from the
// container's last state, so the honest check is the restart count or a populated lastState; a pod
// that has never restarted has no previous instance and the API server would answer the same request
// with "previous log not found".
func wsHasPrevious(pod *corev1.Pod, container string) bool {
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name != container {
			continue
		}
		last := status.LastTerminationState
		return status.RestartCount > 0 || last.Terminated != nil || last.Running != nil || last.Waiting != nil
	}
	return false
}

// wsParamBool reads a boolean query parameter in the three shapes clients actually send.
func wsParamBool(query url.Values, name string) bool {
	switch strings.ToLower(strings.TrimSpace(query.Get(name))) {
	case "true", "1", "yes":
		return true
	default:
		return false
	}
}

// wsIntParam reads a non-negative integer query parameter, falling back to def.
func wsIntParam(query url.Values, name string, def int64) int64 {
	raw := strings.TrimSpace(query.Get(name))
	if raw == "" {
		return def
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return def
	}
	return value
}

// ——— §13.1 /api/v1/ws/live ———

// handleWSLive is GET /api/v1/ws/live (api.md §13.1, read-only): the multiplexed live-state stream the
// SPA reads instead of polling the session list (OQ-5: one connection, all subscribed resources).
//
// The contract is hello → snapshot → deltas, debounced at 2 s, with a protocol ping every 30 s and a
// silent client dropped after 90 s. Resume is the design-heavy half: the server issues a resumeToken,
// keeps a ring buffer of the last 500 frames (or 5 minutes) per resource behind it, and on reconnect
// replays from that buffer instead of re-snapshotting — falling back to snapshots flagged
// resynced: true when the buffer no longer covers the client's position. A malformed token closes
// 4402, which is the branch live.ts's onclose handles by clearing sessionStorage.
func (r *Router) handleWSLive(w http.ResponseWriter, req *http.Request) {
	query := req.URL.Query()
	resume := query.Get("resume")
	conn, err := r.wsUpgrade(w, req)
	if err != nil {
		r.wsLog().Warn("ws/live upgrade failed", slog.String("error", err.Error()))
		return
	}
	c := &wsConn{conn: conn}
	// As in handleWSExec: the connection is hijacked, so the handler owns closing it. Live's loop
	// returns without a close on three of its exits (the client's socket died, a delta write failed,
	// a ping failed), and each of those left the hijacked connection open for the process's life.
	defer func() { _ = conn.Close() }()
	sub, ok := auth.SubjectFrom(req)
	if !ok {
		c.closeCode(wsCloseAuthFailed, "the request carries no authenticated subject")
		return
	}
	// The token is validated before anything is sent, because §13.1's answer to a malformed one is a
	// close, not a frame: the SPA then reconnects without resume.
	if resume != "" && !wsValidResumeToken(resume) {
		c.closeCode(wsCloseResumeRejected, "resume token rejected")
		return
	}
	// §14 sets no concurrent limit on /ws/live, so this is the unlimited branch — the shape is kept so
	// adding a limit later is a constant, not a new code path.
	release := wsAcquireStream(sub.ID, wsChannelLive, wsLiveLimit)
	if release == nil {
		c.closeCode(wsCloseStreamLimit, "the per-subject live stream limit is reached")
		return
	}
	defer release()

	// F140: the scope is resolved per *connect*, the way grants are, and recorded on the state —
	// the same reason the role is (a token resumes into a state that outlives the socket that
	// minted it, so state is where a per-connection property that the projection closures need
	// belongs). A resume keeps the scope it connected with, exactly as the state keeps the role it
	// was created with; reconnecting re-resolves the subject, so a *new* connect after a revocation
	// carries the narrower set and re-snapshots with it. sessionScope takes the request; the
	// subject is already resolved here, so the shared sessionScopeFor does the ruling.
	state, resynced := wsLiveResume(sub, r.sessionScopeFor(sub), resume)
	_ = c.writeJSON(dto.WsHelloFrame{
		WsFrame:     wsEnvelope("hello"),
		Type:        "hello",
		ResumeToken: state.token,
		ServerTime:  nowString(),
		Resources:   state.subscribed,
	})

	// §13.1's step 2 is the client's `subscribe`, and "omitted = all". The SPA never sends one, so the
	// server does not wait for it: it starts from the full set the subject may see and narrows if a
	// subscribe arrives later (which re-snapshots whatever the client added).
	for _, resource := range state.subscribed {
		if resume != "" {
			if frames, ok := state.rings[resource].replay(query.Get("since")); ok {
				for _, frame := range frames {
					_ = c.writeJSON(frame)
				}
				continue
			}
			resynced = true
		}
		snapshot, err := r.wsLiveSnapshot(req.Context(), state, resource, resynced)
		if err != nil {
			_ = c.writeJSON(wsErrorFrame("internal", err.Error()))
			c.closeCode(wsCloseNormal, err.Error())
			return
		}
		_ = c.writeJSON(snapshot)
	}

	controls := make(chan wsControl, 8)
	go wsReadFrames(c, controls)
	ping := time.NewTicker(wsLivePingInterval)
	defer ping.Stop()
	poll := time.NewTicker(wsLivePollInterval)
	defer poll.Stop()

	var lastPong atomic.Int64
	lastPong.Store(time.Now().UnixNano())
	c.conn.SetPongHandler(func(string) error {
		lastPong.Store(time.Now().UnixNano())
		return nil
	})

	for {
		select {
		case control, ok := <-controls:
			if !ok {
				return // the socket closed.
			}
			if control.kind != "subscribe" {
				continue
			}
			var sub dto.WsSubscribeFrame
			if err := json.Unmarshal(control.body, &sub); err != nil {
				continue
			}
			added, refused := state.subscribe(sub.Resources)
			for _, resource := range refused {
				// §13.1's error example verbatim in shape: the subscription continues, the refused
				// resource is answered with an error frame naming the role and the resource.
				_ = c.writeJSON(wsErrorFrame("forbidden",
					fmt.Sprintf("role %s cannot subscribe to resource %s", state.role, resource)))
			}
			for _, resource := range added {
				snapshot, err := r.wsLiveSnapshot(req.Context(), state, resource, false)
				if err != nil {
					continue
				}
				_ = c.writeJSON(snapshot)
			}
		case <-poll.C:
			deltas, err := r.wsLivePoll(req.Context(), state)
			if err != nil {
				_ = c.writeJSON(wsErrorFrame("internal", err.Error()))
				c.closeCode(wsCloseNormal, err.Error())
				return
			}
			for _, delta := range deltas {
				if err := c.writeJSON(delta); err != nil {
					return
				}
			}
		case <-ping.C:
			if err := c.ping(); err != nil {
				return
			}
			// §13.1: "a client silent for 90s is dropped". The browser answers a protocol ping
			// automatically, so the pong is the liveness signal; there is no custom close code for a
			// timeout, so this is a normal 1000 with the reason in the payload.
			if time.Since(time.Unix(0, lastPong.Load())) > wsLiveSilence {
				c.closeCode(wsCloseNormal, "no response from the client for 90s")
				return
			}
		}
	}
}

// wsLiveLimit is §14's live-stream budget. The table names limits for exec and logs only, so this is
// 0 — unlimited — and exists as a named constant so the day a number is chosen it is chosen here.
const wsLiveLimit = 0

// wsLiveResource is one resource the live stream can snapshot and diff, plus the role its subscription
// needs. §13.1's error example is a read-only subject told it "cannot subscribe to resource audit",
// which is the role table applied to a subscription rather than to a route.
type wsLiveResource struct {
	name string
	min  auth.Role
	// items projects the resource into the same shape as its REST projection, as a map so the frame's
	// `items` field (declared []map[string]any) can carry it without a per-resource switch.
	//
	// F140 gave the closure the state, not a request: the resource fires from the handler's initial
	// snapshot loop, from a subscribe frame's, and from every 2 s poll — the last two have no request
	// at all — so a request-shaped parameter could not carry the subject to a poll. What the
	// projection needs of the caller is the scope recorded on the state at connect time, and that is
	// what the state carries.
	items func(*Router, *wsLiveState, context.Context) ([]map[string]any, error)
}

// wsScopedInScope reports whether pod is inside the scope a live projection may project. F140: this
// is the row filter handleSessions runs (`scope != nil && !scope[pod.Namespace]`), at the one place
// its `scope` variable used to be unreachable — a resource closure projecting a ListPods() result
// with no caller in scope of any kind. The nil branch is sessionScope's own: nil *is* the unscoped
// answer (an admin, an anonymous --auth off caller, or a test Router with no auth at all), and
// every namespace is in scope there, so admins are not locked out and --auth off is unchanged.
func (r *Router) wsScopedInScope(scope map[string]bool, pod *corev1.Pod) bool {
	return scope == nil || scope[pod.Namespace]
}

// wsLiveResources is what /ws/live serves today.
//
// `drift` joined here in wave 23 (F19): the excuse for its absence — that §4.5's per-session drift
// computation did not exist to be advertised — expired when handleSessionDrift landed, and the
// comparison now lives in sessions.go's driftReport, which both the REST route and this projection
// read. The spec's §13.1 hello example lists all three names, so hello no longer advertises a
// resource the server cannot serve. Its items are the REST drift DTO per session — one entry per
// pod, the same rule the sessions entry follows — with one key the DTO does not carry: `id`, the
// identity wsIndexByID diffs every resource by. The drift DTO spells that identity sessionId, so
// ws.go supplies the `id` alias beside it rather than renaming a field the REST route declares.
//
// The cost is stated honestly: every snapshot and every 2 s poll re-runs the comparison for every
// pod. The comparison used to read one Secret per secret reference straight from the API — the same
// reads the per-session REST route makes, multiplied by connections (F37) — and since WP74 the
// reads are watch-maintained: the three names the Role grants are served by three name-scoped
// Secret informers in internal/kube, so a hit records no API call at all and only a reference to a
// Secret outside that set still makes a by-name GET. Per-connection multiplication now multiplies
// informer reads, not API requests.
var wsLiveResources = []wsLiveResource{
	{
		name: "sessions",
		min:  auth.RoleReadOnly,
		// F140: ListPods returns every pod in every watched namespace — the F137 shape, one route
		// over — so the projection filters with the scope recorded on the state, the same rule
		// handleSessions runs on the REST list. Filtering here, at the projection, is what filters
		// the *stream*: wsLivePoll re-runs items() every 2 s and diffs against the last filtered
		// index, so an out-of-scope pod never appears as an add or an update delta, and a pod whose
		// grant is revoked mid-connection leaves the set and is answered with a delete — the
		// snapshot and the stream cannot disagree, because they are the same function.
		items: func(r *Router, state *wsLiveState, _ context.Context) ([]map[string]any, error) {
			pods, err := r.deps.Kube.ListPods()
			if err != nil {
				return nil, err
			}
			scope := state.grantScope()
			items := make([]map[string]any, 0, len(pods))
			for _, pod := range pods {
				if !r.wsScopedInScope(scope, pod) {
					continue
				}
				item, err := wsAsMap(r.sessionSummary(pod))
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			return items, nil
		},
	},
	{
		name: "drift",
		// The §4.5 route is RoleReadOnly in auth's table, so a read-only subject may subscribe to the
		// stream of it — the same permission the REST endpoint grades.
		//
		// F140: drift filters identically to sessions, on purpose rather than by symmetry. The
		// drift report names the pod and compares it field-by-field against its owner template —
		// more tenant-identifying, not less, than a summary — and the REST twin (handleSessionDrift
		// → sessionPod) answers 404 for a session outside the caller's grant set. A resource that
		// answered for pods the same caller's {id} routes refuse would make the socket strictly
		// broader than REST, which is the one direction the scoping ruling never allows.
		min: auth.RoleReadOnly,
		items: func(r *Router, state *wsLiveState, ctx context.Context) ([]map[string]any, error) {
			pods, err := r.deps.Kube.ListPods()
			if err != nil {
				return nil, err
			}
			scope := state.grantScope()
			items := make([]map[string]any, 0, len(pods))
			for _, pod := range pods {
				if !r.wsScopedInScope(scope, pod) {
					continue
				}
				report, err := r.driftReport(ctx, pod)
				if err != nil {
					return nil, err
				}
				item, err := wsAsMap(report)
				if err != nil {
					return nil, err
				}
				// wsIndexByID keys a projection by `id`, and the drift DTO spells it sessionId; the
				// delta's id is the pod name either way.
				item["id"] = report.SessionID
				items = append(items, item)
			}
			return items, nil
		},
	},
	{
		name: "audit",
		min:  auth.RoleAdmin,
		items: func(r *Router, _ *wsLiveState, ctx context.Context) ([]map[string]any, error) {
			if r.deps.Store == nil {
				return nil, fmt.Errorf("api: the live audit resource needs a Store")
			}
			events, _, err := r.deps.Store.Audit().List(ctx, store.AuditQuery{Limit: wsLiveAuditLimit})
			if err != nil {
				return nil, err
			}
			items := make([]map[string]any, 0, len(events))
			for _, event := range events {
				item, err := wsAsMap(event)
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			return items, nil
		},
	},
}

// wsLiveResourceByName resolves a resource name from the declared set.
func wsLiveResourceByName(name string) (wsLiveResource, bool) {
	for _, resource := range wsLiveResources {
		if resource.name == name {
			return resource, true
		}
	}
	return wsLiveResource{}, false
}

// wsLiveState is one live stream's §13.1 state: what it subscribes to, the seq each resource's deltas
// have reached, the resume rings behind the token, and the last projection the diff is computed
// against. It outlives the socket it was created on when a client resumes into it, which is why it is
// reachable through the registry rather than through the connection.
type wsLiveState struct {
	token string
	// role is the subject's role, kept so a later subscribe frame can be checked against it. The role is
	// resolved per request (api.md §2.3), so a resume can in principle arrive with a different one; the
	// state keeps the role it was created with, which is the role its snapshots were built under.
	role auth.Role
	// scope is the caller's grant-set namespace set, resolved per connect by sessionScopeFor and nil
	// for the unscoped populations (an admin, an --auth off caller). F140: it lives beside the role
	// for the same reason and under the same rule — the projection closures fire from polls, which
	// carry no request, so the scope has to outlive the connect that resolved it. A resume keeps the
	// scope it connected with; a *new* connect (including one after a mid-connection revocation)
	// resolves the current subject and re-snapshots under the narrower set, at which point the diff
	// the next poll runs answers the pods that left with deletes.
	scope map[string]bool

	mu         sync.Mutex
	subscribed []string
	seq        map[string]int64
	rings      map[string]*wsLiveRing
	seen       map[string]map[string]map[string]any
}

// wsLiveNewState builds the state for a fresh connection: every resource the subject's role allows,
// projected under the scope the connect resolved (nil = unscoped; see wsLiveState.scope).
func wsLiveNewState(sub auth.Subject, scope map[string]bool) *wsLiveState {
	state := &wsLiveState{
		token:      wsNewResumeToken(),
		role:       sub.Role,
		scope:      scope,
		seq:        make(map[string]int64),
		rings:      make(map[string]*wsLiveRing),
		seen:       make(map[string]map[string]map[string]any),
		subscribed: wsLiveVisible(sub),
	}
	for _, resource := range state.subscribed {
		state.rings[resource] = newWSLiveRing()
	}
	return state
}

// wsLiveVisible lists the resources a subject may subscribe to — the role check §13.1's error frame
// expresses.
func wsLiveVisible(sub auth.Subject) []string {
	visible := make([]string, 0, len(wsLiveResources))
	for _, resource := range wsLiveResources {
		if sub.Role.AtLeast(resource.min) {
			visible = append(visible, resource.name)
		}
	}
	return visible
}

// subscribe narrows the subscription to resources, returning the ones newly subscribed so the caller can
// snapshot them and the ones the subject's role refuses. §13.1 puts a refusal on the socket as an error
// frame ("role read-only cannot subscribe to resource audit") and the subscription itself continues, so
// the caller needs both lists rather than one.
//
// "Newly subscribed" is measured against the previous list, not against the rings: a fresh state already
// rings every resource its role reaches, so a ring's existence says nothing about whether the client has
// been following it. A resource the client stopped following and asks for again needs a snapshot even
// though its ring never went away.
func (s *wsLiveState) subscribe(resources []string) (added, refused []string) {
	if len(resources) == 0 {
		return nil, nil // "omitted = all": an empty subscribe changes nothing.
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	previous := slices.Clone(s.subscribed)
	next := make([]string, 0, len(resources))
	taken := make(map[string]bool, len(resources))
	for _, name := range resources {
		if taken[name] {
			continue
		}
		src, ok := wsLiveResourceByName(name)
		if !ok {
			continue // no projection for it here: nothing to add, and not a role question either.
		}
		if !s.role.AtLeast(src.min) {
			refused = append(refused, name)
			continue
		}
		taken[name] = true
		next = append(next, name)
	}
	s.subscribed = next

	added = make([]string, 0, len(next))
	for _, name := range next {
		if _, ok := s.rings[name]; !ok {
			s.rings[name] = newWSLiveRing()
		}
		if !slices.Contains(previous, name) {
			added = append(added, name)
		}
	}
	return added, refused
}

// nextSeqLocked mints the per-resource delta sequence number §13.1's frames carry.
func (s *wsLiveState) nextSeqLocked(resource string) int64 {
	s.seq[resource]++
	return s.seq[resource]
}

// wsLiveRegistry maps a resume token to the state it names. A token outlives the socket it was issued
// on — that is the whole point of resume — so the state cannot live on the connection.
var wsLiveRegistry = struct {
	mu     sync.Mutex
	states map[string]*wsLiveState
}{states: make(map[string]*wsLiveState)}

// grantScope reads the state's scope. No mutex, and that is deliberate: the field is written once
// in wsLiveNewState and never again (a resume keeps the state as built — the same rule as the
// role), and a state is published to other goroutines only through wsLiveRegistry.mu, whose
// release/re-acquire is the happens-before edge the race detector needs. Locking s.mu here would
// also self-deadlock: wsLivePoll holds s.mu across src.items, and the closures read the scope from
// inside it.
func (s *wsLiveState) grantScope() map[string]bool {
	return s.scope
}

// wsLiveResume resolves a connect's resume token to its state. It returns the state and whether the
// caller's snapshots must be flagged resynced. A known token returns the state as it was built —
// with the scope of the connect that built it, exactly as with the role: the resume leg re-issues
// the same caller's frames, not a fresh authorization, and a *new* connect is what re-resolves.
func wsLiveResume(sub auth.Subject, scope map[string]bool, token string) (*wsLiveState, bool) {
	if token == "" {
		return wsLiveNewState(sub, scope), false
	}
	wsLiveRegistry.mu.Lock()
	defer wsLiveRegistry.mu.Unlock()
	if state, ok := wsLiveRegistry.states[token]; ok {
		return state, false
	}
	// Well-formed but unknown: the server restarted, or the buffer aged past §13.1's five minutes. The
	// spec's answer is a fresh stream whose snapshots say resynced: true.
	state := wsLiveNewState(sub, scope)
	state.token = token
	wsLiveRegistry.states[token] = state
	return state, true
}

// wsNewResumeToken mints a resume token in the shape the spec's example uses (rt_c81a…).
func wsNewResumeToken() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "rt_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return "rt_" + hex.EncodeToString(b[:])
}

// wsValidResumeToken is the shape check §13.1's 4402 turns on: a known prefix plus hex. Anything
// else was not issued by this server, and the spec's instruction is to close rather than to guess.
//
// Two prefixes are known, because the server mints two. rt_ is wsNewResumeToken's, the live path's
// per-state token. ts_ is the exec hub's session id — store.NewID("ts"), the pid the exec frame
// carries and the TerminalSession.id /api/v1/terminals answers. The front end's only handle to a
// terminal is that row id, so a reattach dial carries ts_, and a check accepting only rt_ rejects
// the one token the page actually has: every reload pays 4402 and rejoins by the (subject, machine)
// key-join instead. F97 — the grammar admits both ids the server can hand out.
func wsValidResumeToken(token string) bool {
	for _, prefix := range [...]string{"rt_", "ts_"} {
		if strings.HasPrefix(token, prefix) {
			return wsValidResumeBody(token[len(prefix):])
		}
	}
	return false
}

// wsValidResumeBody is the half both prefixes share: 8..64 characters of [0-9a-fA-F] plus — for a
// ts_ token only — WS1's label seam. A labelled session's id is ts_<label>_<mint>, and the label
// is [a-z0-9-] (wsExecLabelOK): the label's own dashes would otherwise fail a hex-only grammar and
// every reload of a labelled tab would pay 4402 and fall back to the key join, the F97 defect
// wearing a new shape. So the body is hex with an optional single dash-separated prefix segment
// validated by the same gate the dial is refused with — the check admits exactly what the server
// mints and nothing a client could invent that the hub cannot resolve.
func wsValidResumeBody(body string) bool {
	if len(body) < 8 || len(body) > 64 {
		return false
	}
	if strings.ContainsRune(body, '_') {
		// Exactly one seam: wsExecResolve minted ts_<label>_<hex>, so the label is the
		// first _-separated segment and the rest must be pure hex with no second seam.
		label, rest, found := strings.Cut(body, "_")
		return found && wsExecLabelOK(label) && !strings.ContainsRune(rest, '_') && wsExecHex(rest)
	}
	return wsExecHex(body)
}

// wsExecHex reports whether s is 8..64 characters of hex — the alphabet wsNewResumeToken and
// store.NewID mint from.
func wsExecHex(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] >= '0' && s[i] <= '9':
		case s[i] >= 'a' && s[i] <= 'f':
		case s[i] >= 'A' && s[i] <= 'F':
		default:
			return false
		}
	}
	return true
}

func unusedResumeBodyRemnant(body string) bool {
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] >= '0' && body[i] <= '9':
		case body[i] >= 'a' && body[i] <= 'f':
		case body[i] >= 'A' && body[i] <= 'F':
		default:
			return false
		}
	}
	return true
}

// wsLiveSnapshot projects one resource and records the projection as the diff baseline, so the first
// poll after a snapshot produces no deltas for what the client was just given.
func (r *Router) wsLiveSnapshot(ctx context.Context, state *wsLiveState, resource string, resynced bool) (dto.WsSnapshotFrame, error) {
	src, ok := wsLiveResourceByName(resource)
	if !ok {
		return dto.WsSnapshotFrame{}, fmt.Errorf("api: ws/live has no resource %q", resource)
	}
	items, err := src.items(r, state, ctx)
	if err != nil {
		return dto.WsSnapshotFrame{}, err
	}
	state.mu.Lock()
	state.seen[resource] = wsIndexByID(items)
	state.mu.Unlock()
	return dto.WsSnapshotFrame{
		WsFrame:  wsEnvelope("snapshot"),
		Type:     "snapshot",
		Resource: resource,
		Items:    items,
		Resynced: resynced,
	}, nil
}

// wsLivePoll re-projects the subscribed resources and returns the deltas that move the client from
// what it has to what the cluster has: add for new ids, update for changed ones, delete for the ones
// that went away. It is the debounce-and-diff layer ws.go's M2 comment named as the missing piece —
// the projection already existed, what did not was anything that compared two of them.
func (r *Router) wsLivePoll(ctx context.Context, state *wsLiveState) ([]dto.WsDeltaFrame, error) {
	state.mu.Lock()
	defer state.mu.Unlock()

	var out []dto.WsDeltaFrame
	for _, name := range state.subscribed {
		src, ok := wsLiveResourceByName(name)
		if !ok {
			continue
		}
		items, err := src.items(r, state, ctx)
		if err != nil {
			return nil, err
		}
		current := wsIndexByID(items)
		previous := state.seen[name]
		frames := make([]dto.WsDeltaFrame, 0, len(current)+len(previous))

		for _, id := range wsSortedIDs(current) {
			item := current[id]
			prev, existed := previous[id]
			switch {
			case !existed:
				frames = append(frames, wsDelta("add", name, id, item))
			case !wsSameJSON(prev, item):
				frames = append(frames, wsDelta("update", name, id, item))
			}
		}
		for _, id := range wsSortedIDs(previous) {
			if _, still := current[id]; !still {
				frames = append(frames, wsDelta("delete", name, id, nil))
			}
		}
		state.seen[name] = current
		for i := range frames {
			frames[i].Seq = state.nextSeqLocked(name)
			if ring, ok := state.rings[name]; ok {
				ring.push(frames[i])
			}
		}
		out = append(out, frames...)
	}
	return out, nil
}

// wsDelta builds one §13.1 delta frame. A delete carries no item, which is why dto declares the field
// as *any rather than any.
func wsDelta(op, resource, id string, item map[string]any) dto.WsDeltaFrame {
	frame := dto.WsDeltaFrame{
		WsFrame:  wsEnvelope("delta"),
		Type:     "delta",
		Resource: resource,
		Op:       op,
		ID:       id,
	}
	if item != nil {
		value := any(item)
		frame.Item = &value
	}
	return frame
}

// wsIndexByID keys a projection by its `id` field, the identity every resource's projection declares.
func wsIndexByID(items []map[string]any) map[string]map[string]any {
	index := make(map[string]map[string]any, len(items))
	for _, item := range items {
		if id, _ := item["id"].(string); id != "" {
			index[id] = item
		}
	}
	return index
}

// wsSortedIDs returns an index's ids in order. Map order is random and the delta order is what a
// client replays, so a diff that varies between two identical states is a diff that cannot be tested.
func wsSortedIDs(index map[string]map[string]any) []string {
	ids := make([]string, 0, len(index))
	for id := range index {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// wsSameJSON compares two projections by their encoded bytes — the same equality response.go's ETag
// rule uses, for the same reason: a structural compare would need one rule per resource type.
func wsSameJSON(a, b map[string]any) bool {
	left, errA := json.Marshal(a)
	right, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(left, right)
}

// wsLiveRing is §13.1's resume buffer for one resource: the last 500 frames or the last 5 minutes,
// whichever fills first.
type wsLiveRing struct {
	frames []wsLiveBuffered
}

// wsLiveBuffered is one frame plus the instant it was produced. WsDeltaFrame has no timestamp field,
// and the buffer's 5-minute window is a property of the buffer, not of the frame the spec defines.
type wsLiveBuffered struct {
	frame dto.WsDeltaFrame
	at    time.Time
}

func newWSLiveRing() *wsLiveRing { return &wsLiveRing{} }

// push appends a frame and evicts whatever falls outside 500 frames or 5 minutes.
func (ring *wsLiveRing) push(frame dto.WsDeltaFrame) {
	ring.frames = append(ring.frames, wsLiveBuffered{frame: frame, at: time.Now()})
	for len(ring.frames) > 1 &&
		(len(ring.frames) > wsLiveRingMax || time.Since(ring.frames[0].at) > wsLiveRingWindow) {
		copy(ring.frames, ring.frames[1:])
		ring.frames = ring.frames[:len(ring.frames)-1]
	}
}

// replay returns the buffered frames a resuming client still needs, and reports whether the buffer
// covers it at all. `since` is the connect parameter; an empty one means "everything still buffered".
// A buffer that starts after `since` is stale, and the spec's answer is a snapshot flagged resynced
// rather than a silently short replay.
//
// So is a buffer that ends before it: a `since` newer than the last frame asks for a stretch of time
// this server never produced (a client clock running ahead, or a bogus parameter), and returning the
// empty set it would yield is the silently short replay the spec's resynced flag exists to avoid.
func (ring *wsLiveRing) replay(since string) ([]dto.WsDeltaFrame, bool) {
	if len(ring.frames) == 0 {
		return nil, false
	}
	sinceTime, err := parseTimestamp(since)
	if since != "" && err != nil {
		return nil, false
	}
	if since != "" && (sinceTime.Before(ring.frames[0].at) ||
		sinceTime.After(ring.frames[len(ring.frames)-1].at)) {
		return nil, false
	}
	frames := make([]dto.WsDeltaFrame, 0, len(ring.frames))
	for _, buffered := range ring.frames {
		if since != "" && buffered.at.Before(sinceTime) {
			continue
		}
		frames = append(frames, buffered.frame)
	}
	return frames, true
}

// wsAsMap projects a typed dto value onto the map shape §13.1's `items` field declares. The round trip
// through JSON is the point: the frame carries the REST projection byte-for-byte, not a second
// hand-written projection that can drift from it.
func wsAsMap(value any) (map[string]any, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("api: encode %T: %w", value, err)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("api: decode %T: %w", value, err)
	}
	return out, nil
}

// wsLog returns the router's logger, defaulting the way NewRouter does so a Router assembled by hand in
// a test still logs instead of dereferencing a nil *slog.Logger.
func (r *Router) wsLog() *slog.Logger { return logx.Named(r.deps.Logger, logx.LoggerAPI) }
