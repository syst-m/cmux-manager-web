package api

// name_spine_test.go — F120's guard: the name resolution F109 taught the read spine reaches every
// path that addresses a machine, not only the reads.
//
// The finding was filed against six `r.deps.Kube.GetPod(name)` sites — the lease issue, the two §13
// socket handlers, the two log helpers behind them, and the terminal register — each of which took
// the bare name while handleSession, the fifteen §4 routes and the create's conflict probe walked
// both spellings. A machine provisioned as `cmux-wp108-1` could be read by either spelling and
// leased, terminalled or websocketed only as `cmux-wp108-1-0`.
//
// One test per family, each dialled or posted at the *set's* name and asserted on the resolved pod.
// The pod fixture is deliberately an ordinary pod named `<set>-0` with no ownerReference: the
// resolution is a naming rule, not a lookup (sessionPod's arm reads `<id>-0` and nothing else, so
// it cannot invent a machine), and a test that seeded an ownerReference would pass against a
// handler that looked the set up instead — a different and more expensive fix than the one shipped.
//
// The last test is the by-id ruling's counterpart: the fallback must not become an oracle. A scoped
// member probing a name they may not see gets the same 404 the bare name would have answered.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/syst-m/cmux-manager-web/internal/api/dto"
	"github.com/syst-m/cmux-manager-web/internal/auth"
	"github.com/syst-m/cmux-manager-web/internal/kube"
	"github.com/syst-m/cmux-manager-web/internal/lease"
)

// nameSpineSet is the machine the wizard provisions and the pod the controller materialises from it.
const (
	nameSpineSet = "cmux-wp108-1"
	nameSpinePod = nameSpineSet + "-0"
)

// TestLeaseIssueResolvesTheSetSpelling is the lease half of F120: POST of the set's name issues
// against the pod the set materialised, and the lease is *stored* under that pod's name. The second
// assertion is the half that stops the fix being half a fix — internal/lease's ListBySession is keyed
// on SessionID, so a row stored under the set's name would be unreachable from the pod spelling every
// read of the machine uses.
func TestLeaseIssueResolvesTheSetSpelling(t *testing.T) {
	router, token := newRouterFixture(t, wsPod(nameSpinePod))

	rec := doRequestJSON(router, http.MethodPost, "/api/v1/sessions/"+nameSpineSet+"/leases",
		`{"ttl": "12h"}`, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST a lease against the set's name = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	if !strings.Contains(rec.Body.String(), `"sessionId":"`+nameSpinePod+`"`) {
		t.Errorf("lease body = %s, want it bound to the pod %q the set materialised", truncate(rec.Body.String()), nameSpinePod)
	}

	// The row is reachable from the pod spelling, which is the spelling the session list hands the UI.
	rec = doRequestJSON(router, http.MethodGet, "/api/v1/sessions/"+nameSpinePod+"/leases", "", token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), nameSpinePod) {
		t.Errorf("GET the lease list by the pod's name = %d %s, want the lease issued above",
			rec.Code, truncate(rec.Body.String()))
	}
}

// TestLeaseListResolvesTheSetSpelling is F125: the lease *list* reads under the same resolved
// identity the issue path stores the row under. F120 stored the row under the pod, so a lease
// issued as `cmux-wp108-1` lives under `cmux-wp108-1-0` — reverting the list to the caller's
// typed string makes this test fail on the set spelling's list: the row is there, stored, and
// unreachable from the name the wizard handed the machine.
func TestLeaseListResolvesTheSetSpelling(t *testing.T) {
	router, token := newRouterFixture(t, wsPod(nameSpinePod))

	rec := doRequestJSON(router, http.MethodPost, "/api/v1/sessions/"+nameSpineSet+"/leases",
		`{"ttl": "12h"}`, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST a lease against the set's name = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}

	// The set's own spelling now finds the row the pod holds. Both directions, because
	// the finding was the two lease routes disagreeing about what a session id names.
	rec = doRequestJSON(router, http.MethodGet, "/api/v1/sessions/"+nameSpineSet+"/leases", "", token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"totalCount":1`) ||
		!strings.Contains(rec.Body.String(), nameSpinePod) {
		t.Errorf("GET the lease list by the set's name = %d %s, want the one lease stored under the pod %q",
			rec.Code, truncate(rec.Body.String()), nameSpinePod)
	}
}

// seedLegacyLease writes a lease row straight into the issuer's repository under the given session
// spelling — the shape a pre-F120 handleLeaseIssue left behind when the caller typed the
// StatefulSet's name (F131). No API path can write it any more, which is exactly why the test needs
// the repository: the row it must find is unreachable by the very fix being tested.
func seedLegacyLease(t *testing.T, repo lease.Repository, sessionID string) lease.Lease {
	t.Helper()
	doc, err := lease.NewWithToken(sessionID, "uid-"+sessionID, "legacy-token-"+sessionID)
	if err != nil {
		t.Fatalf("seed the legacy lease: %v", err)
	}
	if err := repo.Put(context.Background(), doc); err != nil {
		t.Fatalf("put the legacy lease: %v", err)
	}
	return doc
}

// TestLeaseListShowsALegacyRowStoredUnderTheSetSpelling is F131's first direction: a row written
// before F120 stored it under whatever the caller typed — the set's name — and F125's pod-only list
// could not see it, silently. The list now reads under both spellings of the resolved machine, so
// the legacy row answers from either spelling the caller uses. Reverting the dual-spelling read
// (dropping the set's-name list) fails this test on both GETs.
func TestLeaseListShowsALegacyRowStoredUnderTheSetSpelling(t *testing.T) {
	router, token, repo := newRouterFixtureWithLeases(t, wsPod(nameSpinePod))
	legacy := seedLegacyLease(t, repo, nameSpineSet)

	for _, spelling := range []string{nameSpineSet, nameSpinePod} {
		rec := doRequestJSON(router, http.MethodGet, "/api/v1/sessions/"+spelling+"/leases", "", token)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), legacy.ID) {
			t.Errorf("GET the lease list by %q = %d %s, want the legacy row %s the pre-F120 issue stored under the set's name",
				spelling, rec.Code, truncate(rec.Body.String()), legacy.ID)
		}
	}
}

// TestLeaseListStillShowsTheRowIssuedUnderThePodSpelling is F131's second direction: the merge must
// not trade the current rows for the legacy ones. A lease issued through the API today is stored
// under the pod (F120) and still answers from either spelling. Dropping the pod's-name read (the
// list that reads the set's spelling only) fails this test.
func TestLeaseListStillShowsTheRowIssuedUnderThePodSpelling(t *testing.T) {
	router, token, _ := newRouterFixtureWithLeases(t, wsPod(nameSpinePod))

	rec := doRequestJSON(router, http.MethodPost, "/api/v1/sessions/"+nameSpineSet+"/leases",
		`{"ttl": "12h"}`, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST a lease = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	var issued dto.Lease
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode the issue response: %v", err)
	}

	rec = doRequestJSON(router, http.MethodGet, "/api/v1/sessions/"+nameSpinePod+"/leases", "", token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), issued.LeaseID) ||
		!strings.Contains(rec.Body.String(), `"totalCount":1`) {
		t.Errorf("GET the lease list by the pod's name = %d %s, want exactly the issued lease %s",
			rec.Code, truncate(rec.Body.String()), issued.LeaseID)
	}
}

// TestLeaseListWithBothSpellingsShowsBothLeasesOnce is F131's merge rule: a machine carrying a
// legacy row under the set's name *and* a current row under the pod's name shows both — they are
// two different leases (the id is a random per-lease handle and both stores key rows on it alone,
// so one id can never live under two spellings) — and each appears exactly once. Dropping the
// set's-name read fails the count; a merge that listed one spelling twice fails the once-each
// counts.
func TestLeaseListWithBothSpellingsShowsBothLeasesOnce(t *testing.T) {
	router, token, repo := newRouterFixtureWithLeases(t, wsPod(nameSpinePod))
	legacy := seedLegacyLease(t, repo, nameSpineSet)

	rec := doRequestJSON(router, http.MethodPost, "/api/v1/sessions/"+nameSpineSet+"/leases",
		`{"ttl": "12h"}`, token)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST a lease = %d, want 201: %s", rec.Code, truncate(rec.Body.String()))
	}
	var issued dto.Lease
	if err := json.Unmarshal(rec.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode the issue response: %v", err)
	}

	for _, spelling := range []string{nameSpineSet, nameSpinePod} {
		rec = doRequestJSON(router, http.MethodGet, "/api/v1/sessions/"+spelling+"/leases", "", token)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("GET the lease list by %q = %d, want 200: %s", spelling, rec.Code, truncate(body))
		}
		if !strings.Contains(body, `"totalCount":2`) {
			t.Errorf("GET by %q: totalCount missing from %s, want 2 — the legacy row under the set's name and the row under the pod are both leases of this machine",
				spelling, truncate(body))
		}
		for id, want := range map[string]int{legacy.ID: 1, issued.LeaseID: 1} {
			if n := strings.Count(body, id); n != want {
				t.Errorf("GET by %q: lease %s appears %d times in %s, want %d", spelling, id, n, truncate(body), want)
			}
		}
		// Each row says which spelling it is stored under, so a caller never has to guess
		// whether the set-named row is a stale duplicate of the pod-named one.
		if !strings.Contains(body, `"sessionId":"`+nameSpineSet+`"`) || !strings.Contains(body, `"sessionId":"`+nameSpinePod+`"`) {
			t.Errorf("GET by %q: %s, want both rows to carry their stored sessionId", spelling, truncate(body))
		}
	}
}

// TestMergeLeaseSpellingsSortsAcrossTheTwoInputs is F133 item 1: the re-sort inside
// mergeLeaseSpellings was the function's only contribution beyond concatenation, and no handler-
// level test could reach it — seedLegacyLease stamps IssuedAt at seed time and the POST issues
// after, so every scenario above arrives descending and deleting the sort failed nothing. This is
// the direct unit test: a legacy row carrying a *later* IssuedAt than the pod row (the one input
// shape the handler tests cannot construct) must land first. Removing
// sort.SliceStable from mergeLeaseSpellings fails this test.
func TestMergeLeaseSpellingsSortsAcrossTheTwoInputs(t *testing.T) {
	older := time.Now().Add(-time.Hour)
	newer := time.Now()
	podRow := lease.Lease{ID: "pod-row", SessionID: nameSpinePod, IssuedAt: older}
	legacyRow := lease.Lease{ID: "legacy-row", SessionID: nameSpineSet, IssuedAt: newer}

	merged := mergeLeaseSpellings([]lease.Lease{podRow}, []lease.Lease{legacyRow})
	if len(merged) != 2 {
		t.Fatalf("merge of one pod row and one legacy row = %d rows, want 2", len(merged))
	}
	if merged[0].ID != legacyRow.ID || merged[1].ID != podRow.ID {
		t.Errorf("merged order = [%s, %s], want the newer legacy row %s first regardless of which list it arrived in",
			merged[0].ID, merged[1].ID, legacyRow.ID)
	}
}

// TestMergeLeaseSpellingsDeduplicatesOnIDWithThePodRowWinning is F133 item 2: the dedup guard is
// unreachable through either store (the id is a random per-lease handle and both key rows on it
// alone, so the two lists are provably disjoint), and an unreachable rule described in a comment
// is a rule no one can trust. This pins the rule the comment states — if an id ever did arrive
// from both lists, the pod-spelling row wins — directly on the merge function, so the tiebreak
// is executed on every test run instead of argued in prose. Duplicating the id in both inputs
// while removing the seen guard fails this test (two rows out, or the legacy row's payload).
func TestMergeLeaseSpellingsDeduplicatesOnIDWithThePodRowWinning(t *testing.T) {
	at := time.Now()
	podRow := lease.Lease{ID: "same-id", SessionID: nameSpinePod, IssuedAt: at, TokenHash: "hash-pod"}
	legacyRow := lease.Lease{ID: "same-id", SessionID: nameSpineSet, IssuedAt: at, TokenHash: "hash-legacy"}

	merged := mergeLeaseSpellings([]lease.Lease{podRow}, []lease.Lease{legacyRow})
	if len(merged) != 1 {
		t.Fatalf("merge with one id in both lists = %d rows, want the one row the tiebreak promises", len(merged))
	}
	if merged[0].SessionID != nameSpinePod || merged[0].TokenHash != "hash-pod" {
		t.Errorf("surviving row = %+v, want the pod-spelling row (SessionID %q, the hash every current write uses)",
			merged[0], nameSpinePod)
	}
}

// TestLeaseListAbsentMachineIsAnEmptyList pins the semantics F125 chose: the list stays a list.
// A machine that resolves to no pod answers 200 with an empty collection — a list endpoint that
// 404s for an absent machine conflates "no leases" with "no such machine", and would be a
// regression for every caller listing a stale id. Reverting the handler to a 404 on the miss
// branch makes this test fail.
func TestLeaseListAbsentMachineIsAnEmptyList(t *testing.T) {
	router, token := newRouterFixture(t, wsPod(nameSpinePod))

	rec := doRequestJSON(router, http.MethodGet, "/api/v1/sessions/cmux-nowhere/leases", "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the lease list of an absent machine = %d, want 200 — the list stays a list: %s",
			rec.Code, truncate(rec.Body.String()))
	}
	if !strings.Contains(rec.Body.String(), `"totalCount":0`) {
		t.Errorf("lease list = %s, want an empty collection", truncate(rec.Body.String()))
	}
}

// TestLeaseIssueUnknownMachineNamesTheAskedForName keeps the miss branch honest: a name that is
// neither the pod nor the set owning one is still one 404, and it names what was asked for rather
// than the `<name>-0` the fallback probed for.
func TestLeaseIssueUnknownMachine(t *testing.T) {
	router, token := newRouterFixture(t, wsPod(nameSpinePod))

	rec := doRequestJSON(router, http.MethodPost, "/api/v1/sessions/cmux-nowhere/leases",
		`{"ttl": "12h"}`, token)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST a lease against an absent machine = %d, want 404", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "cmux-nowhere") || strings.Contains(body, "cmux-nowhere-0") {
		t.Errorf("404 body = %s, want the caller's own name and not the ordinal probed for", truncate(body))
	}
}

// TestTerminalsCreateResolvesTheSetSpelling is the terminal half. The assertion is on the row's
// `machine`, not only on the derived namespace: DELETE /terminals/{id} execs the tmux kill with
// Pod: row.Machine, and an exec against a StatefulSet name reaches no pod at all — so recording
// what the caller typed would register a terminal that cannot be killed.
func TestTerminalsCreateResolvesTheSetSpelling(t *testing.T) {
	f := newTerminalsFixture(t, auth.RoleAdmin, wsPod(nameSpinePod))

	row := createTerminal(t, f, `{"machine": "`+nameSpineSet+`"}`)
	if row.Machine != nameSpinePod {
		t.Errorf("row.machine = %q, want the resolved pod %q — the delete execs the kill against it",
			row.Machine, nameSpinePod)
	}
	if row.Namespace == "" {
		t.Error("row.namespace is empty — the namespace was supposed to derive from the resolved pod")
	}
}

// TestTerminalsCreateExplicitNamespaceStillNormalisesTheMachine: when the caller supplies the
// namespace the pod is not required, so a miss is not this request's to judge — but where the cache
// does know the machine, the row still records the pod. A miss keeps the pre-F120 behaviour of
// trusting the body, which is why this case seeds no pod at all.
func TestTerminalsCreateExplicitNamespaceStillNormalisesTheMachine(t *testing.T) {
	t.Run("a known machine is normalised", func(t *testing.T) {
		f := newTerminalsFixture(t, auth.RoleAdmin, wsPod(nameSpinePod))
		row := createTerminal(t, f, `{"machine": "`+nameSpineSet+`", "namespace": "`+kube.DefaultNamespace+`"}`)
		if row.Machine != nameSpinePod {
			t.Errorf("row.machine = %q, want %q", row.Machine, nameSpinePod)
		}
	})
	t.Run("an unknown machine is still accepted on its namespace", func(t *testing.T) {
		f := newTerminalsFixture(t, auth.RoleAdmin)
		row := createTerminal(t, f, `{"machine": "cmux-late-0", "namespace": "scratch"}`)
		if row.Machine != "cmux-late-0" || row.Namespace != "scratch" {
			t.Errorf("row = %+v, want the body's own machine and namespace", row)
		}
	})
}

// TestWSExecResolvesTheSetSpelling is the socket half of §13.3: dialling the set's name upgrades and
// attaches, and the hub's session — whose key is sub+pod and whose ts_ row records the machine — is
// the pod, not the name the query carried. Without the fallback the dial is a 404 and wsDial fails
// the test outright.
func TestWSExecResolvesTheSetSpelling(t *testing.T) {
	fixture := newWSFixtureWith(t, wsExecScript{output: "hi\r\n"}, auth.RoleMember, wsPod(nameSpinePod))

	conn := fixture.socket(t, "/api/v1/ws/exec?session="+nameSpineSet, fixture.router.handleWSExec)
	var attached dto.WsExecFrame
	wsReadJSON(t, conn, &attached)
	if attached.Type != "exec" {
		t.Fatalf("first frame = %+v, want the exec frame — the set's name resolved to no pod", attached)
	}

	// The hub's own ts_ row is the assertion, not only the absence of a bad one: wsExecResolve keys
	// the session on sub+pod.Name and records pod.Name, so a resolve that had passed the set's name
	// through would leave a row no exec against the machine could ever reach.
	rows, _, err := fixture.store.TerminalSessions().List(context.Background(), "", 0, "")
	if err != nil {
		t.Fatalf("list terminal rows: %v", err)
	}
	if len(rows) != 1 || rows[0].Machine != nameSpinePod {
		t.Fatalf("the hub registered %d row(s) %v, want exactly one on the pod %q",
			len(rows), rows, nameSpinePod)
	}
	fixture.releaseScript()
	wsAwaitHubEmpty(t)
}

// TestWSLogsResolvesTheSetSpelling is the §13.2 half, and it pins the trap inside the fix: the
// handler resolves once, but the serve loop *re-reads the pod on every pass*. Re-reading the name the
// query carried would look up a StatefulSet that is not a pod, miss, and end the socket with
// pod_replaced on a machine that is sitting there — so a stream that delivers lines at all is the
// evidence, and the end reason is what says it.
func TestWSLogsResolvesTheSetSpelling(t *testing.T) {
	fixture := newWSFixture(t, wsPod(nameSpinePod))

	conn := fixture.socket(t, "/api/v1/ws/logs?session="+nameSpineSet, fixture.router.handleWSLogs)

	var lines struct {
		Type      string `json:"type"`
		Container string `json:"container"`
		Lines     []struct {
			Text string `json:"text"`
		} `json:"lines"`
	}
	wsReadJSON(t, conn, &lines)
	if lines.Type != "lines" || len(lines.Lines) == 0 {
		t.Fatalf("first frame = %+v, want the batched lines — the socket died before the stream opened", lines)
	}

	var end struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	}
	wsReadJSON(t, conn, &end)
	if end.Reason != wsEndLogTruncated {
		t.Errorf("end reason = %q, want %q — a bare re-read of the set's name would report pod_replaced",
			end.Reason, wsEndLogTruncated)
	}
}

// TestWSLogsEndReasonResolvesTheSetSpelling pins the helper on its own: wsLogEndReason compares UIDs
// to decide between pod_replaced and log_truncated, and under the set's spelling a bare GetPod always
// misses — so a clean end would have been reported as a replacement that never happened.
func TestWSLogsEndReasonResolvesTheSetSpelling(t *testing.T) {
	fixture := newWSFixture(t, wsPod(nameSpinePod))

	if got := fixture.router.wsLogEndReason(nameSpineSet, "uid-"+nameSpinePod); got != wsEndLogTruncated {
		t.Errorf("wsLogEndReason(%q) = %q, want %q", nameSpineSet, got, wsEndLogTruncated)
	}
	if got := fixture.router.wsLogEndReason(nameSpineSet, "uid-somebody-else"); got != wsEndPodReplaced {
		t.Errorf("wsLogEndReason with a moved UID = %q, want %q — the comparison is still the pod's UID",
			got, wsEndPodReplaced)
	}
}

// TestNameSpineIsNotAnExistenceOracle preserves the ruling F109's entry argues at length: the
// fallback arm reads a name and nothing else, so it cannot confirm a machine exists. A scoped member
// probing a machine outside their grant set gets the by-id 404 on the read spine, and the terminal
// register — which answers 403 on its own namespace ruling — does not learn the machine's name from
// the fallback.
func TestNameSpineIsNotAnExistenceOracle(t *testing.T) {
	t.Run("the read spine answers one 404", func(t *testing.T) {
		f := newProvisionFixture(t, auth.RoleMember, wsPod(nameSpinePod))
		seedProvisionGrants(t, f.store, "tester", "scratch")

		rec := doRequestJSON(f.router, http.MethodGet, "/api/v1/sessions/"+nameSpinePod, "", f.token)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET a machine outside the grant set = %d, want 404 — not a status that confirms it exists",
				rec.Code)
		}
	})
	t.Run("the terminal register cannot resolve across a namespace it may not see", func(t *testing.T) {
		// The pod lives in the default namespace; the member's only grant is scratch. The fallback
		// resolves the pod, the scope ruling then refuses the *namespace*, and the answer names the
		// namespace the caller would have had to supply anyway.
		f := newTerminalsFixture(t, auth.RoleMember, wsPod(nameSpinePod))
		seedTerminalGrants(t, f.store, "tester", "scratch")

		rec := doRequestJSON(f.router, http.MethodPost, "/api/v1/terminals", `{"machine": "`+nameSpineSet+`"}`, f.token)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("POST a terminal on a machine outside the grant set = %d, want 403", rec.Code)
		}
	})
}
