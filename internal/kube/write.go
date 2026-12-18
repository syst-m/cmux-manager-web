package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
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
	err := c.clientset.CoreV1().Pods(c.cfg.Namespace).Delete(ctx, name, opts)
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
	out, err := c.clientset.AppsV1().StatefulSets(c.cfg.Namespace).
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
	out, err := c.clientset.CoreV1().ConfigMaps(c.cfg.Namespace).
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
	out, err := c.clientset.CoreV1().Secrets(c.cfg.Namespace).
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
	stream, err := c.clientset.CoreV1().Pods(c.cfg.Namespace).GetLogs(req.Pod, &opts).Stream(ctx)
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
	TTY   bool
	Stdin io.Reader
	// Stdout and Stderr are where the container's output goes: for the WS endpoint both are the same
	// writer, and the frame demultiplexing happens in internal/api/ws.go.
	Stdout io.Writer
	Stderr io.Writer
}

// Exec runs a command in a container through the pods/exec subresource and blocks until it ends or
// ctx is cancelled. The caller owns the streams handed in: closing the WebSocket is what ends a
// browser terminal, and that close is how the caller cancels this.
func (c *Client) Exec(ctx context.Context, req ExecRequest) error {
	if c.restCfg == nil {
		return fmt.Errorf("kube: exec in pod %s: no rest config (the client was built from a clientset without one)", req.Pod)
	}
	container, err := c.containerFor(req.Pod, req.Container)
	if err != nil {
		return err
	}
	opts := corev1.PodExecOptions{
		Container: container,
		Command:   req.Command,
		Stdin:     req.Stdin != nil,
		Stdout:    req.Stdout != nil,
		Stderr:    req.Stderr != nil,
		TTY:       req.TTY,
	}
	// The typed client's request builder is what produces the URL: hand-building the path would
	// duplicate the API server's routing (and miss the subresource), while the builder also carries
	// the exec protocol version in the query string via the parameter codec.
	execURL := c.clientset.CoreV1().RESTClient().Get().
		Namespace(c.cfg.Namespace).
		Resource("pods").
		Name(req.Pod).
		SubResource("exec").
		VersionedParams(&opts, scheme.ParameterCodec).
		URL()
	executor, err := remotecommand.NewSPDYExecutor(c.restCfg, http.MethodPost, execURL)
	if err != nil {
		return fmt.Errorf("kube: exec executor for pod %s: %w", req.Pod, err)
	}

	metrics.ExecSessions.WithLabelValues(req.Pod, req.Actor).Inc()
	start := time.Now()
	streamErr := executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:  req.Stdin,
		Stdout: req.Stdout,
		Stderr: req.Stderr,
		Tty:    req.TTY,
	})
	result := "ok"
	if streamErr != nil {
		result = "error"
	}
	metrics.ExecDurationSeconds.WithLabelValues(req.Pod, req.Actor, result).
		Observe(time.Since(start).Seconds())
	metrics.ExecSessions.Delete(map[string]string{"session": req.Pod, "actor": req.Actor})
	if streamErr != nil {
		if apierrors.IsNotFound(streamErr) {
			return fmt.Errorf("kube: exec in pod %s: %w", req.Pod, ErrNotFound)
		}
		return fmt.Errorf("kube: exec in pod %s: %w", req.Pod, streamErr)
	}
	return nil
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
