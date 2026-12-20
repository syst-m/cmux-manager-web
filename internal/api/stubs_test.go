package api

// stubs_test.go — the routes that declare themselves and nothing else yet, plus the projection
// helpers and query surface around them. WP16 owns internal/api/*_test.go, and the repo's coverage
// gate (make cover, 70%) was failing before WP16 landed — internal/api was the gap: its 501 family,
// the session projections and the two Prometheus-proxy routes had never been hit by a test. This
// file pins what those routes owe today so M3's body-filling breaks something visible when it lands:
//
//   - every stub answers 501 with the §1.3 envelope and the not_implemented code;
//   - /readyz is the one probe whose 503 path is load-bearing (unsynced informers);
//   - the detail projection's every branch — the image tag/digest pair, the persistence survivors,
//     the secret fingerprint, the volume claims and the runtime discriminator;
//   - the list's filter and sort parameters, including the ignored-key rule §4.1's parser has;
//   - the config surface against a cache that actually holds the ConfigMaps;
//   - the query proxy's three error shapes (422 allowlist, degraded 200, plain fail) through the
//     collector's Transport seam.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/collector"
	"github.com/syst-m/cmux-manager-web/internal/kube"
)

// TestNotImplementedStubs walks the declared-but-unbuilt family. The fixture is deliberately the
// lean one (router_test.go's newTestRouter: token auth + kube, no Store, no Issuer, no Local, no
// Collector, no OIDC) so each row's 501 comes from the stub itself and not from a missing
// dependency — the same dependency set that makes the implemented routes answer.
func TestNotImplementedStubs(t *testing.T) {
	router, token := newTestRouter(t)

	stubs := []struct{ method, path string }{
		// sessions.go — the fifteen routes api.md §4.3-§6.2 declares and M3 fills.
		{"GET", "/api/v1/sessions/sess-x/events"},
		{"GET", "/api/v1/sessions/sess-x/containers"},
		{"GET", "/api/v1/sessions/sess-x/stats"},
		{"GET", "/api/v1/sessions/sess-x/metrics"},
		{"GET", "/api/v1/sessions/sess-x/connect"},
		{"GET", "/api/v1/sessions/sess-x/drift"},
		{"GET", "/api/v1/sessions/sess-x/config"},
		{"GET", "/api/v1/sessions/sess-x/logs"},
		{"POST", "/api/v1/sessions/sess-x/restart"},
		{"POST", "/api/v1/sessions/sess-x/rollout"},
		{"POST", "/api/v1/sessions/sess-x/scale"},
		{"GET", "/api/v1/sessions/sess-x/keys"},
		{"PUT", "/api/v1/sessions/sess-x/keys/authorized"},
		{"POST", "/api/v1/sessions/sess-x/keys/host:regenerate"},
		{"POST", "/api/v1/sessions/sess-x/secrets/api:reveal"},
		// users.go — the one mutation v1 cannot do in place (§9.2). The user list is *not* here:
		// auth.New always builds a LocalUsers, so GET /api/v1/users answers 200 even on this lean
		// fixture (asserted in TestConfigSurface).
		{"PUT", "/api/v1/users/tester/role"},
		// query.go — an unwired proxy is §11.3's "broken proxy" … 501 until M3 wires one. The
		// login routes are absent from this table for the mirror reason: they are implemented
		// (login.go says so at the top), so GET /login 302s off an unconfigured issuer and
		// POST /api/v1/login/local rejects credentials — TestConfigSurface pins the latter.
		{"GET", "/api/v1/query?query=up"},
		{"GET", "/api/v1/query_range?query=up&start=2026-01-01T00:00:00Z&end=2026-01-02T00:00:00Z"},
		// ws.go — WP29 replaced the three notImplemented bodies with the §13 protocols, so the rows
		// that pinned their 501s are gone; ws_test.go now pins what the routes answer instead.
		// config.go — the two writes are 501 in every dependency configuration (unconditional
		// stub); the four reads depend on the store and are asserted in TestConfigSurface.
		{"PUT", "/api/v1/config/env/TZ"},
		{"PUT", "/api/v1/config/files/claude-settings.json"},
	}

	for _, s := range stubs {
		rec := doRequest(router, s.method, s.path, token)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s = %d, want 501: %s", s.method, s.path, rec.Code, truncate(rec.Body.String()))
			continue
		}
		if !strings.Contains(rec.Body.String(), "not_implemented") {
			t.Errorf("%s %s answered 501 without the not_implemented code: %s", s.method, s.path, truncate(rec.Body.String()))
		}
	}
}

// TestReadyzReportsUnsyncedInformers is the one probe branch the open-routes test cannot reach:
// a kube client built but never started. /readyz must 503 with the per-informer breakdown rather
// than a bare status — the operator reads which informer is behind from the details.
func TestReadyzReportsUnsyncedInformers(t *testing.T) {
	client, err := kube.NewWithClientset(kube.Config{Namespace: kube.DefaultNamespace}, fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("kube.NewWithClientset: %v", err)
	}
	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{ID: "tok_test", Owner: "tester", Role: auth.RoleAdmin, CreatedAt: now()}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	a, err := auth.New(auth.Config{Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	router, err := NewRouter(Deps{Auth: a, Kube: client})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// No bearer: /readyz is the open group, and a Bearer header under ModeOff is itself a 401 —
	// the gate rejects the credential before it ever reaches the handler.
	rec := doRequest(router, http.MethodGet, "/readyz", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /readyz (never-started kube) = %d, want 503", rec.Code)
	}
	var body struct {
		Error struct {
			Code    string         `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode readyz body: %v", err)
	}
	if body.Error.Code != "not_ready" {
		t.Errorf("code = %q, want not_ready", body.Error.Code)
	}
	if len(body.Error.Details) == 0 {
		t.Error("503 carried no per-informer breakdown — the operator cannot tell which cache is behind")
	}
}

// stubPod builds one pod for the projection tests. The zero value of every knob keeps the cases
// readable: what a test sets is what the projection must read.
func stubPod(name, image string, mutate func(*corev1.Pod)) *corev1.Pod {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: kube.DefaultNamespace},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: name, Image: image}},
		},
	}
	if mutate != nil {
		mutate(pod)
	}
	return pod
}

// TestDetailProjectionExercisesEveryBranch drives GET /api/v1/sessions/{id} over a pod built to
// exercise the full dto.SessionDetail surface, then the three discriminator shapes podRuntime reads:
// image cmux, image orca, and no image at all (label fallback, then the empty runtime).
func TestDetailProjectionExercisesEveryBranch(t *testing.T) {
	started := metav1.Time{Time: time.Now().UTC().Add(-time.Hour)}
	rich := stubPod("sess-rich", "registry.local/cmux:1.4.0@sha256:ab12cd34", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "cmux-dev"}
		p.Spec.Volumes = []corev1.Volume{
			{Name: "home", VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "home-pvc"}}},
			{Name: "auth", VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: "cmux-auth"}}},
			{Name: "files", VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "ade-agent-files"}}},
			},
		}
		p.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{
			{Name: "home", MountPath: "/home/dev"},
			{Name: "auth", MountPath: "/home/dev/.ssh"},
			{Name: "files", MountPath: "/etc/ade"},
		}
		p.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{
			{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "ade-env"}}},
			{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "cmux-auth"}}},
		}
		p.Spec.Containers[0].Resources = corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("1Gi")},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("2"),
				corev1.ResourceMemory: resource.MustParse("4Gi")},
		}
		p.OwnerReferences = []metav1.OwnerReference{{
			APIVersion: "apps/v1", Kind: "StatefulSet", Name: "sess-rich", UID: "owner-uid",
		}}
		p.Status.PodIP = "10.0.0.7"
		p.Status.Phase = corev1.PodRunning
		p.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name:         "sess-rich",
			Ready:        true,
			RestartCount: 3,
			State:        corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}},
		}}
		p.Status.Conditions = []corev1.PodCondition{{
			Type: corev1.PodReady, Status: corev1.ConditionTrue, Reason: "minimumReplicas",
		}}
	})

	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cmux-auth", Namespace: kube.DefaultNamespace},
		Data: map[string][]byte{"id_ed25519": []byte("k1\n"), "known_hosts": []byte("k2\n")}}
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "home-pvc", Namespace: kube.DefaultNamespace},
		Spec: corev1.PersistentVolumeClaimSpec{
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceStorage: resource.MustParse("20Gi")}}},
	}

	// The three discriminator shapes, each a separate pod.
	orca := stubPod("sess-orca", "orca-agent:3.1", nil)
	bare := stubPod("sess-bare", "", func(p *corev1.Pod) {
		p.Labels = map[string]string{"app.kubernetes.io/name": "devbox"} // no runtime word: ""
	})

	router, token := newWiringRouter(t, rich, orca, bare, secret, pvc)

	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/sess-rich", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var detail dto.SessionDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.ImageRef.Tag != "1.4.0" || detail.ImageRef.Digest != "sha256:ab12cd34" {
		t.Errorf("imageRef = %+v, want tag 1.4.0 + digest sha256:ab12cd34", detail.ImageRef)
	}
	if detail.PodIP == nil || *detail.PodIP != "10.0.0.7" {
		t.Errorf("podIP = %v, want 10.0.0.7", detail.PodIP)
	}
	if !detail.Ready || detail.Restarts != 3 {
		t.Errorf("ready=%v restarts=%d, want true/3", detail.Ready, detail.Restarts)
	}
	if detail.Runtime != "cmux" {
		t.Errorf("runtime = %q, want cmux", detail.Runtime)
	}
	if len(detail.Conditions) != 1 || detail.Conditions[0].Type != "Ready" {
		t.Errorf("conditions = %+v, want exactly one Ready", detail.Conditions)
	}
	if len(detail.OwnerRefs) != 1 || detail.OwnerRefs[0].Kind != "StatefulSet" {
		t.Errorf("ownerRefs = %+v, want one StatefulSet", detail.OwnerRefs)
	}
	if len(detail.Persistence.Survives) != 1 || detail.Persistence.Survives[0] != "/home/dev" {
		t.Errorf("persistence.survives = %v, want [/home/dev] — the PVC claim's mount is the survivor", detail.Persistence.Survives)
	}
	// The volume triples: the PVC's size from the cache, the secret and configmap mount paths.
	if got := volumeClaimOf(detail, "home"); got == nil || got.Claim == nil || *got.Claim != "home-pvc" || got.Size != "20Gi" {
		t.Errorf("home volume = %+v, want claim home-pvc sized 20Gi", got)
	}
	if got := volumeClaimOf(detail, "auth"); got == nil || got.MountPath == nil || *got.MountPath != "/home/dev/.ssh" {
		t.Errorf("auth volume mountPath = %+v, want /home/dev/.ssh", got)
	}
	if len(detail.SecretRefs) == 0 {
		t.Fatal("secretRefs empty — the Secret volume and the envFrom SecretRef should both project")
	}
	for _, ref := range detail.SecretRefs {
		if ref.Name != "cmux-auth" {
			continue
		}
		if ref.Fingerprint == "" || ref.ByteLength == nil || *ref.ByteLength == 0 {
			t.Errorf("cmux-auth ref = %+v, want a fingerprint and an exact byte length", ref)
		}
	}
	if !containsString(detail.ConfigMapRefs, "ade-env") || !containsString(detail.ConfigMapRefs, "ade-agent-files") {
		t.Errorf("configMapRefs = %v, want both the envFrom and the volume configmaps", detail.ConfigMapRefs)
	}
	if detail.Resources.Requests.CPU != "500m" || detail.Resources.Limits.Memory != "4Gi" {
		t.Errorf("resources = %+v, want the first container's requests/limits pair", detail.Resources)
	}

	// The orca discriminator: no ssh endpoint, the in-cluster ws URL instead.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/sess-orca", token)
	var orcaDetail dto.SessionDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &orcaDetail)
	if orcaDetail.Runtime != "orca" {
		t.Errorf("orca pod runtime = %q, want orca", orcaDetail.Runtime)
	}
	if orcaDetail.Connect.SSH != nil || orcaDetail.Connect.WS == nil {
		t.Errorf("orca connect = %+v, want ws and no ssh", orcaDetail.Connect)
	}

	// No image, no runtime label: the empty runtime, and connect carries neither endpoint.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/sess-bare", token)
	var bareDetail dto.SessionDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &bareDetail)
	if bareDetail.Runtime != "" {
		t.Errorf("bare pod runtime = %q, want \"\"", bareDetail.Runtime)
	}
	if bareDetail.Connect.SSH != nil || bareDetail.Connect.WS != nil {
		t.Errorf("bare connect = %+v, want neither endpoint", bareDetail.Connect)
	}

	// The 404 branch of the same route.
	rec = doRequest(router, http.MethodGet, "/api/v1/sessions/nowhere", token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET /api/v1/sessions/nowhere = %d, want 404", rec.Code)
	}
}

// TestListFilterAndSort exercises §4.1's filter and sort parameters through the list route: the
// default name order, each sort key ascending and descending, the three filters ANDed, an
// unrecognised filter key ignored rather than rejected, and the limit/cursor cut.
func TestListFilterAndSort(t *testing.T) {
	t1 := metav1.Time{Time: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)}
	t2 := metav1.Time{Time: time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)}
	t3 := metav1.Time{Time: time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)}
	running := func(image string, restarts int32, started metav1.Time) func(*corev1.Pod) {
		return func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodRunning
			p.Status.ContainerStatuses = []corev1.ContainerStatus{{
				Name: p.Name, Ready: true, RestartCount: restarts,
				State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: started}},
			}}
		}
	}
	pods := []*corev1.Pod{
		stubPod("sess-a", "cmux:1", running("cmux:1", 1, t1)),
		stubPod("sess-b", "orca:1", func(p *corev1.Pod) { p.Status.Phase = corev1.PodPending }),
		stubPod("sess-c", "cmux:2", running("cmux:2", 3, t2)),
	}
	// t3 is referenced by the pending pod's spec-level startTime …
	pods[1].Status.StartTime = &t3

	objects := make([]runtime.Object, 0, len(pods))
	for _, p := range pods {
		objects = append(objects, p)
	}
	router, token := newRouterFixture(t, objects...)

	ids := func(t *testing.T, query string) []string {
		t.Helper()
		rec := doRequest(router, http.MethodGet, "/api/v1/sessions"+query, token)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/sessions%s = %d, want 200", query, rec.Code)
		}
		var body struct {
			Items      []dto.SessionSummary `json:"items"`
			TotalCount int64                `json:"totalCount"`
			NextCursor *string              `json:"nextCursor"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode list%s: %v", query, err)
		}
		out := make([]string, 0, len(body.Items))
		for _, it := range body.Items {
			out = append(out, it.ID)
		}
		return out
	}

	if got := joinIDs(ids(t, "")); got != "sess-a,sess-b,sess-c" {
		t.Errorf("default order = %s, want name ascending", got)
	}
	// c(3), a(1), b(0) — the pending pod carries no container statuses, so its restarts are 0.
	if got := joinIDs(ids(t, "?sort=-restarts")); got != "sess-c,sess-a,sess-b" {
		t.Errorf("sort=-restarts = %s, want c(3),a(1),b(0)", got)
	}
	if got := joinIDs(ids(t, "?sort=startedAt")); got != "sess-a,sess-c,sess-b" {
		t.Errorf("sort=startedAt = %s, want a(10:00),c(11:00),b(12:00)", got)
	}
	if got := joinIDs(ids(t, "?sort=state")); got != "sess-b,sess-a,sess-c" {
		t.Errorf("sort=state = %s, want pending first, then running by id", got)
	}
	if got := joinIDs(ids(t, "?filter=runtime=cmux")); got != "sess-a,sess-c" {
		t.Errorf("filter=runtime=cmux = %s, want a,c", got)
	}
	if got := joinIDs(ids(t, "?filter=state=pending&filter=drift=false")); got != "sess-b" {
		t.Errorf("ANDed filters = %s, want b", got)
	}
	// The parser's ignore rules: a key it does not know, and a filter with no '=' at all.
	if got := joinIDs(ids(t, "?filter=label=x&filter=noequals")); got != "sess-a,sess-b,sess-c" {
		t.Errorf("unknown filters = %s, want the full list (ignored, not 400)", got)
	}

	// limit cuts the list and hands back a cursor.
	rec := doRequest(router, http.MethodGet, "/api/v1/sessions?limit=1", token)
	var body struct {
		Items      []dto.SessionSummary `json:"items"`
		TotalCount int64                `json:"totalCount"`
		NextCursor *string              `json:"nextCursor"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if len(body.Items) != 1 || body.TotalCount != 3 || body.NextCursor == nil {
		t.Errorf("limit=1 gave %d items, total %d, cursor %v", len(body.Items), body.TotalCount, body.NextCursor)
	}
}

// TestConfigSurface runs the config routes against a cache that actually holds the two ConfigMaps:
// the env read projects the map, the files read attaches §7.2's mount semantics, the history reads
// answer honestly against the (empty) store, and the local login route rejects bad credentials —
// the branch a 501-only fixture never reaches because it needs Local users configured.
func TestConfigSurface(t *testing.T) {
	envCM := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "ade-agent-env", Namespace: kube.DefaultNamespace},
		Data: map[string]string{"TZ": "UTC"}}
	filesCM := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "ade-agent-files", Namespace: kube.DefaultNamespace},
		Data: map[string]string{"mcp.json": "{}"}}

	router, token := newWiringRouter(t, envCM, filesCM)

	rec := doRequest(router, http.MethodGet, "/api/v1/config/env", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/config/env = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var env dto.ConfigEnvResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &env)
	if env.Values["TZ"] != "UTC" || env.ConfigMap != "ade-agent-env" {
		t.Errorf("config/env = %+v, want TZ=UTC on ade-agent-env", env)
	}

	rec = doRequest(router, http.MethodGet, "/api/v1/config/files", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/config/files = %d, want 200", rec.Code)
	}
	var files dto.ConfigFilesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &files)
	if len(files.Files) != 1 || files.Files[0].Name != "mcp.json" || !files.Files[0].Mount.PersistsAcrossReplacement {
		t.Errorf("config/files = %+v, want mcp.json with the subPath-readonly mount semantics", files.Files)
	}

	rec = doRequest(router, http.MethodGet, "/api/v1/config/history", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/config/history = %d, want 200", rec.Code)
	}
	var history dto.ConfigHistoryResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &history)
	if history.TotalCount != 0 || len(history.Revisions) != 0 {
		t.Errorf("config/history = %+v, want the honest empty list until a write happens", history)
	}

	rec = doRequest(router, http.MethodGet, "/api/v1/config/history/rev_nope/diff", token)
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET config/history/rev_nope/diff = %d, want 404", rec.Code)
	}

	// The users read, with Local users configured: the fixture's tester shows up with the token
	// the wiring test's family mints… and here the store is fresh, so the count is zero.
	rec = doRequest(router, http.MethodGet, "/api/v1/users", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/users = %d, want 200", rec.Code)
	}
	var users dto.UserListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &users)
	if users.TotalCount != 1 || len(users.Users) != 1 || users.Users[0].Username != "tester" {
		t.Errorf("users = %+v, want exactly tester", users.Users)
	}

	// Local login with a wrong password: the 401 branch (the fixture's user has hash "*", which no
	// password can satisfy — the handler must answer 401 without ever erroring internally).
	rec = httptest.NewRecorder()
	login := httptest.NewRequest(http.MethodPost, "/api/v1/login/local", strings.NewReader(`{"username":"tester","password":"wrong"}`))
	login.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, login)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("POST /api/v1/login/local (bad password) = %d, want 401: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestLeaseListRoute covers the one lease endpoint the wiring test never visits: the list, which
// projects hash-only. Also the unknown-verb 400 through handleLeaseAction's default branch.
func TestLeaseListRoute(t *testing.T) {
	router, token := newWiringRouter(t)

	rec := doRequest(router, http.MethodGet, "/api/v1/sessions/sess-wp16/leases", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET leases = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var body dto.LeaseListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.TotalCount != 0 || len(body.Items) != 0 {
		t.Errorf("fresh lease list = %+v, want empty", body)
	}

	// An unrecognised verb is a 400 naming the two §8.2 defines.
	rec = doRequest(router, http.MethodPost, "/api/v1/leases/lease_x:bogus", token)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("POST …/lease_x:bogus = %d, want 400: %s", rec.Code, truncate(rec.Body.String()))
	}
	// The 404 branch of writeLeaseError: revoke an id that was never issued.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/leases/never-issued:revoke", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = &httptest.ResponseRecorder{}
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST …/never-issued:revoke = %d, want 404: %s", rec.Code, truncate(rec.Body.String()))
	}
}

// TestOpenAPIRouteServesTheSpecBytesAndDepsExposesNormalisedForm: the contract-1 route ships the
// embedded bytes verbatim under the yaml content type, and Deps() returns the normalised set.
func TestOpenAPIRouteServesTheSpecBytesAndDepsExposesNormalisedForm(t *testing.T) {
	router, token := newTestRouter(t)

	rec := doRequest(router, http.MethodGet, "/api/openapi.yaml", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/openapi.yaml = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/yaml") {
		t.Errorf("Content-Type = %q, want application/yaml", ct)
	}
	if len(rec.Body.Bytes()) == 0 || !strings.Contains(rec.Body.String(), "openapi") {
		t.Error("the spec route served no spec bytes")
	}

	deps := router.Deps()
	if deps.Auth == nil || deps.Kube == nil {
		t.Error("Deps() lost the router's own dependencies")
	}
}

// TestQueryRoutes walks the proxy's three answer shapes through the collector's Transport seam:
// a healthy canned payload (200), a source that answers badly (degraded 200 — §11.3's asymmetry),
// a query outside the allowlist (422), and the 400s of the parameter layer.
func TestQueryRoutes(t *testing.T) {
	healthy := &stubTransport{body: `{"status":"success","data":{"resultType":"matrix","result":[]}}`}
	broken := &stubTransport{body: `boom`, status: http.StatusInternalServerError}

	allow, err := collector.NewAllowlist(collector.NamedQuery{
		Name: "up", Source: collector.SourceApp, Expr: "up", Version: "v1", Description: "test",
	})
	if err != nil {
		t.Fatalf("NewAllowlist: %v", err)
	}
	tokens := auth.NewMemoryTokenStore()
	raw, err := auth.NewToken()
	if err != nil {
		t.Fatalf("auth.NewToken: %v", err)
	}
	if err := tokens.Add(raw, auth.TokenRecord{ID: "tok_test", Owner: "tester", Role: auth.RoleAdmin, CreatedAt: now()}); err != nil {
		t.Fatalf("tokens.Add: %v", err)
	}
	a, err := auth.New(auth.Config{Auth: "token", AuthMetrics: "none", Tokens: tokens, OnAuthError: WriteAuthError})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	k := newTestKube(t)

	col, err := collector.New(collector.Config{Transport: healthy, Allowlist: allow})
	if err != nil {
		t.Fatalf("collector.New (healthy): %v", err)
	}
	r1, err := NewRouter(Deps{Auth: a, Kube: k, Collector: col})
	if err != nil {
		t.Fatalf("NewRouter (healthy): %v", err)
	}
	rec := doRequest(r1, http.MethodGet, "/api/v1/query?query=up", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/query (healthy) = %d, want 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	var q dto.QueryResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &q)
	if q.Status != "success" {
		t.Errorf("query status = %q, want success", q.Status)
	}

	// The same route over a source that answers badly: degraded, not 503 (§11.3).
	badCol, err := collector.New(collector.Config{Transport: broken, Allowlist: allow})
	if err != nil {
		t.Fatalf("collector.New (broken): %v", err)
	}
	r2, err := NewRouter(Deps{Auth: a, Kube: k, Collector: badCol})
	if err != nil {
		t.Fatalf("NewRouter (broken): %v", err)
	}
	rec = doRequest(r2, http.MethodGet, "/api/v1/query?query=up", raw)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/query (broken source) = %d, want a degraded 200: %s", rec.Code, truncate(rec.Body.String()))
	}
	q = dto.QueryResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &q)
	if q.Status != "degraded" || q.Degraded == nil {
		t.Errorf("broken-source response = %+v, want status degraded with a reason", q)
	}

	// Outside the allowlist: 422, the caller's problem.
	rec = doRequest(r2, http.MethodGet, "/api/v1/query?query=rate(node_cpu_seconds_total%5B5m%5D)", raw)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("GET /api/v1/query (not allowlisted) = %d, want 422", rec.Code)
	}

	// The parameter layer: missing query, bad timestamps, missing/reversed window, bad step.
	for _, tc := range []struct {
		router   *Router
		url, why string
	}{
		{r1, "/api/v1/query", "no query"},
		{r1, "/api/v1/query?query=up&time=yesterday", "bad time"},
		{r2, "/api/v1/query_range", "no query (on range)"},
		{r2, "/api/v1/query_range?query=up", "missing start/end"},
		{r2, "/api/v1/query_range?query=up&start=2026-01-02T00:00:00Z&end=2026-01-01T00:00:00Z", "end before start"},
		{r2, "/api/v1/query_range?query=up&start=2026-01-01T00:00:00Z&end=2026-01-02T00:00:00Z&step=abc", "bad step"},
	} {
		rec = doRequest(tc.router, http.MethodGet, tc.url, raw)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s (%s) = %d, want 400", tc.url, tc.why, rec.Code)
		}
	}
}

// stubTransport is the collector's documented RoundTripper seam: every upstream answer is canned.
type stubTransport struct {
	body   string
	status int
}

func (s *stubTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return &http.Response{
		StatusCode: s.status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    httptest.NewRequest(http.MethodGet, "/api/v1/query", nil),
	}, nil
}

// volumeClaimOf finds one projected volume by name.
func volumeClaimOf(d dto.SessionDetail, name string) *dto.SessionVolume {
	for i := range d.Volumes {
		if d.Volumes[i].Name == name {
			return &d.Volumes[i]
		}
	}
	return nil
}

func containsString(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func joinIDs(xs []string) string { return strings.Join(xs, ",") }
