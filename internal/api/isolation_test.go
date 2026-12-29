package api

// isolation_test.go — F124's helper: the three process-level maps a test can dirty, snapshotted and
// restored so that `go test -count=N` means something for this package.
//
// The finding was filed against TestWSLiveResumeRules, which asserts that a well-formed resume token
// the registry never issued comes back `resynced: true` using a hard-coded `rt_deadbeef` — and then
// asserts, a few lines later, that a second lookup finds what the first registered. The second
// assertion is the one that dirties: it *registers* the token in the package-global wsLiveRegistry,
// and nothing removed it, so the second `-count` iteration saw a known token and `resynced` came back
// false. Nineteen failures in twenty runs, all of them the same assertion, and the message pointing
// at resume semantics rather than at test isolation — which is what made it a trap for the next
// test rather than merely a red run.
//
// The product is not at fault. A process-global resume registry is the design: a token outlives the
// socket it was issued on, and F121 records that there are three of these maps rather than one.
// What was missing was a test that resets what it dirties.
//
// This is the entry's stronger fix, and it needs no production change: the three globals are
// package-level and their fields are unexported, and a test in package api can read and write both
// directly. So there is no reset hook in ws.go or exechub.go for production to carry and a test to
// forget to call — the snapshot is taken from the same declarations the handlers use.
//
// The discipline: a test that registers anything in one of the three calls isolateWSRegistries(t)
// first and gets the pre-test state back when it ends. It restores what was there *before* the test
// rather than clearing to empty, so a test that arrives expecting state an earlier test left behind
// still finds it — the isolation is "leave no trace", not "start from nothing".
//
// Sequential tests are what makes this sound: nothing in this package calls t.Parallel(), so no other
// test is mid-flight when a cleanup restores, and a restore cannot land on state it never saw.
//
// **When to call it.** A test that reaches for one of the three directly — `wsLiveResume`,
// `wsExecResolve`, `wsAcquireStream` — calls `isolateWSRegistries(t)` first. Deliberately opt-in
// rather than wired into `newWSFixture`: a blanket restore would also *hide* two real defect classes
// this package's tests exist to catch, a `release()` a socket never ran and a session a test resolved
// and never ended. Those leaks should fail the test that caused them, not be quietly undone at the
// fixture's teardown.

import (
	"context"
	"maps"
	"testing"

	"github.com/syst-m/cmux-manager-web/internal/auth"
)

// wsRegistrySnapshot is the three registries as they stood, each a private copy.
type wsRegistrySnapshot struct {
	live    map[string]*wsLiveState
	byKey   map[string]*execSession
	byToken map[string]*execSession
	counts  map[string]map[string]int
}

// snapshotWSRegistries copies all three, one mutex at a time. One at a time on purpose: exechub.go
// documents a lock order (the hub before wsStreams) for code that holds two at once, and a snapshot
// that never holds two has no order to get wrong.
func snapshotWSRegistries() wsRegistrySnapshot {
	s := wsRegistrySnapshot{}

	wsLiveRegistry.mu.Lock()
	s.live = maps.Clone(wsLiveRegistry.states)
	wsLiveRegistry.mu.Unlock()

	wsExecHub.mu.Lock()
	s.byKey = maps.Clone(wsExecHub.byKey)
	s.byToken = maps.Clone(wsExecHub.byToken)
	wsExecHub.mu.Unlock()

	wsStreams.mu.Lock()
	s.counts = make(map[string]map[string]int, len(wsStreams.counts))
	for sub, channels := range wsStreams.counts {
		s.counts[sub] = maps.Clone(channels) // the inner maps are mutated in place by release()
	}
	wsStreams.mu.Unlock()

	return s
}

// restore puts the three back to the snapshot. The map *objects* are kept and their contents replaced,
// not swapped for new ones: a goroutine still holding a reference (a pump ending late, a release the
// test's socket never ran) keeps writing to the map the registry actually is, which is the difference
// between a restore and a detach.
func (s wsRegistrySnapshot) restore() {
	wsLiveRegistry.mu.Lock()
	clear(wsLiveRegistry.states)
	maps.Copy(wsLiveRegistry.states, s.live)
	wsLiveRegistry.mu.Unlock()

	wsExecHub.mu.Lock()
	clear(wsExecHub.byKey)
	maps.Copy(wsExecHub.byKey, s.byKey)
	clear(wsExecHub.byToken)
	maps.Copy(wsExecHub.byToken, s.byToken)
	wsExecHub.mu.Unlock()

	wsStreams.mu.Lock()
	clear(wsStreams.counts)
	for sub, channels := range s.counts {
		wsStreams.counts[sub] = maps.Clone(channels)
	}
	wsStreams.mu.Unlock()
}

// isolateWSRegistries is the whole helper: snapshot now, restore when the test ends.
func isolateWSRegistries(t *testing.T) {
	t.Helper()
	saved := snapshotWSRegistries()
	t.Cleanup(saved.restore)
}

// ——— the helper pins itself ———
//
// The three legs below are the finding reproduced inside one test: register, restore, register again,
// and the second registration must still see an unknown token. Each is a direct call to restore
// rather than a t.Cleanup, because a cleanup runs after the assertion that would observe it — the
// point of the leg is to see the registry empty *inside* the test, which is exactly what the next
// `-count` iteration needs to see.

// TestWSRegistryIsolationResetsTheLiveRegistry is F124's failure, stated as a contract: the same
// hard-coded token must come back `resynced: true` twice in a row, with a restore between them.
// Without the restore the second lookup finds what the first registered, and the assertion
// TestWSLiveResumeRules makes about a *known* token is the one that fires — which is how the finding
// presented: a failure about resume semantics on iteration two.
func TestWSRegistryIsolationResetsTheLiveRegistry(t *testing.T) {
	sub := auth.Subject{ID: "sub_isolate_live", Role: auth.RoleAdmin}
	const token = "rt_isolate_probe"

	saved := snapshotWSRegistries()
	for round := range 2 {
		_, resynced := wsLiveResume(sub, nil, token)
		if !resynced {
			t.Fatalf("round %d: token %q came back known, want unknown-and-resynced — the previous round "+
				"left it registered", round, token)
		}
		if _, ok := wsLiveRegistry.states[token]; !ok {
			t.Fatalf("round %d: the lookup did not register the token it answered with", round)
		}
		saved.restore()
		if _, ok := wsLiveRegistry.states[token]; ok {
			t.Fatalf("round %d: restore left %q behind", round, token)
		}
	}
}

// TestWSRegistryIsolationResetsTheExecHub covers the map that matters for terminals: wsExecResolve
// registers by (subject, machine) key and by resume token, so a session a test resolved and never
// ended stands in the hub for the next iteration to rejoin instead of creating.
func TestWSRegistryIsolationResetsTheExecHub(t *testing.T) {
	fixture := newWSFixture(t, wsPod("sess-isolate"))
	isolateWSRegistries(t)

	subject := fixture.subject
	pod, err := fixture.router.deps.Kube.GetPod("sess-isolate")
	if err != nil {
		t.Fatalf("GetPod: %v", err)
	}
	// The snapshot has to be taken *before* the resolve: restoring to a snapshot taken afterwards
	// would put the resolve's own entry back, which is the opposite of what the helper promises.
	saved := snapshotWSRegistries()
	first, created, _ := fixture.router.wsExecResolve(context.Background(), subject, pod, "", "")
	if !created || first == nil {
		t.Fatal("the first resolve created no session")
	}
	if len(wsExecHub.byKey) == 0 || len(wsExecHub.byToken) == 0 {
		t.Fatalf("the hub holds %d keys / %d tokens after a resolve, want one of each",
			len(wsExecHub.byKey), len(wsExecHub.byToken))
	}
	saved.restore()
	if len(wsExecHub.byKey) != 0 || len(wsExecHub.byToken) != 0 {
		t.Errorf("restore left %d keys / %d tokens behind, want the hub empty",
			len(wsExecHub.byKey), len(wsExecHub.byToken))
	}
	// The session itself is still live — the restore moved the registries, not the session's own
	// lifecycle — so a second resolve mints a fresh one rather than rejoining the orphaned pointer.
	again, created, _ := fixture.router.wsExecResolve(context.Background(), subject, pod, "", "")
	if !created || again == first {
		t.Error("a resolve after the restore rejoined the orphaned session, want a fresh one")
	}
}

// TestWSRegistryIsolationResetsTheStreamBudget covers §14's counter. A leaked count is the quietest
// of the three: nothing asserts on it directly, and the failure surfaces one test later as a 4409
// from a socket that should have been allowed.
func TestWSRegistryIsolationResetsTheStreamBudget(t *testing.T) {
	const (
		subject = "sub_isolate_streams"
		channel = "logs"
	)
	saved := snapshotWSRegistries()
	release := wsAcquireStream(subject, channel, 1)
	if n := wsStreams.counts[subject][channel]; n != 1 {
		t.Fatalf("the budget holds %d, want 1 after one acquire", n)
	}
	saved.restore()
	if n := wsStreams.counts[subject][channel]; n != 0 {
		t.Errorf("restore left the budget at %d, want 0", n)
	}
	// The full budget is available again, which is the property the 4409 depends on.
	if again := wsAcquireStream(subject, channel, 1); again == nil {
		t.Error("the budget is exhausted after a restore, want the slot back")
	} else {
		release()
		again()
	}
}
