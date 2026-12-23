package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	"github.com/syst-m/cmux-manager-web/internal/metrics"
)

// write.go is the write half of the package: the mutations api.md §4-§7 perform, plus the two
// streaming subresources (pods/log, pods/exec) that are neither reads nor writes in the CRUD sense.
//
// Every method here goes to the API server through the typed clientset — the cache is a read path and
// a write cannot be answered from it — and each one bumps nothing: the informer's delete/add events
// are what move the generation counter, so a write's effect on an ETag arrives through the watch
// rather than from the caller's optimism.
//
// M9 (WP104) stopped the write path from assuming one namespace. A write names its object, not its
// namespace: writeNamespace asks the cache where the object lives and the manager's own namespace is
// the fallback when the cache cannot answer. The sessions read path no longer assumes one namespace
// and the write path follows it through the same resolution.

// writeNamespace resolves the namespace one write targets. The object's own namespace — where the
// cache last saw it — wins over the manager's own; when the cache has not synced or the object is
// unknown to it (the API server can still answer for an object the watch has not delivered), the
// manager's own namespace is the answer, which is the pre-WP104 behaviour in exactly the cases the
// cache cannot speak for.
func (c *Client) writeNamespace(get func() (metav1.Object, error)) string {
	if obj, err := get(); err == nil {
		if ns := obj.GetNamespace(); ns != "" {
			return ns
		}
	}
	return c.cfg.Namespace
}

// DefaultGracePeriod is the terminationGracePeriodSeconds a pod delete uses when the caller does not
// name one — the pod spec's own value, which is what kubectl's default also resolves to.
const DefaultGracePeriod int64 = 30

// DeletePod deletes a pod: api.md §4.1's `POST /sessions/{id}/restart` ("deletes the pod; the
// StatefulSet recreates it with the same name and the PVC is untouched"). The session id is the pod
// name, so the handler passes the path parameter straight through.
//
// graceSeconds nil means DefaultGracePeriod. A caller that passes a value is expressing the api.md
// §4.1 nuance that a session with an attached terminal wants a longer grace than a headless one.
func (c *Client) DeletePod(ctx context.Context, name string, graceSeconds *int64) error {
	opts := metav1.DeleteOptions{}
	if graceSeconds != nil {
		opts.GracePeriodSeconds = graceSeconds
	} else {
		g := DefaultGracePeriod
		opts.GracePeriodSeconds = &g
	}
	ns := c.writeNamespace(func() (metav1.Object, error) { return c.GetPod(name) })
	err := c.clientset.CoreV1().Pods(ns).Delete(ctx, name, opts)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("kube: delete pod %s: %w", name, ErrNotFound)
		}
		return fmt.Errorf("kube: delete pod %s: %w", name, err)
	}
	return nil
}

// PatchStatefulSet applies a strategic-merge patch to a stateful set — the write behind
// `POST /sessions/{id}/rollout` (the restartedAt annotation) and `POST /sessions/{id}/scale`
// (replicas 0↔1, api.md §4.3's hibernate).
//
// Strategic-merge rather than JSON-merge: a StatefulSet has merge-key semantics on
// spec.template.spec.containers, and a plain merge patch of a partial pod template replaces the array
// instead of merging into it, which silently drops env volumes and image pull secrets.
func (c *Client) PatchStatefulSet(ctx context.Context, name string, patch []byte) (*appsv1.StatefulSet, error) {
	return c.patchStatefulSet(ctx, name, types.StrategicMergePatchType, patch)
}

func (c *Client) patchStatefulSet(ctx context.Context, name string, pt types.PatchType, patch []byte) (*appsv1.StatefulSet, error) {
	ns := c.writeNamespace(func() (metav1.Object, error) { return c.GetStatefulSet(name) })
	out, err := c.clientset.AppsV1().StatefulSets(ns).
		Patch(ctx, name, pt, patch, metav1.PatchOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("kube: patch statefulset %s: %w", name, ErrNotFound)
		}
		return nil, fmt.Errorf("kube: patch statefulset %s: %w", name, err)
	}
	return out, nil
}

// ScaleStatefulSet is api.md §4.3's hibernate/wake: `replicas` 0 or 1. The PVC detaches and survives,
// which is why the endpoint takes a number and not a full spec.
func (c *Client) ScaleStatefulSet(ctx context.Context, name string, replicas int32) (*appsv1.StatefulSet, error) {
	patch, err := StatefulSetReplicasPatch(replicas)
	if err != nil {
		return nil, err
	}
	return c.PatchStatefulSet(ctx, name, patch)
}

// RolloutStatefulSet is api.md §4.2's `POST /sessions/{id}/rollout`: patch the
// `kubectl.kubernetes.io/restartedAt` annotation, which triggers the StatefulSet's own rolling
// restart. The annotation's value is the timestamp, so two rollouts in the same second are the same
// patch and the caller passes the clock rather than having one hidden here.
func (c *Client) RolloutStatefulSet(ctx context.Context, name string, at time.Time) (*appsv1.StatefulSet, error) {
	patch, err := RestartAnnotationPatch(at)
	if err != nil {
		return nil, err
	}
	return c.PatchStatefulSet(ctx, name, patch)
}

// StatefulSetReplicasPatch renders the scale patch: {"spec":{"replicas":N}}.
func StatefulSetReplicasPatch(replicas int32) ([]byte, error) {
	return json.Marshal(map[string]any{
		"spec": map[string]any{"replicas": replicas},
	})
}

// RestartAnnotationPatch renders the rollout patch: the annotation kubectl itself writes, so the
// audit trail and `kubectl get sts -o yaml` agree about who restarted the workload.
func RestartAnnotationPatch(at time.Time) ([]byte, error) {
	return json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				"kubectl.kubernetes.io/restartedAt": at.UTC().Format(time.RFC3339),
			},
		},
	})
}

// PatchConfigMap applies a JSON merge patch to a config map — api.md §5's config writes
// (`PUT /api/v1/config/env/{key}`, `PUT /api/v1/config/files/{name}`).
//
// Merge patch, not strategic: ConfigMap has no merge-key lists, so a merge patch is both cheaper and
// exactly the semantics wanted — `data` keys not named in the patch are left alone.
func (c *Client) PatchConfigMap(ctx context.Context, name string, patch []byte) (*corev1.ConfigMap, error) {
	ns := c.writeNamespace(func() (metav1.Object, error) { return c.GetConfigMap(name) })
	out, err := c.clientset.CoreV1().ConfigMaps(ns).
		Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("kube: patch configmap %s: %w", name, ErrNotFound)
		}
		return nil, fmt.Errorf("kube: patch configmap %s: %w", name, err)
	}
	return out, nil
}

// PatchSecret applies a JSON merge patch to a secret — api.md §7's `PUT /sessions/{id}/keys/authorized`
// and `POST /sessions/{id}/keys/host:regenerate`.
func (c *Client) PatchSecret(ctx context.Context, name string, patch []byte) (*corev1.Secret, error) {
	ns := c.writeNamespace(func() (metav1.Object, error) { return c.GetSecret(ctx, name) })
	out, err := c.clientset.CoreV1().Secrets(ns).
		Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("kube: patch secret %s: %w", name, ErrNotFound)
		}
		return nil, fmt.Errorf("kube: patch secret %s: %w", name, err)
	}
	return out, nil
}

// ConfigMapDataPatch renders a write to a config map's data as a merge patch of just the keys being
// changed, which is what keeps api.md §5's history diff ("only the changed key appears") small.
func ConfigMapDataPatch(data map[string]string) ([]byte, error) {
	return json.Marshal(map[string]any{"data": data})
}

// SecretStringDataPatch renders a secret write through stringData so the caller passes plain strings
// and the server stores the base64 form; a patch built here never round-trips a value the handler
// should not have had in the first place (api.md §12.3).
func SecretStringDataPatch(data map[string]string) ([]byte, error) {
	return json.Marshal(map[string]any{"stringData": data})
}

// PodLogsRequest is the parameter set of api.md §4.9's `GET /sessions/{id}/logs` and the frame
// contract of §13's `/ws/logs` — one type serves both because the query parameters are the same.
type PodLogsRequest struct {
	// Pod is the session id; Container is optional and resolves to the pod's first container.
	Pod       string
	Container string
	// Tail is the number of trailing lines; 0 means the server default (1 for the API, which is
	// almost never what a UI wants, so handlers set it explicitly).
	Tail int64
	// Since limits the window to the last N; zero means no limit. Mutually exclusive with SinceTime
	// in the API server, and the handler picks one.
	Since    time.Duration
	Previous bool
	// Follow turns the response into a stream: the REST shape reads until Tail lines and closes, the
	// WS shape copies until the client disconnects.
	Follow     bool
	Timestamps bool
	LimitBytes int64
}

// PodLogs opens the pods/log subresource and returns the byte stream. The caller closes it: for
// `GET …/logs` that is after the copy to the response, for `/ws/logs` it is when the socket closes.
//
// The returned ReadCloser also maintains cmxweb_log_streams (observability.md §1.2, "In-flight
// pods/log followers") — it decrements on Close, which is the only moment the count is truthful; a
// gauge decremented when this function returned would report zero for every open stream.
func (c *Client) PodLogs(ctx context.Context, req PodLogsRequest) (io.ReadCloser, error) {
	container, err := c.containerFor(req.Pod, req.Container)
	if err != nil {
		return nil, err
	}
	opts := corev1.PodLogOptions{
		Container:    container,
		Previous:     req.Previous,
		Follow:       req.Follow,
		Timestamps:   req.Timestamps,
		SinceSeconds: seconds(req.Since),
	}
	if req.Tail > 0 {
		tail := req.Tail
		opts.TailLines = &tail
	}
	if req.LimitBytes > 0 {
		limit := req.LimitBytes
		opts.LimitBytes = &limit
	}
	ns := c.writeNamespace(func() (metav1.Object, error) { return c.GetPod(req.Pod) })
	stream, err := c.clientset.CoreV1().Pods(ns).GetLogs(req.Pod, &opts).Stream(ctx)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("kube: logs for pod %s: %w", req.Pod, ErrNotFound)
		}
		return nil, fmt.Errorf("kube: logs for pod %s: %w", req.Pod, err)
	}
	metrics.LogStreams.WithLabelValues(req.Pod, container).Inc()
	return &logStream{ReadCloser: stream, session: req.Pod, container: container}, nil
}

// logStream closes a pods/log stream and retires its cmxweb_log_streams series at the same time.
type logStream struct {
	io.ReadCloser
	session   string
	container string
}

func (s *logStream) Close() error {
	err := s.ReadCloser.Close()
	metrics.LogStreams.Delete(map[string]string{"session": s.session, "container": s.container})
	return err
}

// ExecRequest is api.md §4.12's terminal contract, the body of the `/ws/exec` upgrade.
type ExecRequest struct {
	// Pod is the session id; Container is optional and resolves to the pod's first container.
	Pod       string
	Container string
	// Command is the argv. Empty means the pod's entrypoint shell, which is what a browser terminal
	// asks for; api.md §4.12 fixes the shell so a session cannot be opened into a random binary.
	Command []string
	// Actor is the authenticated username, required by cmxweb_exec_sessions{actor} and the audit
	// record — the two places observability.md §6.1 wants the human named, not the socket.
	Actor string
	// TTY merges the container's output into one stream. Exec honours the flag as given; ExecStream
	// always sets it, because that merge is what api.md §13.3 requires of a browser terminal.
	TTY   bool
	Stdin io.Reader
	// Stdout and Stderr are where the container's output goes. With TTY set the API server sends one
	// merged stream and Stderr must stay nil; without it the two are separate, and a caller that
	// wants them in one place (internal/api/ws.go's /ws/logs demultiplexer is the other one) merges
	// them itself.
	Stdout io.Writer
	Stderr io.Writer
}

// executorFactory builds the transport for one exec: the seam between the URL write.go builds and
// the SPDY stream client-go opens at it.
//
// It is a field on Client rather than a direct call because the fake clientset has no server behind
// it. Without a seam the streaming half of this file — the pump, the metrics, the exit-code
// extraction — is untestable, and it is exactly the half /ws/exec is built on.
type executorFactory func(cfg *rest.Config, method string, u *url.URL) (remotecommand.Executor, error)

// defaultExecutorFactory is the real dial: client-go's SPDY executor, the call Exec made inline
// before the seam existed.
var defaultExecutorFactory executorFactory = remotecommand.NewSPDYExecutor

// execTarget is a resolved exec: the pod and container an ExecRequest named — the container filled
// in from the cache when the request left it empty — and the options the pods/exec URL encodes.
//
// Resolving before dialing is what lets Exec and ExecStream share one path: the two differ only in
// which streams they attach (Exec takes the caller's, ExecStream hands back a pipe pair), and the
// options are the only thing the dial depends on.
type execTarget struct {
	pod       string
	namespace string
	container string
	actor     string
	opts      corev1.PodExecOptions
}

// resolveExec fills in the container and renders the options, without touching the transport.
func (c *Client) resolveExec(req ExecRequest) (execTarget, error) {
	if c.restCfg == nil {
		return execTarget{}, fmt.Errorf("kube: exec in pod %s: no rest config (the client was built from a clientset without one)", req.Pod)
	}
	container, err := c.containerFor(req.Pod, req.Container)
	if err != nil {
		return execTarget{}, err
	}
	return execTarget{
		pod:       req.Pod,
		namespace: c.writeNamespace(func() (metav1.Object, error) { return c.GetPod(req.Pod) }),
		container: container,
		actor:     req.Actor,
		opts: corev1.PodExecOptions{
			Container: container,
			Command:   req.Command,
			Stdin:     req.Stdin != nil,
			Stdout:    req.Stdout != nil,
			Stderr:    req.Stderr != nil,
			TTY:       req.TTY,
		},
	}, nil
}

// dial opens the SPDY stream for a resolved target.
//
// The typed client's request builder is what produces the URL: hand-building the path would
// duplicate the API server's routing (and miss the subresource), while the builder also carries
// the exec protocol version in the query string via the parameter codec.
func (c *Client) dial(t execTarget) (remotecommand.Executor, error) {
	builder, err := c.execURLBuilder()
	if err != nil {
		return nil, err
	}
	execURL := builder.Get().
		Namespace(t.namespace).
		Resource("pods").
		Name(t.pod).
		SubResource("exec").
		VersionedParams(&t.opts, scheme.ParameterCodec).
		URL()
	executor, err := c.newExecutor(c.restCfg, http.MethodPost, execURL)
	if err != nil {
		return nil, fmt.Errorf("kube: exec executor for pod %s: %w", t.pod, err)
	}
	return executor, nil
}

// execURLBuilder is the request builder dial renders an exec URL with: the clientset's own, or one
// built from the rest config when the clientset carries none.
//
// A clientset can be typed without carrying a RESTClient — kubernetes/fake's CoreV1() returns a nil
// *rest.RESTClient — and calling Get() on that nil panics inside client-go instead of returning an
// error, so the emptiness check has to look through the interface (restClientIsNil). That is not
// hypothetical: NewWithExecutor exists to build a Client over a fake clientset, and every exec through
// one panicked until this fallback existed. The fallback builds the same core-v1 client from the rest
// config, which renders the same URL the real clientset's builder would.
func (c *Client) execURLBuilder() (rest.Interface, error) {
	rc := c.clientset.CoreV1().RESTClient()
	if !restClientIsNil(rc) {
		return rc, nil
	}
	if c.restCfg == nil {
		return nil, fmt.Errorf("kube: no rest config to build an exec url from")
	}
	cs, err := kubernetes.NewForConfig(c.restCfg)
	if err != nil {
		return nil, fmt.Errorf("kube: exec url builder from the rest config: %w", err)
	}
	return cs.CoreV1().RESTClient(), nil
}

// restClientIsNil reports whether a rest.Interface carries no client: an untyped nil, or the nil
// *rest.RESTClient a fake group client returns. An interface holding a nil pointer is not == nil, which
// is why the check needs the type assertion rather than a compare.
func restClientIsNil(rc rest.Interface) bool {
	if rc == nil {
		return true
	}
	ptr, ok := rc.(*rest.RESTClient)
	return ok && ptr == nil
}

// streamExec runs the pump and records the two exec metrics around it, then wraps the stream error in
// the package's error shape.
func (c *Client) streamExec(ctx context.Context, t execTarget, executor remotecommand.Executor, opts remotecommand.StreamOptions) error {
	metrics.ExecSessions.WithLabelValues(t.pod, t.actor).Inc()
	start := time.Now()
	streamErr := executor.StreamWithContext(ctx, opts)
	result := "ok"
	if streamErr != nil {
		result = "error"
	}
	metrics.ExecDurationSeconds.WithLabelValues(t.pod, t.actor, result).
		Observe(time.Since(start).Seconds())
	metrics.ExecSessions.Delete(map[string]string{"session": t.pod, "actor": t.actor})
	if streamErr != nil {
		if apierrors.IsNotFound(streamErr) {
			return fmt.Errorf("kube: exec in pod %s: %w", t.pod, ErrNotFound)
		}
		return fmt.Errorf("kube: exec in pod %s: %w", t.pod, streamErr)
	}
	return nil
}

// Exec runs a command in a container through the pods/exec subresource and blocks until it ends or
// ctx is cancelled. The caller owns the streams handed in: closing the WebSocket is what ends a
// browser terminal, and that close is how the caller cancels this.
//
// For a session the handler has to keep talking while the command runs, use ExecStream: Exec's
// blocking shape is the right one for a one-shot command and the wrong one for a terminal.
func (c *Client) Exec(ctx context.Context, req ExecRequest) error {
	target, err := c.resolveExec(req)
	if err != nil {
		return err
	}
	executor, err := c.dial(target)
	if err != nil {
		return err
	}
	return c.streamExec(ctx, target, executor, remotecommand.StreamOptions{
		Stdin:  req.Stdin,
		Stdout: req.Stdout,
		Stderr: req.Stderr,
		Tty:    req.TTY,
	})
}

// ErrExecClosed is what an ExecStream reports for an operation after the session ended: writing
// stdin into a terminal the user already closed, or resizing one that has exited.
var ErrExecClosed = errors.New("kube: exec stream is closed")

// ExecStream is a live pods/exec session: the two ends of the pipe a browser terminal talks
// through, the resize queue the executor reads, and the handle on which the caller waits for the
// command's exit status.
//
// It exists because /ws/exec cannot be served by Exec alone. The handler needs to feed stdin as the
// user types, read stdout as the bytes arrive, push resizes, and learn the exit code when the shell
// ends — all while the request that opened the socket is still being served. Exec blocks and
// discards the streams, so the endpoint either had to stop using it or stop being a terminal.
type ExecStream struct {
	// Pod, Container and Actor name the session for the audit row and the exec metrics — the two
	// places observability.md §6.1 wants the pod and the human named.
	Pod       string
	Container string
	Actor     string

	// Stdin is where the caller writes the user's keystrokes; closing it ends the command's input.
	Stdin io.WriteCloser
	// Stdout carries the terminal's bytes and reports io.EOF once the command ends. With tty=true
	// there is one merged stream, which is why there is no Stderr here at all.
	Stdout io.ReadCloser

	resizes *resizeQueue
	done    chan struct{}
	cancel  context.CancelFunc

	mu     sync.Mutex
	err    error
	closed bool
}

// ExecStream opens the session and starts pumping in a goroutine, returning immediately.
//
// The request's TTY is forced on: api.md §13.3 names tty=true the load-bearing parameter, because
// without it Kubernetes multiplexes four streams where xterm expects one byte stream, and a
// non-tty exec also requires a stderr stream the API server refuses when tty is set.
func (c *Client) ExecStream(ctx context.Context, req ExecRequest) (*ExecStream, error) {
	stdinRead, stdinWrite := io.Pipe()
	stdoutRead, stdoutWrite := io.Pipe()

	req.Stdin = stdinRead
	req.Stdout = stdoutWrite
	req.Stderr = nil // pods/exec rejects stderr together with tty.
	req.TTY = true

	target, err := c.resolveExec(req)
	if err != nil {
		_ = stdinWrite.Close()
		_ = stdoutRead.Close()
		return nil, err
	}
	executor, err := c.dial(target)
	if err != nil {
		_ = stdinWrite.Close()
		_ = stdoutRead.Close()
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	stream := &ExecStream{
		Pod:       target.pod,
		Container: target.container,
		Actor:     target.actor,
		Stdin:     stdinWrite,
		Stdout:    stdoutRead,
		resizes:   newResizeQueue(),
		done:      make(chan struct{}),
		cancel:    cancel,
	}
	// The queue is built before the goroutine starts, so a resize the SPA sends the moment the
	// socket opens is held and delivered on attach — §13.3's "resizes queue until attach".
	go func() {
		defer close(stream.done)
		err := c.streamExec(ctx, target, executor, remotecommand.StreamOptions{
			Stdin:             stdinRead,
			Stdout:            stdoutWrite,
			Tty:               true,
			TerminalSizeQueue: stream.resizes,
		})
		stream.finish(err)
	}()
	return stream, nil
}

// finish records the command's error and then closes the pipes, in that order: a pump reading Stdout
// must be able to call Wait the moment it sees EOF and get the real error, not the zero value.
func (s *ExecStream) finish(err error) {
	s.mu.Lock()
	s.err = err
	s.closed = true
	s.mu.Unlock()
	_ = s.Stdout.Close()
	_ = s.Stdin.Close()
	s.resizes.close()
}

// Wait blocks until the command ends and returns the error the stream ended with — nil for a clean
// exit, and through ExecExitCode for the exit status of a command that ran and failed.
func (s *ExecStream) Wait() error {
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Close ends the session: it cancels the context, which closes the transport, and waits for the
// pump, returning the command's error — the same value Wait returns.
func (s *ExecStream) Close() error {
	s.mu.Lock()
	alreadyClosed := s.closed
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	if alreadyClosed {
		return s.Wait()
	}
	_ = s.Stdin.Close()
	return s.Wait()
}

// Resize queues a terminal size change, which the executor forwards to the API server. A size sent
// while the session is closed reports ErrExecClosed.
func (s *ExecStream) Resize(cols, rows uint16) error {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return fmt.Errorf("kube: resize exec in pod %s: %w", s.Pod, ErrExecClosed)
	}
	return s.resizes.push(remotecommand.TerminalSize{Width: cols, Height: rows})
}

// resizeQueue is the one-slot, coalescing TerminalSizeQueue StreamOptions wants.
//
// One slot is the correct shape: a terminal has exactly one current size, and a queue that kept
// every resize would replay sizes the user has already moved past. A resize that arrives while one
// is pending replaces it — the API server only ever cares about the newest.
type resizeQueue struct {
	mu     sync.Mutex
	size   *remotecommand.TerminalSize
	signal chan struct{} // buffered, capacity 1: wakes Next without letting a push block
	closed bool
}

func newResizeQueue() *resizeQueue {
	return &resizeQueue{signal: make(chan struct{}, 1)}
}

// push records size as the newest size and wakes a waiting Next.
func (q *resizeQueue) push(size remotecommand.TerminalSize) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return ErrExecClosed
	}
	q.size = &size
	select {
	case q.signal <- struct{}{}:
	default: // a wake-up is already pending; the slot holds the newest size either way.
	}
	return nil
}

// Next blocks until a size is queued and returns it, or nil once the queue is closed — client-go
// reads a nil size as "the client stopped sending sizes".
func (q *resizeQueue) Next() *remotecommand.TerminalSize {
	for {
		q.mu.Lock()
		if q.size != nil {
			size := *q.size
			q.size = nil
			q.mu.Unlock()
			return &size
		}
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return nil
		}
		if _, ok := <-q.signal; !ok {
			return nil
		}
	}
}

// close marks the queue done and closes the signal channel, so a blocked Next returns nil and a later
// push fails instead of sending on a closed channel.
func (q *resizeQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	close(q.signal)
}

// ExecExitCode pulls a command's exit status out of a pods/exec error.
//
// client-go has no typed error for it: the API server answers the error stream with a v1.Status
// whose message is "command terminated with exit code N", and remotecommand surfaces that as a
// plain fmt.Errorf. The /ws/exec `exit` frame carries the code (dto.WsExecFrame), so the handler
// needs the number and not just "it failed" — and this is the only place it is recoverable, which
// is why the parse lives here rather than in a websocket file.
func ExecExitCode(err error) (int64, bool) {
	if err == nil {
		return 0, true
	}
	const marker = "command terminated with exit code "
	msg := err.Error()
	i := strings.Index(msg, marker)
	if i < 0 {
		return 0, false
	}
	digits := msg[i+len(marker):]
	end := 0
	for end < len(digits) && digits[end] >= '0' && digits[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	code, parseErr := strconv.ParseInt(digits[:end], 10, 64)
	if parseErr != nil {
		return 0, false
	}
	return code, true
}

// containerFor resolves an empty container name to the pod's first container, from the cache.
//
// The resolution is a cache read on purpose: the handler already has the pod, the API server would
// answer the same question from the same object, and api.md §4.5's container list is the source the
// UI picked from in the first place.
func (c *Client) containerFor(pod, container string) (string, error) {
	if container != "" {
		return container, nil
	}
	if !c.HasSynced() {
		return "", fmt.Errorf("kube: no container named and the cache has not synced: %w", ErrNotFound)
	}
	obj, err := c.GetPod(pod)
	if err != nil {
		return "", err
	}
	if len(obj.Spec.Containers) == 0 {
		return "", fmt.Errorf("kube: pod %s has no containers", pod)
	}
	return obj.Spec.Containers[0].Name, nil
}

// seconds converts a duration to the *int64 seconds the log options want, or nil for "no limit".
func seconds(d time.Duration) *int64 {
	if d <= 0 {
		return nil
	}
	secs := int64(d.Seconds())
	return &secs
}
