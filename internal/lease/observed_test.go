package lease_test

// observed_test.go — F119's probe test, step 1 of the M11 contract-first plan. It is deliberately
// red: it proves, by running against the real cmuxd-remote binary, that the document internal/lease
// writes is not the document the daemon reads. A red test with a name is the evidence every later
// edit rests on; do not "fix" the failure by editing this test's expectation — the expectation is
// the machine's, not this package's.
//
// The divergence (F119): plan.md §5.2 recorded the *observed* struct —
//
//	struct { Protocol string `json:"protocol"`; Version int `json:"version"`;
//	         RelayID  string `json:"relay_id"`; Nonce   string `json:"nonce"` }
//
// — while api.md §8.1 specified a different, invented schema, and this package implemented the
// invented one. Zero field overlap. MarshalFile and PathInPod have zero callers outside this
// package, so the wrong document has never been written by anything; this test is its first reader.
//
// The observed struct is read from the binary, not hard-coded. Go embeds anonymous struct type
// strings in every binary ("*struct { Protocol string \"json:\\\"protocol\\\"\"; … }"), so the
// probe scans the binary's bytes for struct type strings and parses their json tags. The anchor is
// `relay_id`: of the four fields it is the only one that names the machine lease rather than a
// generic handshake message, and in the binary at hand it appears inside exactly one anonymous
// struct type string (twice — once as the type, once as the linker's type:.eq. dedup marker). A
// cmuxd-remote version bump that *adds or renames* fields changes what the probe extracts, so the
// test fails against a drifted binary and forces a re-read; a bump that leaves the struct alone
// keeps the comparison honest automatically. The anchor's limit: a bump that renames relay_id
// makes the probe fail with "no candidate struct", which is loud by design — silence would be the
// failure mode worth paying for, and this cannot produce it.
//
// The skip idiom follows version_test.go's (exec.LookPath, no build tag) rather than the store's
// (`//go:build integration` + $CMXW_TEST_DSN): the point of this test is that it FAILS in a
// normal `go test ./...` on any machine that has the binary, and a build tag would hide it from
// exactly the runs that must see it. CMXW_TEST_CMUXD_REMOTE (same CMXW_TEST_* naming as the
// store's DSN gate) pins an explicit path; otherwise the probe looks cmuxd-remote up on PATH.

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/syst-m/cmux-manager-web/internal/lease"
)

// observedAnchor is the json tag the probe uses to identify the lease-file consumer struct among
// the anonymous struct type strings a Go binary embeds. It appears in the wire format as an
// escaped quote — the binary stores `json:\"relay_id\"`, not `json:"relay_id"`.
const observedAnchor = `json:\"relay_id\"`

// observedField matches one tagged field inside a struct type string: a Go field name, then
// anything up to the escaped json tag, captured to the closing escaped quote. The [^;] class keeps
// a match from crossing a field boundary.
var observedField = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s+[^;]*?"json:\\"([^"\\]+)\\"`)

// TestMarshalFileMatchesObservedConsumerStruct is the F119 probe: the fields of the document
// Lease.MarshalFile writes must be exactly the fields of the struct cmuxd-remote reads out of the
// lease file. Today they share none, and the failure message is the point — it names both field
// sets so a reader sees the divergence without re-running the probe.
func TestMarshalFileMatchesObservedConsumerStruct(t *testing.T) {
	binary, err := cmuxdRemotePath()
	if err != nil {
		t.Skipf("cmuxd-remote not available (%v): the observed-struct probe only means something where the binary exists", err)
	}

	observed, err := observedLeaseFields(t, binary)
	if err != nil {
		t.Fatalf("read the observed lease struct out of %s: %v", binary, err)
	}

	// The document the package actually writes: a fully-populated lease through the same
	// MarshalFile the (future) write path will call.
	doc, err := lease.NewWithToken("cmux-dev-0", "b7a1c9e4-5d0f-4a2b-9c31-77e0f2a81d5c", "probe-token")
	if err != nil {
		t.Fatalf("build a probe lease: %v", err)
	}
	b, err := doc.MarshalFile()
	if err != nil {
		t.Fatalf("MarshalFile: %v", err)
	}
	var written map[string]json.RawMessage
	if err := json.Unmarshal(b, &written); err != nil {
		t.Fatalf("the document MarshalFile writes is not JSON: %v", err)
	}

	got := make([]string, 0, len(written))
	for k := range written {
		got = append(got, k)
	}
	sort.Strings(got)

	want := append([]string(nil), observed...)
	sort.Strings(want)

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("the lease document internal/lease writes is not the document cmuxd-remote reads (F119):\n"+
			"  observed in %s (anchored on %s): %s\n"+
			"  written by Lease.MarshalFile:  %s\n"+
			"  fields only in the document:   %s\n"+
			"  fields only in the binary:     %s",
			binary, observedAnchor, strings.Join(want, ", "),
			strings.Join(got, ", "),
			strings.Join(diff(got, want), ", "),
			strings.Join(diff(want, got), ", "))
	}
}

// cmuxdRemotePath resolves the binary under test: $CMXW_TEST_CMUXD_REMOTE when set, else PATH.
func cmuxdRemotePath() (string, error) {
	if p := os.Getenv("CMXW_TEST_CMUXD_REMOTE"); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("$CMXW_TEST_CMUXD_REMOTE=%s: %w", p, err)
		}
		return p, nil
	}
	return exec.LookPath("cmuxd-remote")
}

// observedLeaseFields extracts the json tag names of the lease-file consumer struct from a built
// Go binary. Go stores anonymous struct type strings verbatim, so the fields are recoverable from
// the binary's bytes without debug info.
func observedLeaseFields(t *testing.T, binary string) ([]string, error) {
	t.Helper()
	data, err := os.ReadFile(binary)
	if err != nil {
		return nil, err
	}

	var sets [][]string
	s := string(data)
	for i := 0; ; {
		j := strings.Index(s[i:], "struct {")
		if j < 0 {
			break
		}
		start := i + j
		body := structString(s[start:])
		if body != "" && strings.Contains(body, observedAnchor) {
			sets = append(sets, parseTags(body))
		}
		i = start + len("struct {")
	}

	// The linker stores the same type string more than once (the *struct form and the type:.eq.
	// dedup marker); distinctness is over the parsed tag set, not the occurrence count.
	var distinct [][]string
	for _, s := range sets {
		dup := false
		for _, d := range distinct {
			if strings.Join(s, ",") == strings.Join(d, ",") {
				dup = true
				break
			}
		}
		if !dup {
			distinct = append(distinct, s)
		}
	}
	switch len(distinct) {
	case 1:
		return distinct[0], nil
	case 0:
		return nil, fmt.Errorf("no anonymous struct carrying %s found — the binary's lease struct moved, "+
			"was renamed, or the probe's anchor is stale; re-read it per F119 before trusting anything here", observedAnchor)
	default:
		return nil, fmt.Errorf("%d distinct anonymous structs carry %s — which one is the lease file's is "+
			"no longer obvious; re-read the binary per F119: %v", len(distinct), observedAnchor, distinct)
	}
}

// structString returns the text from the opening "struct {" to its matching "}", counting braces.
func structString(s string) string {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return ""
}

// parseTags extracts the json tag names from a struct type string, in field order.
func parseTags(body string) []string {
	var tags []string
	for _, m := range observedField.FindAllStringSubmatch(body, -1) {
		tags = append(tags, m[2])
	}
	return tags
}

// diff returns the elements of a not in b, preserving a's order.
func diff(a, b []string) []string {
	inB := make(map[string]bool, len(b))
	for _, x := range b {
		inB[x] = true
	}
	var out []string
	for _, x := range a {
		if !inB[x] {
			out = append(out, x)
		}
	}
	return out
}
