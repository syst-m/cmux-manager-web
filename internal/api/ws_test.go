package api

// ws_test.go — the three §13 protocols, each pinned at the layer where it can be wrong.
//
// The exec and live routes are exercised over a real socket (httptest + gorilla's dialer): an upgrade
// that answers 400, a hello whose resume token the client can echo back, a close code the SPA switches
// on, and a frame the client can actually unmarshal into the dto type are only observable through a
// connection. The ResponseRecorder cannot carry a frame — it records bytes, not message types — so
// every socket assertion here dials for real.
//
// Two pieces are tested as pure functions instead, because wrapping them in a socket would only test
// the socket: wsExecInbound (the classification of an inbound exec frame, which is where OQ-1's
// read-only rule lives) and the live diff (wsLivePoll plus its ring's replay rules, where "stale
// buffer → resynced" is decided). pumpWSLogs gets a socket built by a handler that only upgrades, so
// the pump's own output is what the test reads rather than a route's.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/logx"
	"github.com/syst-m/cmux-manager-web/internal/store"
)

// ——— the fixture ———

// wsFixture is the router a ws_test needs: a kube.Client over a fake clientset the test can mutate, a
// pods/exec dialer the test scripts (a fake clientset has no SPDY server for the real one to reach,
// which is what kube.NewWithExecutor exists for), a Store so the exec audit rows F-07 requires are
// readable, and the subject the middleware would have put on the request.
type wsFixture struct {
	router *Router
	store  *store.Memory
	client *fake.Clientset
	token  string
	// tokens is the fixture's concrete token store, for the tests that mint a second token (the
	// F140 revocation leg, which resolves the subject through the middleware and so needs a token
	// of its own). Deps.Auth.Tokens is the read-only TokenStore interface and cannot Add.
	tokens *auth.MemoryTokenStore
	// subject is what middleware.go's auth step would put in the context for f.token. socket puts it
	// there by hand; see the note on socket for why the tests bypass the middleware chain.
	subject auth.Subject
	// managed is the manager's own namespace (kube.DefaultNamespace) — the namespace the fixture's
	// wsPod puts its pods in. The F140 tests need to tell the managed namespace's pods apart from
	// the extra ones they plant, so the string is on the fixture rather than re-derived per test.
	managed string
	exec    *fakeExecutor
	// holdOnce guards the one release of the script's hold channel. A test releases it at the
	// point it wants the shell to run; the fixture's cleanup releases it when a test bailed out
	// early — a t.Fatalf before the release would otherwise leave the fake stuck at the gate and
	// its session standing in the package-global hub for every later test to resolve into. The
	// Once makes the double release (test body, then cleanup) harmless.
	holdOnce sync.Once
}

// releaseScript releases the script's hold gate so the fake executor may finish.
func (f *wsFixture) releaseScript() {
	if f.exec.script.hold != nil {
		f.holdOnce.Do(func() { close(f.exec.script.hold) })
	}
}

// wsExecScript is what the fake pods/exec stream does: what it prints, what it returns, and the gate
// that decides when it is allowed to finish.
type wsExecScript struct {
	output string
	err    error
	hold   chan struct{}
	// block is a second gate, for the one ordering the single hold cannot stage: output that must
	// flow while a socket is still attaching, without the session ending underneath it. The stream
	// writes its output, then waits here — the session stays joinable, the pump stays parked on
	// Stdout — until the gate opens (or the stream's context dies, which is how a test that bails
	// mid-round unwinds). Without it, releasing the hold mid-dial lets the script finish, the pump
	// end, and the hub drop the session before a joiner's handler has resolved — and the joiner
	// mints a fresh session, which is correct behaviour for a dead session and a false alarm in a
	// test that meant to rejoin a live one.
	block chan struct{}
}

func newWSFixture(t *testing.T, objects ...runtime.Object) *wsFixture {
	t.Helper()
	return newWSFixtureWith(t, wsExecScript{}, auth.RoleAdmin, objects...)
}

func newWSFixtureWith(t *testing.T, script wsExecScript, role auth.Role, objects ...runtime.Object) *wsFixture {
	t.Helper()
	return newWSFixtureWithNamespaces(t, script, role, nil, objects...)
}

// newWSFixtureWithNamespaces is newWSFixtureWith with the kube client's watched set widened: the
// managed namespace plus every namespace in `namespaces` **and every namespace the objects live in**
// are watched, so a test can put pods in more than one namespace — the shape F1's scope test needs
// (a member granted one namespace, a pod in another). The object-derived widening is F140's: a
// pod in a namespace no informer watches never reaches the cache at all, and the F140 scope tests
// put machines in namespaces the F1 fixture's callers never named.
//
// The fixture's subject carries the whole watched set as its grant set, Namespaces included. For an
// admin that field is inert (sessionScope returns nil before reading it — admins are unscoped by
// construction); for a member it models the member granted every namespace the manager watches, so
// the existing member fixtures keep reaching their pods once the scope check exists. The scoped
// legs of the F1 tests build their own subject instead of using this one.
func newWSFixtureWithNamespaces(
	t *testing.T, script wsExecScript, role auth.Role, namespaces []string, objects ...runtime.Object,
) *wsFixture {
	t.Helper()

	// Every namespace the objects live in joins the watched set: a pod no informer watches is a pod
	// ListPods never returns, which would make a scope test's "the other namespace" a namespace the
	// cache never held.
	watched := make([]string, 0, len(namespaces)+1)
	seen := make(map[string]bool, len(namespaces)+1)
	addWatched := func(ns string) {
		if ns != "" && !seen[ns] {
			seen[ns] = true
			watched = append(watched, ns)
		}
	}
	addWatched(kube.DefaultNamespace)
	for _, ns := range namespaces {
		addWatched(ns)
	}
	for _, obj := range objects {
		if meta, ok := obj.(metav1.Object); ok {
			addWatched(meta.GetNamespace())
		}
	}
	exec := newFakeExecutor(script)
	cs := fake.NewSimpleClientset(objects...)
	client, err := kube.NewWithExecutor(
		kube.Config{Namespace: kube.DefaultNamespace, Namespaces: watched[1:], API: "https://kube.test:6443"},
		cs, exec.executor())
	if err != nil {
		t.Fatalf("kube.NewWithExecutor: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("kube.Client.Start: %v", err)
	}

	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{
		ID: "tok_test", Owner: "tester", Role: role, CreatedAt: now(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	authenticator, err := auth.New(auth.Config{
		Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError,
	})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	memStore := store.NewMemory()
	router, err := NewRouter(Deps{Auth: authenticator, Kube: client, Store: memStore})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// M10: exec sessions outlive the sockets attached to them — the whole point of the hub — so a
	// test that ends without its shell exiting leaves its streams and their §14 slots standing in
	// the package-global hub for every later test to resolve into. Release the script gate, close
	// whatever is still open, and wait for the pumps to unwind so the next test starts from an
	// empty registry.
	fixture := &wsFixture{
		router: router,
		store:  memStore,
		client: cs,
		token:  raw,
		tokens: tokens,
		subject: auth.Subject{
			ID: "tok_test", Username: "tester", Role: role, Credential: auth.KindToken,
			Namespaces: slices.Clone(watched),
		},
		managed: kube.DefaultNamespace,
		exec:    exec,
	}
	t.Cleanup(func() {
		fixture.releaseScript()
		for _, sess := range wsExecHub.snapshot() {
			go func(s *execSession) {
				// A session resolved but never adopted has no stream to close: the creator's dial is
				// what adopts one, and a test that resolves through wsExecResolve directly reaches the
				// registry before that. Closing nil would panic the whole package's test binary.
				s.mu.Lock()
				stream := s.stream
				s.mu.Unlock()
				if stream != nil {
					_ = stream.Close()
				}
				if s.cancel != nil {
					s.cancel()
				}
			}(sess)
		}
		deadline := time.Now().Add(5 * time.Second)
		for len(wsExecHub.snapshot()) > 0 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	})

	return fixture
}

// socket dials one route's handler directly and returns the client socket, with the fixture's subject in
// the request context the way middleware.go would put it there.
//
// The router's middleware chain is bypassed: serveAndDial serves the handler on its own httptest
// server, so the test can put the subject on the context by hand (a dialer carries no context) and the
// exec script and the log pump stay under the test's control. The chain once made the bypass
// compulsory — responseRecorder embedded http.ResponseWriter with WriteHeader, Write and Flush but no
// Unwrap, so gorilla's Upgrade refused every writer that was not the real one and all /ws/* requests
// through the router answered 500 "websocket: hijack: …". The recorder now carries the Unwrap method
// http.ResponseController walks; TestWSUpgradeThroughRouter below is the leg that proves the routes
// are reachable through the router itself. The routes' non-upgrade responses (the 400 and 404 that
// happen before the handshake) go through the router in either world, via doRequest — see
// TestWSExecUnknownSessionIsNotFound.
func (f *wsFixture) socket(t *testing.T, path string, handler http.HandlerFunc) *websocket.Conn {
	t.Helper()
	return f.serveAndDial(t, path, handler, &f.subject)
}

// anonymousSocket is socket with no subject in the context: the request §13 answers with close 4401.
func (f *wsFixture) anonymousSocket(t *testing.T, path string, handler http.HandlerFunc) *websocket.Conn {
	t.Helper()
	return f.serveAndDial(t, path, handler, nil)
}

// serveAndDial serves handler on a throwaway httptest server and dials it. The subject, when there is
// one, is put on the incoming request before the handler sees it: a dialer cannot carry a context, and
// the handlers read the subject from the context rather than from a header of their own.
func (f *wsFixture) serveAndDial(
	t *testing.T,
	path string,
	handler http.HandlerFunc,
	subject *auth.Subject,
) *websocket.Conn {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if subject != nil {
			req = auth.ContextWithSubject(req, *subject)
		}
		handler(w, req)
	}))
	t.Cleanup(server.Close)

	return wsDial(t, server.URL, path)
}

// socketWithRequestContext dials like socket, but hands the handler a request context the test holds
// the cancel of. That is the half of the exec hub's lifetime no other fixture seam can reach: net/http
// cancels the request context when the handler returns, so with a real executor the stream dialed on
// req.Context() dies with the socket — and no test could say so, because the fake ignored
// cancellation. Cancelling it by hand is the same event, on a clock the test controls.
func (f *wsFixture) socketWithRequestContext(t *testing.T, path string, handler http.HandlerFunc) (*websocket.Conn, context.CancelFunc) {
	t.Helper()
	// The cancel crosses from the serving goroutine to the test's through a channel, not a field:
	// the handshake finishes inside the handler, so a plain assignment would be a write the race
	// detector has no edge to see.
	cancels := make(chan context.CancelFunc, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithCancel(req.Context())
		cancels <- cancel
		req = auth.ContextWithSubject(req.WithContext(ctx), f.subject)
		handler(w, req)
	}))
	t.Cleanup(server.Close)

	conn := wsDial(t, server.URL, path)
	var cancelReq context.CancelFunc
	select {
	case cancelReq = <-cancels:
	case <-time.After(5 * time.Second):
		t.Fatalf("dial %s never reached the handler", path)
	}
	t.Cleanup(cancelReq)
	return conn, cancelReq
}

// wsDial opens one client socket against an httptest server's URL (http→ws) and closes it when the test
// ends. gorilla hands back an *http.Response only when the handshake failed — on success the response is
// nil and its body is the dialer's to close — so the body is closed here and the status folded into the
// failure message, which is what turns "the route answered 500" into a readable test failure.
func wsDial(t *testing.T, serverURL, path string) *websocket.Conn {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(serverURL, "http")+path, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		status := "no response"
		if resp != nil {
			status = resp.Status
		}
		t.Fatalf("dial %s: %v (server answered %s)", path, err, status)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestWSUpgradeThroughRouter upgrades all three §13 streams **through the Router** —
// Router.ServeHTTP → request id → access log → metrics → auth gate → handler — instead of a server
// that serves the handler directly. It is the regression leg for the recorder's missing Unwrap: the
// handler-level tests below dial a server whose handler *is* the handler, so they proved the handler
// and never that the router can reach it. responseRecorder embeds http.ResponseWriter but exposes only
// WriteHeader/Write/Flush; gorilla's upgrade reaches the connection via
// http.NewResponseController(w).Hijack(), which finds an http.Hijacker only by walking Unwrap() —
// and without the method the controller hits http.ErrNotSupported and every upgrade answers 500
// "websocket: hijack: …". This test fails before the Unwrap method exists and passes after it.
//
// The dial carries the fixture's Bearer token, so the auth gate resolves the subject the way
// middleware.go would: the exec leg also exercises Rule 5's claim that pods/exec stays behind
// GroupApp's gate on the socket path, not only on the direct one.
func TestWSUpgradeThroughRouter(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	server := httptest.NewServer(fixture.router) // *Router serves via ServeHTTP: the full middleware chain
	t.Cleanup(server.Close)

	// Each route dials through the router with the token header. Exec and logs resolve `session`
	// before upgrading (404 on an unknown one), so the pod must exist; live upgrades on the bare path.
	for _, path := range []string{
		"/api/v1/ws/exec?session=sess-one",
		"/api/v1/ws/logs?session=sess-one",
		"/api/v1/ws/live",
	} {
		t.Run(strings.TrimPrefix(path, "/api/v1/ws/"), func(t *testing.T) {
			url := "ws" + strings.TrimPrefix(server.URL, "http") + path
			conn, resp, err := websocket.DefaultDialer.Dial(url, http.Header{
				"Authorization": {"Bearer " + fixture.token},
			})
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if err != nil {
				status := "no response"
				if resp != nil {
					status = resp.Status
				}
				t.Fatalf("dial %s through the router: %v (server answered %s)", path, err, status)
			}
			t.Cleanup(func() { _ = conn.Close() })
		})
	}
}

// awaitAudit waits for one action's row to reach the store. The exec handler writes its rows from the
// goroutine that ends the session, so a test that just read the exit frame can still be racing the
// detach row — polling is what turns "eventually written" into an assertion instead of a flake.
func (f *wsFixture) awaitAudit(t *testing.T, action string) logx.AuditEvent {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		events, _, err := f.store.Audit().List(context.Background(), store.AuditQuery{Action: action, Limit: 10})
		if err != nil {
			t.Fatalf("audit list: %v", err)
		}
		if len(events) > 0 {
			return events[0]
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s audit row was written", action)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// wsRead reads one frame off a socket with a deadline, so a handler that never answers fails the test
// instead of hanging it.
func wsRead(t *testing.T, conn *websocket.Conn) (int, []byte) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	messageType, body, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	return messageType, body
}

// wsReadJSON reads one text frame and decodes it into the typed frame the caller expects. Decoding into
// the dto type rather than a map is the point: the test then fails when the wire shape stops matching
// the declared one, which is the failure mode §13's frame table exists to prevent.
func wsReadJSON(t *testing.T, conn *websocket.Conn, dst any) {
	t.Helper()
	messageType, body := wsRead(t, conn)
	if messageType != websocket.TextMessage {
		t.Fatalf("frame is %d (%s), want a text frame", messageType, body)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		t.Fatalf("decode frame %s: %v", body, err)
	}
}

// wsCloseError reads a frame and returns the close code the server ended the socket with.
func wsCloseError(t *testing.T, conn *websocket.Conn) int {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	_, _, err := conn.ReadMessage()
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) {
		t.Fatalf("read after the server's close = %v, want a *websocket.CloseError", err)
	}
	return closeErr.Code
}

// wsReadFrameOK reads one frame, tolerating the server having closed the socket instead of
// answering it: a close yields the close code with ok=false. The limit test needs to tell "served"
// from "closed 4409" without t.Fatalf-ing into the very failure it is trying to observe.
func wsReadFrameOK(t *testing.T, conn *websocket.Conn) (messageType int, body []byte, closeCode int, ok bool) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	messageType, body, err := conn.ReadMessage()
	if err != nil {
		var closeErr *websocket.CloseError
		if errors.As(err, &closeErr) {
			return 0, nil, closeErr.Code, false
		}
		t.Fatalf("read message: %v", err)
	}
	return messageType, body, 0, true
}

// wsFindDelta returns the first delta with the given op and id. A poll's frames are a set the test picks
// out of rather than a sequence to pin, because the ETag scheme makes some of them side effects — see
// TestWSLivePollDiff.
func wsFindDelta(deltas []dto.WsDeltaFrame, op, id string) (dto.WsDeltaFrame, bool) {
	for _, delta := range deltas {
		if delta.Op == op && delta.ID == id {
			return delta, true
		}
	}
	return dto.WsDeltaFrame{}, false
}

// fakeExecutor is the remotecommand.Executor a test hands to kube.NewWithExecutor. The real one dials
// an SPDY server the fake clientset does not run, so without this seam /ws/exec is untestable outside
// internal/kube — and the endpoint that exists to serve it is the half WP29 is judged on.
type fakeExecutor struct {
	script wsExecScript
	sizes  chan remotecommand.TerminalSize
	stdin  chan []byte

	// execURLs records the URL of every exec stream dialed. The kube client carries the argv in
	// the URL's query (PodExecOptions rides VersionedParams), so the factory's URL argument is
	// where a test reads the command back — the argv assertion's only observation point.
	mu       sync.Mutex
	execURLs []*url.URL
}

func newFakeExecutor(script wsExecScript) *fakeExecutor {
	return &fakeExecutor{
		script: script,
		sizes:  make(chan remotecommand.TerminalSize, 8),
		stdin:  make(chan []byte, 8),
	}
}

func (f *fakeExecutor) executor() func(*rest.Config, string, *url.URL) (remotecommand.Executor, error) {
	return func(_ *rest.Config, _ string, u *url.URL) (remotecommand.Executor, error) {
		f.mu.Lock()
		f.execURLs = append(f.execURLs, u)
		f.mu.Unlock()
		return f, nil
	}
}

// execCommands returns the argv each exec stream dialed with, one []string per dial in order.
func (f *fakeExecutor) execCommands() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]string, 0, len(f.execURLs))
	for _, u := range f.execURLs {
		out = append(out, u.Query()["command"])
	}
	return out
}

// Stream is the deprecated half of the interface; it forwards so a fake cannot behave differently for a
// caller that still uses it.
func (f *fakeExecutor) Stream(options remotecommand.StreamOptions) error {
	return f.StreamWithContext(context.Background(), options)
}

func (f *fakeExecutor) StreamWithContext(ctx context.Context, options remotecommand.StreamOptions) error {
	if options.TerminalSizeQueue != nil {
		go func() {
			for {
				size := options.TerminalSizeQueue.Next()
				if size == nil {
					return
				}
				select {
				case f.sizes <- *size:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	if options.Stdin != nil {
		go func() {
			buf := make([]byte, 512)
			for {
				n, err := options.Stdin.Read(buf)
				if n > 0 {
					chunk := make([]byte, n)
					copy(chunk, buf[:n])
					select {
					case f.stdin <- chunk:
					case <-ctx.Done():
						return
					}
				}
				if err != nil {
					return
				}
			}
		}()
	}
	// The gate is what lets a test hold a session open while it inspects the attach, then end it and
	// watch the handler report the exit — the ordering §13.3 prescribes, made observable.
	//
	// It selects on ctx.Done() as well, which is the difference between this fake and the one that
	// let F116 through: a stream whose context is cancelled has to END. The real SPDY transport ends
	// when its context does, and a fake that ignores the cancellation cannot observe half of the
	// exec hub's lifetime — neither "the stream survives the request that dialed it" (fd8eb9d) nor
	// "the hub can end a session nobody is watching" (F116) is testable against a gate that only
	// the test can open. With this select the hub's own context cancellation reaches the pump.
	if f.script.hold != nil {
		select {
		case <-f.script.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if options.Stdout != nil && f.script.output != "" {
		_, _ = io.WriteString(options.Stdout, f.script.output)
	}
	if f.script.block != nil {
		select {
		case <-f.script.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return f.script.err
}

// wsPod is a pod in the managed namespace with two containers, so container resolution has something
// to resolve and the session projection has something to project.
func wsPod(name string) *corev1.Pod {
	grace := int64(30)
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: kube.DefaultNamespace, UID: types.UID("uid-" + name)},
		Spec: corev1.PodSpec{
			NodeName:                      "node-a",
			TerminationGracePeriodSeconds: &grace,
			Containers:                    []corev1.Container{{Name: "app"}, {Name: "sidecar"}},
		},
		Status: corev1.PodStatus{
			Phase:             corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Ready: true}},
		},
	}
}

// ——— §13.3 /ws/exec ———

// TestWSExecAttachResizeAndExit walks the whole §13.3 session over one socket: the upgrade, the single
// `exec` frame, the resize the client sends, the merged terminal bytes out as binary, the `exit` frame
// with the shell's code, and both audit rows F-07 requires.
func TestWSExecAttachResizeAndExit(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{
		output: "hello from the shell\r\n",
		hold:   hold,
	}, auth.RoleMember, wsPod("sess-one"))

	conn := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)

	var attached dto.WsExecFrame
	wsReadJSON(t, conn, &attached)
	if attached.V != wsProtocolVersion || attached.Type != "exec" {
		t.Errorf("first frame = %+v, want v=%d type=exec", attached, wsProtocolVersion)
	}
	if !strings.HasPrefix(attached.Pid, "ts_") {
		t.Errorf("exec pid = %q, want a ts_ terminal-session row id — M10 made the pid the store row "+
			"of the session's identity (pods/exec reports no process id)", attached.Pid)
	}
	if _, err := time.Parse(time.RFC3339, attached.StartedAt); err != nil {
		t.Errorf("exec startedAt = %q: %v", attached.StartedAt, err)
	}

	// The one structured client frame. It is sent after the attach here; the pre-attach case is
	// kube.ExecStream's resize queue, which the fake executor drains through StreamOptions.
	if err := conn.WriteMessage(websocket.TextMessage,
		[]byte(`{"v":1,"type":"resize","cols":120,"rows":30}`)); err != nil {
		t.Fatalf("write resize: %v", err)
	}
	select {
	case size := <-fixture.exec.sizes:
		if size.Width != 120 || size.Height != 30 {
			t.Errorf("resize reached the executor as %dx%d, want 120x30", size.Width, size.Height)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the resize never reached the exec stream's TerminalSizeQueue")
	}

	// The shell prints and exits.
	fixture.releaseScript()

	messageType, body := wsRead(t, conn)
	if messageType != websocket.BinaryMessage {
		t.Errorf("output frame type = %d, want binary — §13.3 puts terminal output on binary", messageType)
	}
	if string(body) != "hello from the shell\r\n" {
		t.Errorf("output frame = %q, want %q", body, "hello from the shell\r\n")
	}

	var exit dto.WsExitFrame
	wsReadJSON(t, conn, &exit)
	if exit.Type != "exit" || exit.ExitCode != 0 {
		t.Errorf("exit frame = %+v, want type=exit exitCode=0", exit)
	}

	// F-07's remaining exec half. The row is written by the handler, not by kube: internal/kube cannot
	// reach the audit store (it imports only metrics and logx), and router.go's auditWrite wrapper —
	// the thing that would write it — only wraps write methods, while this route is a GET.
	attach := fixture.awaitAudit(t, "exec.attach")
	if attach.Actor != "tok_test" {
		t.Errorf("exec.attach actor = %q, want tok_test", attach.Actor)
	}
	if attach.Session != "sess-one" || attach.Target != "sess-one/app" {
		t.Errorf("exec.attach targets session %q target %q, want sess-one and sess-one/app",
			attach.Session, attach.Target)
	}
	if attach.Result != "ok" {
		t.Errorf("exec.attach result = %q, want ok", attach.Result)
	}
	detach := fixture.awaitAudit(t, "exec.detach")
	if detach.Actor != "tok_test" || detach.Session != "sess-one" {
		t.Errorf("exec.detach = actor %q session %q, want tok_test and sess-one", detach.Actor, detach.Session)
	}
	if detach.Result != "ok" {
		t.Errorf("exec.detach result = %q, want ok for a clean exit", detach.Result)
	}
}

// TestWSExecFailedSessionAuditsAnError covers the other half of the audit contract: a session whose
// command failed still ends with a row, and the row says so.
func TestWSExecFailedSessionAuditsAnError(t *testing.T) {
	fixture := newWSFixtureWith(t, wsExecScript{
		output: "exit\r\n",
		err:    fmt.Errorf("command terminated with exit code 3"),
	}, auth.RoleMember, wsPod("sess-one"))

	conn := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	var attached dto.WsExecFrame
	wsReadJSON(t, conn, &attached)
	if messageType, body := wsRead(t, conn); messageType != websocket.BinaryMessage || string(body) != "exit\r\n" {
		t.Errorf("output frame = (%d, %q), want binary %q", messageType, body, "exit\r\n")
	}

	var exit dto.WsExitFrame
	wsReadJSON(t, conn, &exit)
	if exit.ExitCode != 3 {
		t.Errorf("exit frame = %+v, want exitCode 3 from the executor's error", exit)
	}
	detach := fixture.awaitAudit(t, "exec.detach")
	if detach.Result != "error" {
		t.Errorf("exec.detach result = %q, want error for a command that exited 3", detach.Result)
	}
}

// TestWSExecInbound pins the classification of every frame shape the exec channel can receive, which is
// where OQ-1's read-only rule lives.
func TestWSExecInbound(t *testing.T) {
	resizeBody := []byte(`{"v":1,"type":"resize","cols":80,"rows":24}`)
	cases := []struct {
		name         string
		control      wsControl
		readOnly     bool
		wantResize   bool
		wantStdin    string
		wantStdinSet bool
	}{
		{
			name: "binary keystrokes", control: wsControl{messageType: websocket.BinaryMessage, body: []byte("ls\r")},
			wantStdin: "ls\r", wantStdinSet: true,
		},
		{
			// OQ-1: the read-only subject's stdin is dropped server-side — with tty=true there is no
			// read-only exec at the Kubernetes level, so the app is the only place the rule can live.
			name:         "binary keystrokes, read-only",
			control:      wsControl{messageType: websocket.BinaryMessage, body: []byte("ls\r")},
			readOnly:     true,
			wantStdinSet: false,
		},
		{
			name: "resize frame", control: wsControl{messageType: websocket.TextMessage, body: resizeBody, kind: "resize"},
			wantResize: true,
		},
		{
			// Terminal.tsx sends keystrokes as text; §13.3's table says binary. The handler serves both.
			name: "unparseable text", control: wsControl{messageType: websocket.TextMessage, body: []byte("ls\r")},
			wantStdin: "ls\r", wantStdinSet: true,
		},
		{
			name:         "unparseable text, read-only",
			control:      wsControl{messageType: websocket.TextMessage, body: []byte("ls\r")},
			readOnly:     true,
			wantStdinSet: false,
		},
		{
			// A text frame that is a v1 envelope but not a resize (an echo of a server frame, say) is
			// neither, and must not be written into the terminal.
			name: "other control frame", control: wsControl{messageType: websocket.TextMessage, body: []byte(`{"v":1,"type":"hello"}`), kind: "hello"},
			wantResize: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resize, stdin := wsExecInbound(tc.control, tc.readOnly)
			if (resize != nil) != tc.wantResize {
				t.Errorf("resize = %v, want one = %v", resize, tc.wantResize)
			}
			if tc.wantResize && (resize.Cols != 80 || resize.Rows != 24) {
				t.Errorf("resize = %dx%d, want 80x24", resize.Cols, resize.Rows)
			}
			if tc.wantStdinSet && string(stdin) != tc.wantStdin {
				t.Errorf("stdin = %q, want %q", stdin, tc.wantStdin)
			}
			if !tc.wantStdinSet && len(stdin) != 0 {
				t.Errorf("stdin = %q, want none", stdin)
			}
		})
	}
}

// TestWSExecPerSubjectLimit is §14's two-concurrent-terminal rule after M10 re-read it: the budget
// counts SESSIONS, not sockets. Two sockets on sess-one are one session and the second attaches
// for free; the 4409 is a THIRD SESSION, not a third socket. The sockets that would have burned
// slots under the old per-socket count are the regression the test pins — a count of sockets
// closes the sess-two dial here, having spent both slots on sess-one's two tabs.
func TestWSExecPerSubjectLimit(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{hold: hold}, auth.RoleMember,
		wsPod("sess-one"), wsPod("sess-two"), wsPod("sess-three"))

	// Reading each socket's exec frame is what proves its handler resolved a session — and for the
	// first socket of each pair, that taking a slot happened before the frame is written.
	first := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	var firstFrame dto.WsExecFrame
	wsReadJSON(t, first, &firstFrame)
	// The second socket on the same session: a free attach — the same pid, and no slot taken.
	second := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid != firstFrame.Pid {
		t.Errorf("second socket's pid = %q, want the same session %q — a second tab is not a second terminal",
			secondFrame.Pid, firstFrame.Pid)
	}

	// The second session: a fresh pid, and the room to exist.
	third := fixture.socket(t, "/api/v1/ws/exec?session=sess-two", fixture.router.handleWSExec)
	_, thirdBody, closeCode, served := wsReadFrameOK(t, third)
	if !served {
		t.Fatalf("the sess-two dial closed with %d, want served: two sockets on sess-one are ONE session, and §14 counts sessions", closeCode)
	}
	var thirdFrame dto.WsExecFrame
	if err := json.Unmarshal(thirdBody, &thirdFrame); err != nil {
		t.Fatalf("decode the third socket's frame %s: %v", thirdBody, err)
	}
	if thirdFrame.Pid == firstFrame.Pid {
		t.Errorf("sess-two resolved to session %q, want a session of its own", thirdFrame.Pid)
	}

	// The third session: now the budget is full, and 4409 is the code §13 reserves for it.
	fourth := fixture.socket(t, "/api/v1/ws/exec?session=sess-three", fixture.router.handleWSExec)
	if code := wsCloseError(t, fourth); code != wsCloseStreamLimit {
		t.Errorf("a third session closed with %d, want %d (§14's per-user stream limit)", code, wsCloseStreamLimit)
	}
	fixture.releaseScript()
}

// TestWSExecReconnectKeepsOutputAndPid is M10's reconnect protocol over one session's life: the tab
// closes mid-run, the session outlives it (nothing tears the stream down on a detach), the next
// dial rejoins by resume token — and the rejoined socket prints the same pid the dropped one did,
// because the pid is the ts_ row and the row outlives the socket, and then receives the session's
// output: the bytes the shell produces while the second socket watches are the same stream the
// first socket started.
func TestWSExecReconnectKeepsOutputAndPid(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{
		output: "hello again after the reconnect\r\n",
		hold:   hold,
	}, auth.RoleMember, wsPod("sess-one"))
	path := "/api/v1/ws/exec?session=sess-one"

	first := fixture.socket(t, path, fixture.router.handleWSExec)
	var firstFrame dto.WsExecFrame
	wsReadJSON(t, first, &firstFrame)

	// The tab drops mid-run. The session keeps running: a detached terminal is a terminal.
	if err := first.Close(); err != nil {
		t.Fatalf("close the first socket: %v", err)
	}

	// The token the hub minted for the session — what a client echoes back on reconnect.
	live, _, _ := fixture.router.wsExecResolve(context.Background(), fixture.subject, wsPod("sess-one"), "", "")
	if live == nil {
		t.Fatal("wsExecResolve found no live session after the first socket closed — a detach killed the session")
	}
	if !wsValidResumeToken(live.token) {
		t.Fatalf("live session's token %q is not a well-formed rt_ token", live.token)
	}

	second := fixture.socket(t, path+"&resume="+live.token, fixture.router.handleWSExec)
	var secondFrame dto.WsExecFrame
	wsReadJSON(t, second, &secondFrame)
	if secondFrame.Pid != firstFrame.Pid {
		t.Errorf("rejoined session's pid = %q, want the dropped socket's %q — the row must survive the reconnect",
			secondFrame.Pid, firstFrame.Pid)
	}

	// The shell prints; the rejoined socket receives the session's bytes.
	fixture.releaseScript()
	messageType, body := wsRead(t, second)
	if messageType != websocket.BinaryMessage || string(body) != "hello again after the reconnect\r\n" {
		t.Errorf("output after reconnect = (%d, %q), want binary %q",
			messageType, body, "hello again after the reconnect\r\n")
	}

	var exit dto.WsExitFrame
	wsReadJSON(t, second, &exit)
	if exit.ExitCode != 0 {
		t.Errorf("exit frame = %+v, want exitCode 0", exit)
	}
}

// TestWSExecCapturedArgv pins the argv the hub attaches: the D4/D5 terminal line —
// tmux -L cmux-<appuser> new-session -A -s <name> — with D5's history-limit set explicitly through
// the config file the script writes first. The argv rides the exec URL's query (PodExecOptions
// through VersionedParams), so the assertion reads the very argv the kube client dialed.
func TestWSExecCapturedArgv(t *testing.T) {
	fixture := newWSFixtureWith(t, wsExecScript{output: "x\r\n"}, auth.RoleMember, wsPod("sess-one"))
	conn := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	var attached dto.WsExecFrame
	wsReadJSON(t, conn, &attached)

	commands := fixture.exec.execCommands()
	if len(commands) != 1 || len(commands[0]) == 0 {
		t.Fatalf("exec dialed with %d argv sets, want exactly one", len(commands))
	}
	argv := strings.Join(commands[0], " ")
	for _, want := range []string{"tmux", "-L cmux-", "new-session -A -s", "history-limit 20000"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv = %q, missing %q", argv, want)
		}
	}
	if !strings.Contains(argv, "-L cmux-tester") {
		t.Errorf("argv = %q, want the tmux socket named for the appuser (cmux-tester)", argv)
	}
}

// wsAwaitHubEmpty waits the package-global exec hub down to no sessions. The §14 cap counts
// sessions per subject, so a hammer test that mints a session per round has to let the previous
// round's session end — and its slot come back — before the next round may dial.
func wsAwaitHubEmpty(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(wsExecHub.snapshot()) > 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	if n := len(wsExecHub.snapshot()); n > 0 {
		t.Fatalf("%d exec sessions still in the hub between rounds — §14's cap would 4409 the next dial", n)
	}
}

// TestWSExecFirstFrameIsExecEveryTime is F123's contract on the wire: the first frame on a fresh
// exec socket is the `exec` frame, always — for N rounds, not once. A single green read proves
// nothing against a race the tree flakes at roughly one run in five; the hammer is the assertion.
//
// The script has no hold on purpose: the output is on the pipe the instant the stream opens, which
// is what puts the pump's first fanOut inside the attach→exec window this test pins shut. What the
// test asserts is only the ordering — the frames after the exec frame are the output and the exit
// of a session whose pump beat the handler is a pre-attach fan-out the gate never saw a seat for,
// not an ordering violation (the unit-level leg, TestExecSeatHoldsOutputUntilExecFrame, is what
// pins the gate's buffer-rather-than-drop half deterministically).
func TestWSExecFirstFrameIsExecEveryTime(t *testing.T) {
	const rounds = 60
	for i := range rounds {
		pod := fmt.Sprintf("sess-order-%d", i)
		fixture := newWSFixtureWith(t, wsExecScript{output: "x\r\n"}, auth.RoleMember, wsPod(pod))
		conn := fixture.socket(t, "/api/v1/ws/exec?session="+pod, fixture.router.handleWSExec)

		// wsReadJSON fatals on a binary first frame — the exact failure F123 was filed with
		// ("frame is 2 (x\n), want a text frame") — and the type check catches an exec frame
		// that decoded but named another frame.
		var attached dto.WsExecFrame
		wsReadJSON(t, conn, &attached)
		if attached.Type != "exec" || !strings.HasPrefix(attached.Pid, "ts_") {
			t.Fatalf("round %d: first frame = %+v, want the exec frame carrying a ts_ pid", i, attached)
		}

		if err := conn.Close(); err != nil {
			t.Fatalf("round %d: close the socket: %v", i, err)
		}
		wsAwaitHubEmpty(t)
	}
}

// TestWSExecRejoinedFirstFrameIsExecEveryTime walks the joiner half of F123's contract over many
// rounds: a socket that joins a session already running gets the `exec` frame first, the session's
// output behind it, and — the part the block gate buys — a session that is still there to join.
//
// Two races this test must not fall into itself, both learned the hard way:
//
//   - releasing the hold before the joiner has resolved lets the script finish under a slow
//     resolve, the pump end, and the hub drop the session — and the joiner then mints a fresh one,
//     which is correct behaviour for a dead session and a false alarm here. The block gate keeps
//     the session alive past the output so the resolve lands on a live session.
//   - releasing the hold before the joiner has *attached* fans the chunk only to the seats that
//     exist — attach is the subscription point, and pre-attach output is not re-sent to a joiner
//     (a real tmux repaints its screen on attach; the fake does not). The release therefore waits
//     for the joiner's exec frame, which the handler writes after the seat is in the fan: the
//     output then reaches every viewer, deterministically.
//
// The ordering contract against an un-gated tree is carried by the creator hammer above and the
// deterministic unit leg (TestExecSeatHoldsOutputUntilExecFrame); this test's job is the joiner
// path staying sound — same session, exec first, output delivered.
func TestWSExecRejoinedFirstFrameIsExecEveryTime(t *testing.T) {
	const rounds = 30
	for i := range rounds {
		pod := fmt.Sprintf("sess-rejoin-%d", i)
		hold := make(chan struct{})
		block := make(chan struct{})
		// A round that bails mid-flight still has to unwind: the fixture's cleanup closes the
		// stream, and the block's ctx select is what lets it. The Once keeps the double close
		// (here, then cleanup) harmless.
		var unblock sync.Once
		unblockFn := func() { unblock.Do(func() { close(block) }) }
		t.Cleanup(unblockFn)

		fixture := newWSFixtureWith(t, wsExecScript{output: "raced\r\n", hold: hold, block: block},
			auth.RoleMember, wsPod(pod))
		path := "/api/v1/ws/exec?session=" + pod

		first := fixture.socket(t, path, fixture.router.handleWSExec)
		var firstFrame dto.WsExecFrame
		wsReadJSON(t, first, &firstFrame)

		// The joiner dials while the shell is still held — the session cannot end under the dial,
		// and the seat is in the fan by the time its exec frame lands.
		second := fixture.socket(t, path, fixture.router.handleWSExec)
		var secondFrame dto.WsExecFrame
		wsReadJSON(t, second, &secondFrame)
		if secondFrame.Type != "exec" || secondFrame.Pid != firstFrame.Pid {
			t.Fatalf("round %d: joiner's first frame = %+v, want the exec frame for the same session %q",
				i, secondFrame, firstFrame.Pid)
		}

		// Now the shell prints: both seats are attached and primed, so the chunk reaches both —
		// the joiner's, behind its exec frame, with nothing in between.
		fixture.releaseScript()
		messageType, body := wsRead(t, second)
		if messageType != websocket.BinaryMessage || string(body) != "raced\r\n" {
			t.Fatalf("round %d: joiner's frame after exec = (%d, %q), want the session's output", i, messageType, body)
		}
		messageType, body = wsRead(t, first)
		if messageType != websocket.BinaryMessage || string(body) != "raced\r\n" {
			t.Fatalf("round %d: first socket's frame after exec = (%d, %q), want the same output — one fan", i, messageType, body)
		}

		unblockFn()
		if err := first.Close(); err != nil {
			t.Fatalf("round %d: close the first socket: %v", i, err)
		}
		if err := second.Close(); err != nil {
			t.Fatalf("round %d: close the joiner: %v", i, err)
		}
		wsAwaitHubEmpty(t)
	}
}

// TestWSExecUnknownSessionIsNotFound checks the pre-upgrade half of the route: an unknown session is a
// 404 the client can read, not a socket that accepts and then dies.
func TestWSExecUnknownSessionIsNotFound(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))

	rec := doRequest(fixture.router, http.MethodGet, "/api/v1/ws/exec", fixture.token)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Errorf("GET /ws/exec with no session = %d %s, want 400 invalid_request", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequest(fixture.router, http.MethodGet, "/api/v1/ws/exec?session=sess-absent", fixture.token)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("GET /ws/exec?session=sess-absent = %d %s, want 404 not_found", rec.Code, truncate(rec.Body.String()))
	}
}

// TestWSExecRequiresASubject is §13's 4401. The upgrade happens before the subject is read — once the
// handshake is answered there is no 401 body left to send, which is why the spec invented the code — so
// an unauthenticated socket must be accepted and then closed with the auth code, not served.
func TestWSExecRequiresASubject(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	conn := fixture.anonymousSocket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	if code := wsCloseError(t, conn); code != wsCloseAuthFailed {
		t.Errorf("anonymous socket closed with %d, want %d (§13's auth failed)", code, wsCloseAuthFailed)
	}
}

// ——— §13.2 /ws/logs ———

// TestWSLogsStreamOverASocket is the §13.2 bridge end to end: the previous-instance error, the batched
// lines frame, and the end frame with its reason — the three things the spec's channel is made of.
func TestWSLogsStreamOverASocket(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))

	// previous=true on a container that never restarted: the spec's error, and then the stream continues
	// with the current logs (the SPA "falls back with a toast").
	conn := fixture.socket(t, "/api/v1/ws/logs?session=sess-one&previous=true", fixture.router.handleWSLogs)
	var missing dto.WsErrorFrame
	wsReadJSON(t, conn, &missing)
	if missing.Type != "error" || missing.Code != "previous_unavailable" {
		t.Errorf("first frame = %+v, want error/previous_unavailable", missing)
	}

	var lines dto.WsLinesFrame
	wsReadJSON(t, conn, &lines)
	if lines.Type != "lines" || lines.Container != "app" {
		t.Errorf("lines frame = %+v, want type=lines container=app", lines)
	}
	if len(lines.Lines) == 0 {
		t.Fatal("the lines frame carried no lines — the batch was dropped instead of flushed at the end")
	}
	for _, line := range lines.Lines {
		if line.Text == "" {
			t.Errorf("log line = %+v, want a non-empty line", line)
		}
		// The fake pods/log answers with unprefixed text, so every line arrives through the
		// unparseable fallback — and the fallback's stream is "", the value the REST half gives the
		// same case (WP66, F18; it used to be "stdout"). The stamped ts is the other half of the
		// fallback: the server's clock, which must still parse as RFC3339.
		if line.Stream != "" {
			t.Errorf("log line = %+v, want an empty stream — an unlabelled line's stream is unknown", line)
		}
		if _, err := time.Parse(time.RFC3339, line.Ts); err != nil {
			t.Errorf("log line ts = %q: %v", line.Ts, err)
		}
	}

	var end dto.WsEndFrame
	wsReadJSON(t, conn, &end)
	if end.Type != "end" || end.Container != "app" {
		t.Errorf("end frame = %+v, want type=end container=app", end)
	}
	if end.Reason != wsEndLogTruncated {
		t.Errorf("end reason = %q, want %q — the pod is unchanged, so it was not replaced",
			end.Reason, wsEndLogTruncated)
	}
}

// TestWSLogsUnknownSessionIsNotFound is the pre-upgrade half: an unknown session is a 404, and a
// missing one is a 400 — both readable without a socket, which is what a browser's WebSocket
// constructor cannot produce from a 400 body.
func TestWSLogsUnknownSessionIsNotFound(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))

	rec := doRequest(fixture.router, http.MethodGet, "/api/v1/ws/logs", fixture.token)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Errorf("GET /ws/logs with no session = %d %s, want 400 invalid_request", rec.Code, truncate(rec.Body.String()))
	}
	rec = doRequest(fixture.router, http.MethodGet, "/api/v1/ws/logs?session=sess-absent", fixture.token)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("GET /ws/logs?session=sess-absent = %d %s, want 404 not_found", rec.Code, truncate(rec.Body.String()))
	}
}

// ——— F1: the namespace-scope ruling on the §13 sockets ———

// wsPodNS is wsPod in a namespace the test names: the shape a multi-tenant cache holds — the same
// machine's name living in two namespaces, or two machines in two namespaces, is what the scope
// ruling has to tell apart by grant set rather than by name.
func wsPodNS(name, namespace string) *corev1.Pod {
	pod := wsPod(name)
	pod.Namespace = namespace
	return pod
}

// wsServe dials-style but answers with the handshake's status instead of a socket: F1's refusal
// happens before the upgrade, so the assertion is an HTTP status on a dial that never became a
// WebSocket, and wsDial's t.Fatalf on a non-101 would eat the very response being checked.
func wsServe(t *testing.T, subject *auth.Subject, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if subject != nil {
			req = auth.ContextWithSubject(req, *subject)
		}
		handler(w, req)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// wsHandshakeStatus dials path and returns the response status without failing on it: 101 when the
// socket upgraded, the refusal status (404 under F1's fix) when it did not.
func wsHandshakeStatus(t *testing.T, serverURL, path string) (int, *websocket.Conn) {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(serverURL, "http")+path, nil)
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if resp == nil {
		if err != nil {
			t.Fatalf("dial %s: %v", path, err)
		}
		return http.StatusSwitchingProtocols, conn
	}
	return resp.StatusCode, conn
}

// TestWSExecScopeRuling is F1 on /ws/exec: a member whose grant set names one namespace cannot
// reach a pod in another. The refusal is a 404 *before the upgrade* — the same answer an unknown
// session gets, never a 403 (sessionPod's enumeration-oracle rule) and never an accepted socket —
// and the two legitimate paths must survive the check: a member dialing inside its grant set
// upgrades, and an admin, whom sessionScope leaves nil, is unscoped and reaches any namespace.
//
// This test fails on the unfixed tree at the first leg: resolvePod reads the informer cache
// regardless of namespace, so the cross-namespace dial upgrades (101) and hands the caller a root
// shell in another tenant's machine.
func TestWSExecScopeRuling(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWithNamespaces(t, wsExecScript{hold: hold}, auth.RoleMember,
		[]string{"team-a", "team-b"},
		wsPodNS("machine-a", "team-a"), wsPodNS("machine-b", "team-b"))

	// The member the finding describes: granted team-a, dialing at team-b's machine.
	scoped := auth.Subject{
		ID: "tok_scoped", Username: "scoped", Role: auth.RoleMember,
		Credential: auth.KindToken, Namespaces: []string{"team-a"},
	}
	server := wsServe(t, &scoped, fixture.router.handleWSExec)

	t.Run("cross-namespace is a pre-upgrade 404", func(t *testing.T) {
		status, conn := wsHandshakeStatus(t, server, "/api/v1/ws/exec?session=machine-b")
		if conn != nil {
			t.Fatalf("the cross-namespace dial upgraded (101) — resolvePod read the cache without the scope check")
		}
		if status != http.StatusNotFound {
			t.Errorf("GET /ws/exec?session=machine-b = %d, want 404 (sessionPod's by-id ruling on the socket path)", status)
		}
	})

	t.Run("inside the grant set upgrades", func(t *testing.T) {
		status, conn := wsHandshakeStatus(t, server, "/api/v1/ws/exec?session=machine-a")
		if status != http.StatusSwitchingProtocols || conn == nil {
			t.Fatalf("the in-scope dial answered %d, want 101 — the fix must not lock members out", status)
		}
		var attached dto.WsExecFrame
		wsReadJSON(t, conn, &attached)
		if attached.Type != "exec" || !strings.HasPrefix(attached.Pid, "ts_") {
			t.Errorf("first frame = %+v, want an exec frame with a ts_ pid", attached)
		}
	})

	// WS1: the label is not a way to name a pod that isn't the one resolved. The tab
	// rides the key AFTER the pod, and wsSessionPod ran before the upgrade — a dial
	// carrying a label and a cross-namespace session is still the same pre-upgrade 404.
	t.Run("a label does not bypass the scope", func(t *testing.T) {
		status, conn := wsHandshakeStatus(t, server, "/api/v1/ws/exec?session=machine-b&tab=build")
		if conn != nil {
			t.Fatalf("the labelled cross-namespace dial upgraded (101) — a tab id became a pod-naming vector")
		}
		if status != http.StatusNotFound {
			t.Errorf("GET /ws/exec?session=machine-b&tab=build = %d, want 404 — F137's scope ruling must hold with labels", status)
		}
	})

	// The admin leg: sessionScope returns nil for an admin, so the grant set is never consulted and
	// team-b's machine is reachable — admins pass every namespace, exactly as the REST spine lets them.
	t.Run("admin is unscoped", func(t *testing.T) {
		adminServer := wsServe(t, &fixture.subject, fixture.router.handleWSExec)
		status, conn := wsHandshakeStatus(t, adminServer, "/api/v1/ws/exec?session=machine-b")
		if status != http.StatusSwitchingProtocols || conn == nil {
			t.Fatalf("the admin dial answered %d, want 101 — sessionScope must return nil for an admin", status)
		}
		var attached dto.WsExecFrame
		wsReadJSON(t, conn, &attached)
		if attached.Type != "exec" {
			t.Errorf("first frame = %+v, want an exec frame", attached)
		}
	})
}

// TestWSLogsScopeRuling is F1 on /ws/logs, same shape: the read-only member's grant set is the
// whole ruling, the refusal is a pre-upgrade 404, and neither the in-scope member nor the admin
// loses its stream.
func TestWSLogsScopeRuling(t *testing.T) {
	fixture := newWSFixtureWithNamespaces(t, wsExecScript{}, auth.RoleMember,
		[]string{"team-a", "team-b"},
		wsPodNS("machine-a", "team-a"), wsPodNS("machine-b", "team-b"))

	scoped := auth.Subject{
		ID: "tok_scoped_logs", Username: "scoped", Role: auth.RoleReadOnly,
		Credential: auth.KindToken, Namespaces: []string{"team-a"},
	}
	server := wsServe(t, &scoped, fixture.router.handleWSLogs)

	t.Run("cross-namespace is a pre-upgrade 404", func(t *testing.T) {
		status, conn := wsHandshakeStatus(t, server, "/api/v1/ws/logs?session=machine-b")
		if conn != nil {
			t.Fatalf("the cross-namespace dial upgraded (101) — any caller could read any pod's logs")
		}
		if status != http.StatusNotFound {
			t.Errorf("GET /ws/logs?session=machine-b = %d, want 404", status)
		}
	})

	t.Run("inside the grant set streams", func(t *testing.T) {
		status, conn := wsHandshakeStatus(t, server, "/api/v1/ws/logs?session=machine-a")
		if status != http.StatusSwitchingProtocols || conn == nil {
			t.Fatalf("the in-scope dial answered %d, want 101", status)
		}
		// The first frame is the batch (or, in the pathological case the stream was already over,
		// the end) — either proves the protocol ran; what must not happen is a refusal.
		_, body := wsRead(t, conn)
		var envelope dto.WsFrame
		if err := json.Unmarshal(body, &envelope); err != nil || envelope.V != wsProtocolVersion {
			t.Errorf("first frame = %q, want a v=1 envelope", truncate(string(body)))
		}
	})

	t.Run("admin is unscoped", func(t *testing.T) {
		adminServer := wsServe(t, &fixture.subject, fixture.router.handleWSLogs)
		status, conn := wsHandshakeStatus(t, adminServer, "/api/v1/ws/logs?session=machine-b")
		if status != http.StatusSwitchingProtocols || conn == nil {
			t.Fatalf("the admin dial answered %d, want 101", status)
		}
	})
}

// ——— F6: the inbound frame bound ———

// TestWSInboundFrameLimitClosesTheSocket pins wsMaxInboundFrame: one frame past the limit kills the
// socket's read side, where without the limit the same frame would be allocated whole and handed to
// stdinWrite — the only unbounded read path the app had (REST bodies are capped by maxRequestBytes).
func TestWSInboundFrameLimitClosesTheSocket(t *testing.T) {
	hold := make(chan struct{})
	fixture := newWSFixtureWith(t, wsExecScript{hold: hold}, auth.RoleMember, wsPod("sess-one"))

	conn := fixture.socket(t, "/api/v1/ws/exec?session=sess-one", fixture.router.handleWSExec)
	var attached dto.WsExecFrame
	wsReadJSON(t, conn, &attached) // the session is alive; the shell is parked at the hold gate

	oversized := make([]byte, wsMaxInboundFrame+1)
	if err := conn.WriteMessage(websocket.BinaryMessage, oversized); err != nil {
		t.Fatalf("write the oversized frame: %v", err)
	}
	// The server refuses the frame and ends the socket: the next read must fail with a close or an
	// EOF. A *timeout* is the unfixed tree's signature — the frame was accepted as stdin, nothing
	// bounded the read, and the deadline is the only thing ending it — so the timeout is the
	// failure, not an acceptable error.
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	_, _, err := conn.ReadMessage()
	if err == nil {
		t.Fatal("the oversized frame was accepted — ReadLimit is not set on the upgraded connection")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("the read timed out: the server accepted the oversized frame and said nothing — the limit is not in force")
	}
}

// TestWSLogsPumpBatching tests the batching rule directly — max 200 lines per frame — against a socket
// belonging to a handler that only upgrades, so the pump's own frames are what the test reads.
func TestWSLogsPumpBatching(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	pod, err := fixture.router.deps.Kube.GetPod("sess-one")
	if err != nil {
		t.Fatalf("GetPod: %v", err)
	}
	query := url.Values{"session": {"sess-one"}}

	t.Run("flushes the tail before reporting the end", func(t *testing.T) {
		serverConn, client := wsSocketPair(t)
		lines := make(chan dto.LogLine, 3)
		for _, text := range []string{"one", "two", "three"} {
			lines <- dto.LogLine{Ts: nowString(), Stream: "stdout", Text: text}
		}
		close(lines)

		reason, switched := fixture.router.pumpWSLogs(serverConn, "app", pod.UID, lines, make(chan wsControl), query)
		if switched != "" {
			t.Errorf("switched container = %q, want none", switched)
		}
		if reason != wsEndLogTruncated {
			t.Errorf("end reason = %q, want %q", reason, wsEndLogTruncated)
		}
		var frame dto.WsLinesFrame
		wsReadJSON(t, client, &frame)
		if len(frame.Lines) != 3 {
			t.Fatalf("lines frame carries %d lines, want all 3 buffered ones flushed before the end", len(frame.Lines))
		}
	})

	t.Run("caps a frame at 200 lines", func(t *testing.T) {
		serverConn, client := wsSocketPair(t)
		lines := make(chan dto.LogLine, wsLogBatchMaxLines+1)
		for i := 0; i < wsLogBatchMaxLines+1; i++ {
			lines <- dto.LogLine{Ts: nowString(), Stream: "stdout", Text: fmt.Sprintf("line-%d", i)}
		}
		close(lines)

		fixture.router.pumpWSLogs(serverConn, "app", pod.UID, lines, make(chan wsControl), query)
		var first dto.WsLinesFrame
		wsReadJSON(t, client, &first)
		if len(first.Lines) != wsLogBatchMaxLines {
			t.Fatalf("first frame carries %d lines, want the §13.2 cap of %d", len(first.Lines), wsLogBatchMaxLines)
		}
		var rest dto.WsLinesFrame
		wsReadJSON(t, client, &rest)
		if len(rest.Lines) != 1 {
			t.Errorf("second frame carries %d lines, want the 1 line past the cap", len(rest.Lines))
		}
	})

	t.Run("answers a switch with switched and names the new container", func(t *testing.T) {
		serverConn, client := wsSocketPair(t)
		controls := make(chan wsControl, 1)
		controls <- wsControl{
			messageType: websocket.TextMessage,
			body:        []byte(`{"v":1,"type":"switch","container":"sidecar"}`),
			kind:        "switch",
		}
		// The new container's stream is what §13.2's switch opens; with no lines pending the pump's only
		// move is the switched frame, which makes this case deterministic.
		reason, switched := fixture.router.pumpWSLogs(serverConn, "app", pod.UID,
			make(chan dto.LogLine), controls, url.Values{"session": {"sess-one"}})
		if reason != "" {
			t.Errorf("end reason = %q, want none for a switch", reason)
		}
		if switched != "sidecar" {
			t.Errorf("switched container = %q, want sidecar", switched)
		}
		var frame dto.WsSwitchedFrame
		wsReadJSON(t, client, &frame)
		if frame.Type != "switched" || frame.Container != "sidecar" || frame.Position != "tail" {
			t.Errorf("switched frame = %+v, want type=switched container=sidecar position=tail", frame)
		}
	})

	t.Run("a switch with a since window reports position since", func(t *testing.T) {
		serverConn, client := wsSocketPair(t)
		controls := make(chan wsControl, 1)
		controls <- wsControl{
			messageType: websocket.TextMessage,
			body:        []byte(`{"v":1,"type":"switch","container":"app"}`),
			kind:        "switch",
		}
		since := nowString()
		fixture.router.pumpWSLogs(serverConn, "app", pod.UID, make(chan dto.LogLine), controls,
			url.Values{"session": {"sess-one"}, "since": {since}})
		var frame dto.WsSwitchedFrame
		wsReadJSON(t, client, &frame)
		if frame.Position != "since" || frame.Since != since {
			t.Errorf("switched frame = %+v, want position=since since=%q", frame, since)
		}
	})
}

// TestWSLogQueryAndContainerName pin the two small projections the log route builds: the pods/log
// request from the query string, and the container an empty parameter resolves to.
func TestWSLogQueryAndContainerName(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	pod, err := fixture.router.deps.Kube.GetPod("sess-one")
	if err != nil {
		t.Fatalf("GetPod: %v", err)
	}
	if got := wsContainerName(pod, ""); got != "app" {
		t.Errorf("wsContainerName(pod, \"\") = %q, want the pod's first container", got)
	}
	if got := wsContainerName(pod, "sidecar"); got != "sidecar" {
		t.Errorf("wsContainerName(pod, sidecar) = %q, want sidecar", got)
	}

	req := wsLogQuery(url.Values{"session": {"sess-one"}, "container": {"app"}, "tail": {"25"}}, "sess-one", "app")
	if !req.Follow || !req.Timestamps {
		t.Errorf("wsLogQuery produced %+v — a WS log read must follow and timestamp", req)
	}
	if req.Tail != 25 {
		t.Errorf("tail = %d, want the requested 25", req.Tail)
	}
	if req.Tail == 0 || req.Tail == wsLogDefaultTail {
		t.Errorf("tail = %d, want the client's value, not the default", req.Tail)
	}
	if got := wsLogQuery(url.Values{"session": {"sess-one"}}, "sess-one", "app").Tail; got != wsLogDefaultTail {
		t.Errorf("default tail = %d, want %d (openapi's LogTail default)", got, wsLogDefaultTail)
	}
	if got := wsLogQuery(url.Values{"session": {"sess-one"}, "tail": {"-1"}}, "sess-one", "app").Tail; got != wsLogDefaultTail {
		t.Errorf("tail from a negative parameter = %d, want the default", got)
	}
	if wsParamBool(url.Values{"previous": {"TRUE"}}, "previous") != true {
		t.Error("wsParamBool(TRUE) = false, want true — clients send every casing")
	}
}

// ——— §13.1 /ws/live ———

// TestWSLiveHelloAndSnapshot is §13.1's opening: hello with a resume token and the resource list, then
// one snapshot per resource. The SPA never sends the subscribe frame the spec makes optional ("omitted
// = all"), so the server must not wait for one.
func TestWSLiveHelloAndSnapshot(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	conn := fixture.socket(t, "/api/v1/ws/live", fixture.router.handleWSLive)

	var hello dto.WsHelloFrame
	wsReadJSON(t, conn, &hello)
	if hello.Type != "hello" {
		t.Fatalf("first frame = %+v, want type=hello", hello)
	}
	if !strings.HasPrefix(hello.ResumeToken, "rt_") {
		t.Errorf("resume token = %q, want an rt_ token the client can echo back on reconnect", hello.ResumeToken)
	}
	if _, err := time.Parse(time.RFC3339, hello.ServerTime); err != nil {
		t.Errorf("server time = %q: %v", hello.ServerTime, err)
	}
	// The resource list is asserted whole: §13.1's hello example is ["sessions","drift","audit"],
	// and every name the example advertises must be one hello actually carries (F19 closed the gap
	// drift was missing from).
	if !slices.Contains(hello.Resources, "sessions") {
		t.Errorf("resources = %v, want sessions among them", hello.Resources)
	}
	if !slices.Equal(hello.Resources, []string{"sessions", "drift", "audit"}) {
		t.Errorf("resources = %v, want the spec's own example list [sessions drift audit]", hello.Resources)
	}

	var snapshot dto.WsSnapshotFrame
	wsReadJSON(t, conn, &snapshot)
	if snapshot.Type != "snapshot" || snapshot.Resource != "sessions" {
		t.Fatalf("second frame = %+v, want a sessions snapshot", snapshot)
	}
	if len(snapshot.Items) != 1 || snapshot.Items[0]["id"] != "sess-one" {
		t.Errorf("sessions snapshot items = %v, want the one pod in the cache", snapshot.Items)
	}
	if snapshot.Resynced {
		t.Error("a first connect's snapshot is flagged resynced, want it only on a stale resume")
	}

	// The drift snapshot: F19's frame. The fixture's one pod has no owner, so its report is the
	// empty kind — the entry still carries the pod's identity and the ignore list.
	var driftSnap dto.WsSnapshotFrame
	wsReadJSON(t, conn, &driftSnap)
	if driftSnap.Type != "snapshot" || driftSnap.Resource != "drift" {
		t.Fatalf("third frame = %+v, want a drift snapshot", driftSnap)
	}
	if len(driftSnap.Items) != 1 || driftSnap.Items[0]["id"] != "sess-one" {
		t.Errorf("drift snapshot items = %v, want the one pod in the cache, keyed by id", driftSnap.Items)
	}
	var auditSnap dto.WsSnapshotFrame
	wsReadJSON(t, conn, &auditSnap)
	if auditSnap.Type != "snapshot" || auditSnap.Resource != "audit" {
		t.Fatalf("fourth frame = %+v, want an audit snapshot", auditSnap)
	}
}

// TestWSLiveDriftSnapshot pins the drift resource's items (WP66, F19): one entry per session carrying
// that session's REST drift DTO — the shape rule §13.1's snapshot follows — and, field for field,
// equal to what GET …/drift answers for the same pod. The fixture is sessions_test.go's: a pod with
// an owning StatefulSet whose memory request genuinely drifts (the template's 1Gi vs the pod's
// 1024Mi), plus this file's ownerless sess-one, whose report the §4.5 route answers empty and so
// must the projection answer empty too.
func TestWSLiveDriftSnapshot(t *testing.T) {
	fixture := newWSFixture(t, append(fixtureObjects(t), wsPod("sess-one"))...)

	// The drift comparison reads the StatefulSet from the informer's indexer, so wait for that
	// informer the way awaitCache waits for pods — a snapshot taken before the sync would report
	// the ownerless kind for every pod.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := fixture.router.deps.Kube.GetStatefulSet(fixtureOwner); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the cache never reported the %q StatefulSet", fixtureOwner)
		}
		time.Sleep(20 * time.Millisecond)
	}

	conn := fixture.socket(t, "/api/v1/ws/live", fixture.router.handleWSLive)
	var hello dto.WsHelloFrame
	wsReadJSON(t, conn, &hello)
	if !slices.Contains(hello.Resources, "drift") {
		t.Fatalf("hello resources = %v, want drift advertised — F19", hello.Resources)
	}

	byResource := make(map[string]dto.WsSnapshotFrame)
	for i := 0; i < 3; i++ {
		var snap dto.WsSnapshotFrame
		wsReadJSON(t, conn, &snap)
		byResource[snap.Resource] = snap
	}
	snap, ok := byResource["drift"]
	if !ok {
		t.Fatalf("the connect produced snapshots for %v, want a drift snapshot among them",
			slices.Sorted(maps.Keys(byResource)))
	}
	if len(snap.Items) != 2 {
		t.Fatalf("drift snapshot items = %v, want one entry per session (the two pods in the cache)", snap.Items)
	}
	byID := make(map[string]map[string]any, len(snap.Items))
	for _, item := range snap.Items {
		id, _ := item["id"].(string)
		byID[id] = item
	}
	drifted, ok := byID[fixtureSession]
	if !ok {
		t.Fatalf("drift snapshot keys = %v, want the %q entry — every entry carries `id`, the key wsIndexByID diffs by",
			maps.Keys(byID), fixtureSession)
	}
	if drifted["drifted"] != true {
		t.Errorf("drift[%q] drifted = %v, want true — the fixture's memory request genuinely drifts",
			fixtureSession, drifted["drifted"])
	}
	if count, ok := drifted["driftedFields"].(float64); !ok || count <= 0 {
		t.Errorf("drift[%q] driftedFields = %v, want a positive count", fixtureSession, drifted["driftedFields"])
	}
	if fields, ok := drifted["fields"].([]any); !ok || len(fields) == 0 {
		t.Errorf("drift[%q] fields = %v, want the field-by-field comparison", fixtureSession, drifted["fields"])
	}
	// The ownerless pod takes the route's own empty-report arm: a session that exists, with no
	// template to compare against — the projection must follow, not drop the entry.
	ownerless, ok := byID["sess-one"]
	if !ok {
		t.Fatalf("drift snapshot keys = %v, want the ownerless sess-one entry too", maps.Keys(byID))
	}
	if ownerless["drifted"] != false || ownerless["driftedFields"] != float64(0) {
		t.Errorf("drift[sess-one] = %v, want the empty report an ownerless session gets", ownerless)
	}
	if fields, ok := ownerless["fields"].([]any); !ok || len(fields) != 0 {
		t.Errorf("drift[sess-one] fields = %v, want none — the empty report", ownerless["fields"])
	}

	// The shape claim itself: strip the `id` alias ws.go adds and the item must be the REST body,
	// byte-for-byte in the JSON sense — the same round trip wsAsMap gives the sessions entry.
	rec := doRequest(fixture.router, http.MethodGet, "/api/v1/sessions/"+fixtureSession+"/drift", fixture.token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sessions/%s/drift = %d, want 200: %s", fixtureSession, rec.Code, truncate(rec.Body.String()))
	}
	var rest map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rest); err != nil {
		t.Fatalf("decode the REST drift body: %v (%s)", err, truncate(rec.Body.String()))
	}
	item := maps.Clone(drifted)
	delete(item, "id")
	if !reflect.DeepEqual(item, rest) {
		t.Errorf("drift item (minus id) =\n%#v\nwant the REST body\n%#v", item, rest)
	}
}

// TestWSLiveRejectsMalformedResume is §13.1's 4402: a token that is not a token closes the socket, which
// is the branch live.ts handles by dropping the stored token and reconnecting cold.
func TestWSLiveRejectsMalformedResume(t *testing.T) {
	fixture := newWSFixture(t)
	conn := fixture.socket(t, "/api/v1/ws/live?resume=not-a-token", fixture.router.handleWSLive)
	if code := wsCloseError(t, conn); code != wsCloseResumeRejected {
		t.Errorf("socket closed with %d, want %d (§13's resume token rejected)", code, wsCloseResumeRejected)
	}
}

// TestWSLiveResumeRules pins the resume half that is not visible in a frame: which token is reused, when
// a snapshot has to be flagged resynced, and which resources a role may subscribe to.
//
// isolateWSRegistries is F124's half. The second lookup below registers the hard-coded token in the
// package-global wsLiveRegistry — that is the behaviour under test, not a side effect to apologise
// for — and the registry outlives the test, so on the second `-count` iteration the token is no
// longer unknown and the resynced assertion fails with a message about resume semantics. The helper
// hands the registry back the way it was found; see isolation_test.go for why restoring the
// pre-test state, rather than clearing it, is the shape that also leaves earlier tests' state alone.
func TestWSLiveResumeRules(t *testing.T) {
	isolateWSRegistries(t)
	admin := auth.Subject{ID: "sub_test", Role: auth.RoleAdmin}

	fresh, resynced := wsLiveResume(admin, nil, "")
	if resynced {
		t.Error("a connect with no resume token is flagged resynced, want a plain fresh stream")
	}
	if !strings.HasPrefix(fresh.token, "rt_") {
		t.Errorf("fresh token = %q, want the rt_ prefix", fresh.token)
	}

	// A well-formed token the registry never issued (the server restarted, or the buffer aged past the
	// five-minute window): a fresh state, flagged resynced, keeping the token the client asked for.
	unknown, resynced := wsLiveResume(admin, nil, "rt_deadbeef")
	if !resynced {
		t.Error("an unknown-but-valid resume token is not flagged resynced")
	}
	if unknown.token != "rt_deadbeef" {
		t.Errorf("token = %q, want the client's rt_deadbeef — the spec's client stores one token and re-sends it", unknown.token)
	}
	// The second lookup finds the state the first registered: a token outlives the socket it was issued
	// on, which is the whole point of resume.
	again, resynced := wsLiveResume(admin, nil, "rt_deadbeef")
	if resynced {
		t.Error("a token the registry knows is flagged resynced, want the state it names")
	}
	if again != unknown {
		t.Error("the registry returned a different state for the same token")
	}

	// The role gate §13.1's error example expresses ("role read-only cannot subscribe to resource
	// audit"), applied where the spec puts it: on what a subject may subscribe to. Drift joined the
	// set at WP66 (F19) with the route's own permission — §4.5 is RoleReadOnly — so a read-only
	// subject sees sessions and drift, and only audit is refused.
	readOnly := auth.Subject{ID: "sub_ro", Role: auth.RoleReadOnly}
	if visible := wsLiveVisible(readOnly); len(visible) != 2 || visible[0] != "sessions" || visible[1] != "drift" {
		t.Errorf("resources visible to read-only = %v, want [sessions drift]", visible)
	}
	if visible := wsLiveVisible(admin); !slices.Contains(visible, "audit") {
		t.Errorf("resources visible to admin = %v, want audit among them", visible)
	}

	for _, token := range []string{"deadbeef", "rt_zzzzzzzz", "rt_12", "rt_", ""} {
		if wsValidResumeToken(token) {
			t.Errorf("wsValidResumeToken(%q) = true, want false", token)
		}
	}
	for _, token := range []string{"rt_deadbeef", "rt_c81a2b3c4d5e6f70"} {
		if !wsValidResumeToken(token) {
			t.Errorf("wsValidResumeToken(%q) = false, want true", token)
		}
	}
}

// TestWSLivePollDiff is the delta half of §13.1: what a poll owes a client that already has a snapshot —
// add for new, update for changed, delete for gone, each with its sequence number and in the ring.
func TestWSLivePollDiff(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	admin := auth.Subject{ID: "sub_test", Role: auth.RoleAdmin}
	state := wsLiveNewState(admin, nil)

	// The fixture's informer set syncs in the background; a snapshot taken before sess-one is visible
	// would baseline a diff against a cluster the fixture already holds, and the add/update shape
	// below is what the baseline decides.
	awaitCache(t, fixture.router, 1)
	if _, err := fixture.router.wsLiveSnapshot(context.Background(), state, "sessions", false); err != nil {
		t.Fatalf("wsLiveSnapshot: %v", err)
	}
	if _, err := fixture.client.CoreV1().Pods(kube.DefaultNamespace).
		Create(context.Background(), wsPod("sess-two"), metav1.CreateOptions{}); err != nil {
		t.Fatalf("create sess-two: %v", err)
	}
	awaitCache(t, fixture.router, 2)
	// awaitCache releases when the store reports the second pod, and the store is the first half of
	// a delta's journey only (F130): the handler that bumps the generation counter every projected
	// ETag carries (api.md §1.5) runs on the informer's listener goroutine, behind the store write.
	// A poll in that gap projects sess-one with the generation the snapshot baselined — the update
	// this test asserts is missing — and an increment landing before the second poll makes that
	// poll non-empty too. This scenario produces exactly two increments (the fixture's initial list
	// adds sess-one, the create above adds sess-two; every other informer lists empty), so the
	// counter reaching two is the delivered delta the assertion diffs against, not a fixed settle.
	awaitGeneration(t, fixture.router, 2)

	deltas, err := fixture.router.wsLivePoll(context.Background(), state)
	if err != nil {
		t.Fatalf("wsLivePoll: %v", err)
	}
	// api.md §1.5 makes the informer generation half of every projection's ETag, so adding a pod moves
	// sess-one's projection too and the honest diff reports it as an update beside the add. Pinning the
	// count would pin that side effect of the ETag scheme — the FOLLOW-UPS this wave files against §13.1's
	// "one snapshot per resource, then deltas" — so the test picks the add out of the set by id.
	added, ok := wsFindDelta(deltas, "add", "sess-two")
	if !ok {
		t.Fatalf("deltas = %+v, want an add for the pod that appeared", deltas)
	}
	if added.Resource != "sessions" {
		t.Errorf("add delta resource = %q, want sessions", added.Resource)
	}
	if added.Item == nil {
		t.Fatal("an add delta carries no item, want the projected session")
	}
	if item, ok := (*added.Item).(map[string]any); !ok || item["id"] != "sess-two" {
		t.Errorf("add delta item = %v, want the projected sess-two", *added.Item)
	}
	update, ok := wsFindDelta(deltas, "update", "sess-one")
	if !ok {
		t.Errorf("deltas = %+v, want sess-one reported as updated — its ETag moved with the generation", deltas)
	} else if added.Seq <= update.Seq {
		t.Errorf("add seq %d does not follow update seq %d, want one sequence per resource, in order",
			added.Seq, update.Seq)
	}

	// A second poll with nothing changed owes nothing: a diff that varies between two identical states
	// is a diff that cannot be tested, and a client that re-renders on it is the bug.
	if again, err := fixture.router.wsLivePoll(context.Background(), state); err != nil {
		t.Fatalf("second wsLivePoll: %v", err)
	} else if len(again) != 0 {
		t.Errorf("second poll produced %+v, want no deltas", again)
	}

	// The ring keeps it for resume, and a `since` the buffer does not cover is stale — which is what
	// makes the caller send a snapshot flagged resynced instead of a silently short replay. Rings are
	// per resource, so the replay is measured against the sessions resource's deltas alone: since
	// WP66 the diff also spans drift, whose ring holds the other deltas.
	sessionDeltas := make([]dto.WsDeltaFrame, 0, len(deltas))
	for _, delta := range deltas {
		if delta.Resource == "sessions" {
			sessionDeltas = append(sessionDeltas, delta)
		}
	}
	frames, ok := state.rings["sessions"].replay("")
	if !ok || len(frames) != len(sessionDeltas) {
		t.Fatalf("ring replay = %v ok=%v, want the %d buffered sessions deltas", frames, ok, len(sessionDeltas))
	}
	if _, ok := state.rings["sessions"].replay("not-a-timestamp"); ok {
		t.Error("replay with an unparseable since reports itself current, want stale")
	}
	if _, ok := state.rings["sessions"].replay(rfc3339(time.Now().Add(time.Hour))); ok {
		t.Error("replay from a point after the buffer began reports itself current, want stale")
	}
}

// TestWSLivePollDeletes covers the third op, the one a snapshot-only server never produces: a session
// that went away. Since WP66 the gone session must leave **both** projections in one poll — the
// sessions resource and the drift resource it joined (F19) — because a client follows both.
func TestWSLivePollDeletes(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-one"))
	admin := auth.Subject{ID: "sub_test", Role: auth.RoleAdmin}
	state := wsLiveNewState(admin, nil)
	// Baseline both resources before the deletion: a resource never snapshotted diffs against an
	// empty baseline and owes no delete, which would let the drift half of this test pass by not
	// existing yet.
	awaitCache(t, fixture.router, 1)
	if _, err := fixture.router.wsLiveSnapshot(context.Background(), state, "sessions", false); err != nil {
		t.Fatalf("wsLiveSnapshot(sessions): %v", err)
	}
	if _, err := fixture.router.wsLiveSnapshot(context.Background(), state, "drift", false); err != nil {
		t.Fatalf("wsLiveSnapshot(drift): %v", err)
	}
	if err := fixture.client.CoreV1().Pods(kube.DefaultNamespace).
		Delete(context.Background(), "sess-one", metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete sess-one: %v", err)
	}
	awaitCache(t, fixture.router, 0)

	deltas, err := fixture.router.wsLivePoll(context.Background(), state)
	if err != nil {
		t.Fatalf("wsLivePoll: %v", err)
	}
	if len(deltas) != 2 {
		t.Fatalf("deltas = %+v, want two deletes — one from sessions and its twin from drift", deltas)
	}
	for i, wantResource := range []string{"sessions", "drift"} {
		if delta := deltas[i]; delta.Op != "delete" || delta.ID != "sess-one" {
			t.Errorf("deltas[%d] = %+v, want a delete of sess-one", i, delta)
		}
		if deltas[i].Resource != wantResource {
			t.Errorf("deltas[%d].Resource = %q, want %q", i, deltas[i].Resource, wantResource)
		}
		if deltas[i].Item != nil {
			t.Errorf("a delete delta carries an item (%v), want none — §13.1 declares item as *any", deltas[i].Item)
		}
	}
}

// TestWSLiveSubscribeNarrows pins the subscribe frame the SPA never sends: an empty list changes nothing
// ("omitted = all"), a list replaces the subscription, an unknown resource is not subscribed to, and a
// resource the role does not reach is refused rather than silently dropped.
func TestWSLiveSubscribeNarrows(t *testing.T) {
	admin := auth.Subject{ID: "sub_test", Role: auth.RoleAdmin}
	state := wsLiveNewState(admin, nil)

	if added, refused := state.subscribe(nil); len(added) != 0 || len(refused) != 0 {
		t.Errorf("an empty subscribe added %v refused %v, want nothing (omitted = all)", added, refused)
	}
	if added, refused := state.subscribe([]string{"sessions"}); len(added) != 0 || len(refused) != 0 {
		t.Errorf("subscribing to a resource already subscribed added %v refused %v, want nothing", added, refused)
	}
	added, refused := state.subscribe([]string{"sessions", "audit", "nonsense"})
	if len(added) != 1 || added[0] != "audit" || len(refused) != 0 {
		t.Errorf("subscribe added %v refused %v, want [audit] and no refusals — the one resource not already subscribed",
			added, refused)
	}
	if got := state.subscribed; len(got) != 2 || got[0] != "sessions" || got[1] != "audit" {
		t.Errorf("subscribed = %v, want [sessions audit] — the declared set, minus the unknown name", got)
	}

	// The role half, which is what the handler's error frame is generated from: read-only keeps sessions
	// and is refused audit, the exact pair §13.1's example names.
	readOnly := auth.Subject{ID: "sub_ro", Role: auth.RoleReadOnly}
	roState := wsLiveNewState(readOnly, nil)
	added, refused = roState.subscribe([]string{"sessions", "audit"})
	if len(added) != 0 || len(refused) != 1 || refused[0] != "audit" {
		t.Errorf("read-only subscribe added %v refused %v, want no additions and [audit] refused", added, refused)
	}
	if got := roState.subscribed; len(got) != 1 || got[0] != "sessions" {
		t.Errorf("read-only subscribed = %v, want [sessions] — a refused resource is not subscribed to", got)
	}
}

// ——— F140: the namespace-scope ruling on /ws/live ———

// restListAs answers GET /api/v1/sessions through the router's own chain — the auth middleware,
// the per-request Grants read — with the scoped member's bearer token on the request, and decodes
// the list. The F140 tests assert the socket answer against the REST answer, so the two must be
// asked of the same router over the same cache, resolved by the same chain: a subject put on the
// context by hand would never survive the middleware, which re-resolves from the credential.
func restListAs(t *testing.T, router *Router, raw string) dto.SessionList {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/sessions = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var list dto.SessionList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode the REST list: %v", err)
	}
	return list
}

// wsWsLiveDelta reads one frame off a live socket and fails unless it is a delta carrying the
// wanted id. The 2 s poll means the delta may be several frames behind the snapshot, so this skips
// nothing the route can legitimately send between them (a snapshot is written once per connect, and
// the deltas it is followed by are what the poll produces).
func wsWsLiveDelta(t *testing.T, conn *websocket.Conn, id string) dto.WsDeltaFrame {
	t.Helper()
	for {
		var frame dto.WsDeltaFrame
		wsReadJSON(t, conn, &frame)
		if frame.Type == "delta" && frame.ID == id {
			return frame
		}
	}
}

// wsLiveScopedFixture is the F140 fixture: the fixture's subject becomes a read-only member granted
// exactly one namespace (the finding's RoleReadOnly, not the RoleMember the F1 exec tests used —
// the live resources are both RoleReadOnly), and a member token is added for the leg that resolves
// the subject through the middleware the way production does.
type wsLiveScopedFixture struct {
	*wsFixture
	scoped auth.Subject
	raw    string // the member's bearer token, for the legs that go through the middleware
}

func newWSLiveScopedFixture(t *testing.T) wsLiveScopedFixture {
	t.Helper()
	fixture := newWSFixtureWithNamespaces(t, wsExecScript{}, auth.RoleReadOnly,
		[]string{"team-a", "team-b"},
		wsPodNS("machine-a", "team-a"), wsPodNS("machine-b", "team-b"))
	// The ID is the record's Owner, not its id: TokenRecord.Subject() builds the subject from
	// Owner, and the per-request Grants read is keyed by that ID (C3) — the same shape
	// terminals_test.go's grants land in the store under.
	scoped := auth.Subject{
		ID: "scoped", Username: "scoped", Role: auth.RoleReadOnly,
		Credential: auth.KindToken, Namespaces: []string{"team-a"},
	}
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := fixture.tokens.Add(raw, auth.TokenRecord{
		ID: scoped.ID, Owner: scoped.Username, Role: auth.RoleReadOnly, CreatedAt: now(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	// The grant source wired the way production wires it: the member holds exactly one namespace,
	// read per request (C3). The fixture's own token keeps its default (no source → the subject
	// carries whatever the fixture put on it), so only this token's legs change behaviour.
	grants := map[string][]string{scoped.ID: {"team-a"}} // keyed by subject ID = the token's Owner
	fixture.router.deps.Auth.Grants = func(_ context.Context, sub string) ([]string, error) {
		return slices.Clone(grants[sub]), nil
	}
	return wsLiveScopedFixture{wsFixture: fixture, scoped: scoped, raw: raw}
}

// TestWSLiveScopeRuling is F140 item 1 on /ws/live: the sessions and drift resources called
// ListPods() with no scope filter, so a read-only member granted one namespace received every
// watched namespace's pod summaries — the F137 shape, one route over, info-level instead of a
// root shell. This test fails on the unfixed tree at the first leg: the member's snapshot carries
// machine-b (team-b) beside machine-a, where the REST list would have shown only machine-a.
//
// The ruling is the one handleSessions runs (the row filter), on both the snapshot and the stream,
// with the two populations that must not change kept whole: the admin (sessionScope nil — every
// namespace) and the anonymous --auth off caller (no credential — unscoped by construction).
func TestWSLiveScopeRuling(t *testing.T) {
	isolateWSRegistries(t)
	f := newWSLiveScopedFixture(t)
	awaitCache(t, f.router, 2)

	// The snapshot legs: the resource list, then the sessions and drift snapshots the route sends.
	t.Run("scoped member sees only its grant set", func(t *testing.T) {
		server := wsServe(t, &f.scoped, f.router.handleWSLive)
		conn := wsDial(t, server, "/api/v1/ws/live")

		var hello dto.WsHelloFrame
		wsReadJSON(t, conn, &hello)
		if !slices.Equal(hello.Resources, []string{"sessions", "drift"}) {
			t.Fatalf("resources = %v, want [sessions drift] — the role gate is unchanged", hello.Resources)
		}
		var sessions dto.WsSnapshotFrame
		wsReadJSON(t, conn, &sessions)
		var drift dto.WsSnapshotFrame
		wsReadJSON(t, conn, &drift)

		// The REST list is the behaviour to match, so assert against it rather than a re-statement:
		// the same member — same token, same per-request grant read — asked GET /api/v1/sessions
		// over the same cache through the same auth chain.
		rest := restListAs(t, f.router, f.raw)
		if len(rest.Items) != 1 || rest.Items[0].ID != "machine-a" {
			t.Fatalf("the fixture is wrong: the REST list holds %d items, want [machine-a]", len(rest.Items))
		}
		// And the socket answer must equal it — machine-a in, machine-b out, in both resources.
		for _, snap := range []dto.WsSnapshotFrame{sessions, drift} {
			ids := make([]string, 0, len(snap.Items))
			for _, item := range snap.Items {
				id, _ := item["id"].(string)
				ids = append(ids, id)
			}
			if !slices.Equal(ids, []string{"machine-a"}) {
				t.Errorf("%s snapshot ids = %v, want [machine-a] — machine-b in %s is the F140 leak "+
					"(the member holds no grant in team-b)", snap.Resource, ids, snap.Resource)
			}
		}
	})

	// The admin leg: sessionScope returns nil for an admin, so the grant set is never consulted.
	t.Run("admin is unscoped", func(t *testing.T) {
		admin := auth.Subject{ID: "sub_live_admin", Role: auth.RoleAdmin}
		server := wsServe(t, &admin, f.router.handleWSLive)
		conn := wsDial(t, server, "/api/v1/ws/live")
		var hello dto.WsHelloFrame
		wsReadJSON(t, conn, &hello)
		var sessions dto.WsSnapshotFrame
		wsReadJSON(t, conn, &sessions)
		var drift dto.WsSnapshotFrame
		wsReadJSON(t, conn, &drift)
		for _, snap := range []dto.WsSnapshotFrame{sessions, drift} {
			if len(snap.Items) != 2 {
				t.Errorf("%s snapshot holds %d items (%v), want both machines — the fix must not lock admins out",
					snap.Resource, len(snap.Items), snap.Items)
			}
		}
	})

	// The anonymous leg: the --auth off subject carries no credential, so sessionScope's
	// Authenticated() branch returns nil and the resource is unscoped — unchanged by the fix.
	// auth.Anonymous() is the bare off-mode subject; the role is set to read-only because the live
	// resources are RoleReadOnly and wsLiveVisible filters by role — the same shape a real off-mode
	// caller with a role-bearing token takes, minus the credential.
	t.Run("anonymous --auth off is unscoped", func(t *testing.T) {
		anon := auth.Anonymous() // Credential KindNone — the off-mode subject
		anon.Role = auth.RoleReadOnly
		server := wsServe(t, &anon, f.router.handleWSLive)
		conn := wsDial(t, server, "/api/v1/ws/live")
		var hello dto.WsHelloFrame
		wsReadJSON(t, conn, &hello)
		var sessions dto.WsSnapshotFrame
		wsReadJSON(t, conn, &sessions)
		var drift dto.WsSnapshotFrame
		wsReadJSON(t, conn, &drift)
		for _, snap := range []dto.WsSnapshotFrame{sessions, drift} {
			if len(snap.Items) != 2 {
				t.Errorf("%s snapshot holds %d items, want both machines — an --auth off caller must see what it saw before",
					snap.Resource, len(snap.Items))
			}
		}
	})
}

// TestWSLiveScopeStreamIsFiltered pins the half a snapshot-only fix would miss: the member's *stream*
// must not carry another namespace's events either. wsLivePoll re-runs the (now filtered) projection
// every 2 s and diffs, so an out-of-scope pod's arrival produces no add/update delta at all — the
// member sees nothing while team-b gains a machine — and the revoke-after-connect leg proves the
// scope is the connect's: a stream built under a wider grant stops emitting a namespace the moment a
// narrower reconnect supersedes it, which is the mid-connection-revocation answer (the state is
// per connect; a revoked member's next connect re-snapshots and the diff answers the departed pod
// with a delete).
func TestWSLiveScopeStreamIsFiltered(t *testing.T) {
	// team-b is in the watched set up front (a namespace no informer watches never reaches the
	// cache — the fixture widens on object namespaces, and machine-b is created below, after
	// Start), so the create is a cache event, not a phantom.
	fixture := newWSFixtureWithNamespaces(t, wsExecScript{}, auth.RoleAdmin,
		[]string{"team-b"}, wsPod("sess-one"))
	admin := auth.Subject{ID: "sub_test", Role: auth.RoleAdmin}
	// The member is granted the managed namespace only; machine-b lands in a watched namespace the
	// member holds no grant in, so the two streams differ by *scope* alone — the scope set is the
	// whole ruling, and a pod in a namespace the member is not granted must not reach their stream
	// even though the cache holds it.
	memberScope := map[string]bool{fixture.managed: true}
	wide := wsLiveNewState(admin, nil)

	if _, err := fixture.router.wsLiveSnapshot(context.Background(), wide, "sessions", false); err != nil {
		t.Fatalf("wsLiveSnapshot: %v", err)
	}
	// A member granted the managed namespace, under the same scope: the baseline both streams diff
	// against is taken under their scope, so the member's index holds only what they may see.
	member := auth.Subject{ID: "sub_stream_member", Role: auth.RoleReadOnly}
	narrow := wsLiveNewState(member, memberScope)
	if _, err := fixture.router.wsLiveSnapshot(context.Background(), narrow, "sessions", false); err != nil {
		t.Fatalf("wsLiveSnapshot(member): %v", err)
	}

	// The new pod goes into a watched-but-not-granted namespace — "team-b" is watched by the
	// fixture (every namespace an object lives in joins the watched set, F140) but the member's
	// scope holds only the managed one, so the two streams differ by scope alone.
	if _, err := fixture.client.CoreV1().Pods("team-b").
		Create(context.Background(), wsPodNS("machine-b", "team-b"), metav1.CreateOptions{}); err != nil {
		t.Fatalf("create machine-b in team-b: %v", err)
	}
	awaitCache(t, fixture.router, 2)
	// awaitCache releases when the store reports the second pod; the ETag-carrying generation bump
	// that rides with the delta (F130) runs behind it, so wait for the counter the same way
	// TestWSLivePollDiff does before any poll — the scenario's own arithmetic is one increment per
	// pod the fixture listed and one per pod created.
	awaitGeneration(t, fixture.router, 2)

	// The admin's stream still carries it: the filter is the member's, not the route's.
	adminDeltas, err := fixture.router.wsLivePoll(context.Background(), wide)
	if err != nil {
		t.Fatalf("wsLivePoll(admin): %v", err)
	}
	if delta, ok := wsFindDelta(adminDeltas, "add", "machine-b"); !ok {
		t.Errorf("admin deltas = %+v, want an add for machine-b — the fix must not blind the admin", adminDeltas)
	} else if delta.Resource != "sessions" {
		t.Errorf("machine-b delta resource = %q, want sessions", delta.Resource)
	}

	// The member's stream owes nothing for it — neither the add of the pod nor any update of an
	// in-scope pod whose ETag moved with the same generation.
	memberDeltas, err := fixture.router.wsLivePoll(context.Background(), narrow)
	if err != nil {
		t.Fatalf("wsLivePoll(member): %v", err)
	}
	for _, delta := range memberDeltas {
		if delta.ID == "machine-b" {
			t.Errorf("member deltas = %+v, want no delta for machine-b — an out-of-scope pod must not "+
				"reach the stream, not only the snapshot", memberDeltas)
			break
		}
	}

	// The second admin poll owes nothing: the diff is stable between identical states, which is the
	// baseline the member's emptiness above is measured against.
	if wideAgain, err := fixture.router.wsLivePoll(context.Background(), wide); err != nil {
		t.Fatalf("wsLivePoll(admin, second): %v", err)
	} else if len(wideAgain) != 0 {
		t.Errorf("the second admin poll produced %+v, want no deltas", wideAgain)
	}

	// The revocation answer, stated the way the finding's revocation case lives in production:
	// the stream a member holds is built under the scope its connect resolved, and the diff that
	// stream polls answers what the scope covers. A member whose grant was taken away reconnects —
	// the state is per connect (wsLiveResume keeps a known token's state exactly as it keeps the
	// role, the one rule for both), so the revocation lands on the next connect: its snapshot never
	// carries the revoked namespace, and between that snapshot and the next poll the diff owes the
	// departed machine no add. A live socket keeps its connect's scope until it reconnects — the
	// same rule as the state's role — so the revocation is visible at the reconnect boundary, not
	// as a mid-stream delete.
	revoked := wsLiveNewState(member, map[string]bool{"team-a": true})
	if _, err := fixture.router.wsLiveSnapshot(context.Background(), revoked, "sessions", false); err != nil {
		t.Fatalf("wsLiveSnapshot(revoked): %v", err)
	}
	revokedDeltas, err := fixture.router.wsLivePoll(context.Background(), revoked)
	if err != nil {
		t.Fatalf("wsLivePoll(revoked): %v", err)
	}
	for _, delta := range revokedDeltas {
		if delta.Resource == "sessions" && delta.ID == "machine-b" {
			t.Errorf("a team-a-scoped state emitted %+v for machine-b — the scope must bind the stream, "+
				"not only the snapshot", delta)
			break
		}
	}
}

// TestWSLiveRevokedGrantRescopesOnReconnect is F140's revocation case, run the way production runs
// it: the grant set resolves per request (C3 — no in-process grant cache), the subject is resolved
// through the middleware, and the live stream is built from that subject. The member connects while
// granted team-a and team-b, the grant on team-b is revoked, the member reconnects — and the
// reconnect's snapshot must never carry team-b's machine again. This is the live analogue of
// TestTerminalsRevokedGrantDeniesOwnedRow: the same per-request resolution, on the socket path.
//
// It fails on the unfixed tree at the second connect: the resource projected every watched
// namespace regardless of the subject, so the revoked machine-b is still in the snapshot.
func TestWSLiveRevokedGrantRescopesOnReconnect(t *testing.T) {
	isolateWSRegistries(t)
	fixture := newWSFixtureWithNamespaces(t, wsExecScript{}, auth.RoleReadOnly,
		[]string{"team-a", "team-b"},
		wsPodNS("machine-a", "team-a"), wsPodNS("team-b-machine", "team-b"))
	// The grant source the fixture does not wire: the store's namespace grants, the same shape
	// terminals_test.go's revocation test uses. authenticate consults it per request, so a revoke
	// is dead when it is revoked — on the next connect, which is what this test exercises.
	grants := make(map[string][]string) // sub → namespaces, the member's live grant set
	fixture.router.deps.Auth.Grants = func(_ context.Context, sub string) ([]string, error) {
		return slices.Clone(grants[sub]), nil
	}
	// The subject ID is the token's Owner ("revoked"), not its id — TokenRecord.Subject() builds
	// the subject from Owner, and the per-request Grants read is keyed by that ID.
	grants["revoked"] = []string{"team-a", "team-b"}

	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := fixture.tokens.Add(raw, auth.TokenRecord{
		ID: "tok_live_revoked", Owner: "revoked", Role: auth.RoleReadOnly, CreatedAt: now(),
	}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	awaitCache(t, fixture.router, 2)

	// The fixture's router IS the production chain: table rows, the auth middleware resolving the
	// bearer token, and the per-request Grants read wired above. Nothing hand-rolled — the point of
	// the test is that the chain resolves the subject per connect, so the chain under test must be
	// the real one, middleware and all.
	server := httptest.NewServer(fixture.router)
	t.Cleanup(server.Close)

	dialLive := func(t *testing.T) *websocket.Conn {
		t.Helper()
		conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+
			"/api/v1/ws/live", http.Header{"Authorization": {"Bearer " + raw}})
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err != nil {
			status := "no response"
			if resp != nil {
				status = resp.Status
			}
			t.Fatalf("dial /ws/live: %v (server answered %s)", err, status)
		}
		t.Cleanup(func() { _ = conn.Close() })
		var hello dto.WsHelloFrame
		wsReadJSON(t, conn, &hello)
		return conn
	}
	liveIDs := func(t *testing.T, conn *websocket.Conn, resource string) []string {
		t.Helper()
		var snap dto.WsSnapshotFrame
		wsReadJSON(t, conn, &snap)
		if snap.Resource != resource {
			t.Fatalf("snapshot resource = %q, want %q", snap.Resource, resource)
		}
		ids := make([]string, 0, len(snap.Items))
		for _, item := range snap.Items {
			id, _ := item["id"].(string)
			ids = append(ids, id)
		}
		return ids
	}
	restListIDs := func(t *testing.T) []string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		fixture.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/sessions = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
		}
		var list dto.SessionList
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("decode the REST list: %v", err)
		}
		ids := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			ids = append(ids, item.ID)
		}
		return ids
	}

	t.Run("granted both namespaces, sees both machines", func(t *testing.T) {
		conn := dialLive(t)
		for _, resource := range []string{"sessions", "drift"} {
			if ids := liveIDs(t, conn, resource); !slices.Contains(ids, "machine-a") ||
				!slices.Contains(ids, "team-b-machine") {
				t.Errorf("%s snapshot ids = %v, want both machines — the member is granted both", resource, ids)
			}
		}
	})

	// The revocation: dead when revoked, C3's rule — the next connect carries the narrower set.
	grants["revoked"] = []string{"team-a"}

	t.Run("after revocation the reconnect carries only the granted namespace", func(t *testing.T) {
		conn := dialLive(t)
		for _, resource := range []string{"sessions", "drift"} {
			ids := liveIDs(t, conn, resource)
			if !slices.Contains(ids, "machine-a") {
				t.Errorf("%s snapshot ids = %v, want machine-a — the revocation must not lock the member out of its own namespace", resource, ids)
			}
			for _, id := range ids {
				if id == "team-b-machine" {
					t.Errorf("%s snapshot carries %q after the team-b grant was revoked (%v) — the F140 leak, "+
						"now through a revoked grant", resource, id, ids)
					break
				}
			}
		}
		// The REST list is the behaviour to match: it already resolved per request, so the same
		// token now answers only machine-a — the socket must agree with it, not lag it.
		if ids := restListIDs(t); !slices.Equal(ids, []string{"machine-a"}) {
			t.Errorf("REST list ids = %v, want [machine-a] — the fixture's premise broke", ids)
		}
	})
}

// ——— the shared plumbing ———

// TestWSUpgradeMatrix pins the two pieces every §13 route shares: the same-origin rule and the per-subject
// stream budget's accounting.
func TestWSUpgradeMatrix(t *testing.T) {
	same := httptest.NewRequest(http.MethodGet, "http://app.test/api/v1/ws/live", nil)
	same.Header.Set("Origin", "http://app.test")
	if !wsSameOrigin(same) {
		t.Error("a same-origin request is rejected")
	}
	cross := httptest.NewRequest(http.MethodGet, "http://app.test/api/v1/ws/live", nil)
	cross.Header.Set("Origin", "http://evil.test")
	if wsSameOrigin(cross) {
		t.Error("a cross-origin request is accepted — the default that lets any page open a terminal with this visitor's cookie")
	}
	// curl, a Go dialer and a native client send no Origin; §13 authenticates them the same way REST does.
	browserless := httptest.NewRequest(http.MethodGet, "http://app.test/api/v1/ws/live", nil)
	if !wsSameOrigin(browserless) {
		t.Error("a request with no Origin is rejected")
	}
	broken := httptest.NewRequest(http.MethodGet, "http://app.test/api/v1/ws/live", nil)
	broken.Header.Set("Origin", "not a url")
	if wsSameOrigin(broken) {
		t.Error("an unparseable Origin is accepted")
	}

	// §14's budget, exercised directly so every channel's limit is checked without holding three sockets
	// open per channel.
	for _, channel := range []struct {
		name  string
		limit int
	}{
		{wsChannelExec, wsExecLimit},
		{wsChannelLogs, wsLogsLimit},
	} {
		var releases []func()
		for range channel.limit {
			release := wsAcquireStream("sub_budget", channel.name, channel.limit)
			if release == nil {
				t.Fatalf("%s: the %dth slot was refused, want %d before the limit", channel.name, len(releases)+1, channel.limit)
			}
			releases = append(releases, release)
		}
		if release := wsAcquireStream("sub_budget", channel.name, channel.limit); release != nil {
			t.Errorf("%s: a slot past the limit was granted, want nil so the handler closes 4409", channel.name)
		}
		for _, release := range releases {
			release()
			release() // idempotent: a double release must not free someone else's slot.
		}
		if release := wsAcquireStream("sub_budget", channel.name, channel.limit); release == nil {
			t.Errorf("%s: no slot left after every session released, want the budget emptied", channel.name)
		} else {
			release()
		}
	}
	// A subject with no limit (live) always gets a release, so callers have one shape.
	if release := wsAcquireStream("sub_unlimited", wsChannelLive, wsLiveLimit); release == nil {
		t.Error("an unlimited channel returned no release, want a no-op release")
	} else {
		release()
	}
	// An empty subject cannot be budgeted, and must not be counted against a shared bucket.
	if release := wsAcquireStream("", wsChannelExec, wsExecLimit); release == nil {
		t.Error("an anonymous exec was refused, want an unlimited no-op")
	} else {
		release()
	}
}

// TestWSFrameEnvelope pins the one shape all three channels share: every frame carries {"v":1,"type":…},
// and the dto types that re-declare Type must set both fields — the outer one is what encoding wins on,
// and the embedded one carries `v`.
func TestWSFrameEnvelope(t *testing.T) {
	body, err := json.Marshal(wsErrorFrame("forbidden", "role read-only cannot subscribe to resource audit"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := string(body); got != `{"v":1,"type":"error","code":"forbidden","message":"role read-only cannot subscribe to resource audit"}` {
		t.Errorf("error frame = %s", got)
	}
	if envelope := wsEnvelope("lines"); envelope.V != wsProtocolVersion || envelope.Type != "lines" {
		t.Errorf("embedded envelope = %+v, want v=1 type=lines", envelope)
	}
}

// wsSocketPair returns a server-side socket wrapped the way a handler wraps it, plus the client end.
// It exists for the tests that need to write to a socket without running the route that owns one —
// pumpWSLogs is tested against the socket it was handed, not against a route's own protocol.
func wsSocketPair(t *testing.T) (*wsConn, *websocket.Conn) {
	t.Helper()
	done := make(chan struct{})
	upgraded := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := wsUpgrader.Upgrade(w, req, nil)
		if err != nil {
			return
		}
		upgraded <- conn
		<-done
	}))
	t.Cleanup(func() { close(done); server.Close() })

	// The dial comes first as its own statement, not inside the return: Go leaves the evaluation order of
	// a return's operands unspecified, and evaluating the wsConn literal first blocks on <-upgraded before
	// anything has dialed — the server never upgrades and the test hangs until the package times out.
	client := wsDial(t, server.URL, "")
	return &wsConn{conn: <-upgraded}, client
}

// awaitCache waits for the informer cache to report n pods. The kube read path is cache-backed by
// contract, so a test that mutates the clientset has to wait for the watch to deliver — a poll that
// raced the cache would pass or fail on scheduling.
func awaitCache(t *testing.T, router *Router, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		pods, err := router.deps.Kube.ListPods()
		if err != nil {
			t.Fatalf("ListPods: %v", err)
		}
		if len(pods) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the cache reports %d pods, want %d", len(pods), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// awaitGeneration waits for the informer's delta counter to reach want. The counter is bumped on
// the informer's listener goroutine, after the store already holds the delta — so a test that waits
// on the store alone (awaitCache) can still poll a projection whose ETag carries the pre-delta
// generation, the race TestWSLivePollDiff's flake lived in (F130). The want is the scenario's own
// arithmetic: one increment per informer delta, one per pod the fixture listed and one per pod it
// created. The deadline makes a handler that never runs a reported bug rather than a hang, the
// shape awaitCache and awaitAudit already use.
func awaitGeneration(t *testing.T, router *Router, want uint64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := router.deps.Kube.Generation()
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the informer generation is %d, want %d — a delta reached the store but never the handlers", got, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ——— WP44: §13.2 and §5 render one line the same way ———

// TestLogLineParsersAgreeOnOneLine pins the convergence of the two log-line parsers. The REST tail
// (sessions.go's parseLogLine) and the WS stream (this file's wsParseLogLine) share one prefix cut
// — parseLogLineParts — so the same pod's log renders the same over both transports. Before WP44
// the ws half cut only the timestamp and its `text` still carried the "stdout " token: same log,
// two renderings, which e2e/journeys/05-logs.spec.ts documented in its own comment. The expectations
// are written out literally rather than taken from the shared parser, so a mutation inside
// parseLogLineParts itself fails the table instead of moving both sides with it. The lines are
// written out rather than taken from a fixture because the client-go fake answers pods/log with
// unprefixed text, and the case that matters is the prefixed one the real subresource emits.
//
// An unparseable line (a log that predates the timestamps flag, a truncated first line) keeps its
// whole text in both parsers; `ts` differs by design — the ws half stamps the server clock and the
// REST half leaves it empty — which is the one difference the two entry points keep. `stream`
// stopped differing at WP66 (F18): the ws fallback answered "stdout" for a line whose stream is
// unknown, a guess standing in for a missing label; it answers "" now, the value the REST half has
// always given the same case.
func TestLogLineParsersAgreeOnOneLine(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		wantText   string
		wantTs     string
		wantStream string
		parsed     bool
	}{
		{"stdout line", "2026-12-17T08:59:41Z stdout cmuxd-remote: serving on :2222",
			"cmuxd-remote: serving on :2222", "2026-12-17T08:59:41Z", "stdout", true},
		{"stderr line", "2026-12-17T08:59:42Z stderr k3s[1234]: probe failed",
			"k3s[1234]: probe failed", "2026-12-17T08:59:42Z", "stderr", true},
		{"line without a prefix", "fake logs", "fake logs", "", "", false},
		{"truncated prefix", "2026-12-17T08:59:43Z stdout", "2026-12-17T08:59:43Z stdout", "", "", false},
		{"unparseable stamp", "yesterday 08:59:44Z stdout hello", "yesterday 08:59:44Z stdout hello", "", "", false},
		// The stream-name whitelist's own row: a valid stamp with a stream token that is neither
		// stdout nor stderr. Added at merge — the orchestrator's Mutant B (delete the whitelist
		// clause) survived the original four rows, because every one of them fails the cut or the
		// stamp before the stream check is reached.
		{"bogus stream name", "2026-12-17T08:59:45Z metrics hello", "2026-12-17T08:59:45Z metrics hello", "", "", false},
	} {
		want := dto.LogLine{Ts: tc.wantTs, Stream: tc.wantStream, Text: tc.wantText}
		if rest := parseLogLine([]byte(tc.line)); rest != want {
			t.Errorf("%s: REST rendered %+v, want %+v", tc.name, rest, want)
		}
		ws := wsParseLogLine(tc.line, true)
		if ws.Text != tc.wantText {
			t.Errorf("%s: WS text = %q, want %q", tc.name, ws.Text, tc.wantText)
		}
		if tc.parsed {
			// The stream is a fact about the line: §13.2's frame example carries "stream": "stderr",
			// so the ws half reads it from the prefix instead of assuming "stdout".
			if ws.Stream != tc.wantStream {
				t.Errorf("%s: WS stream = %q, want %q", tc.name, ws.Stream, tc.wantStream)
			}
		} else if ws.Stream != "" {
			// Nothing to read the stream from: unknown on both halves. The ws fallback answers "" the
			// way the REST half does — "" is the shared stand-in for an unlabelled line's stream, and
			// any other value is a guess (WP66, F18; it used to be "stdout").
			t.Errorf("%s: WS stream = %q, want the empty stand-in the REST half uses for an unlabelled line",
				tc.name, ws.Stream)
		}
	}
}
