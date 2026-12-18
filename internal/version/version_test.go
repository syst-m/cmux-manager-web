package version_test

// version_test.go — WP15's internal/version tests. The package is four lines of load-bearing
// plumbing: two linker-injected variables and the one-line form every other surface (the
// /api/v1/version endpoint, the cmxweb_build_info gauge labels, `cmxweb version`) renders from.
// What makes it worth testing is that the contract has three independent halves, and each can
// break without the others noticing:
//
//	ldflags   — `-X github.com/syst-m/cmux-manager-web/internal/version.Version=…` must land on
//	            exactly the declared package path and variable name, of exactly type `string`.
//	            A `-X` onto anything else is silently dropped by the linker: the build succeeds,
//	            the binary ships reporting nothing.
//	fallback  — a partially-stamped build (Version missing, Commit present, or neither) must read
//	            as `unset` / `unknown`, never as a blank — "the file is honest about itself".
//	rendering — String()'s one-line form is grepped by CI and rendered by the endpoint, so the
//	            exact wording is contract, not formatting.
//
// The stamping matrix is therefore exercised at all three levels: the variables directly (the
// unit level), and — in TestLdflagsStampingMatrix — a real `go build -ldflags` into a temp
// program inside the module, which is the only level the linker actually appears at.

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/syst-m/cmux-manager-web/internal/version"
)

// TestGetAndStringMatrix walks the full stamping matrix at the unit level: both set, Version
// only, Commit only, neither. Get must return exactly what the variables carry, and String must
// substitute the placeholder exactly where the stamp is missing.
func TestGetAndStringMatrix(t *testing.T) {
	cases := []struct {
		name        string
		v, c        string
		wantVersion string
		wantCommit  string
		wantString  string
	}{
		{
			name:        "fully stamped",
			v:           "v1.4.2",
			c:           "0d9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a19",
			wantVersion: "v1.4.2",
			wantCommit:  "0d9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a19",
			wantString:  "cmxweb v1.4.2 (0d9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a19)",
		},
		{
			name:        "version only — go build without the Dockerfile's COMMIT arg",
			v:           "v1.4.2",
			wantVersion: "v1.4.2",
			wantString:  "cmxweb v1.4.2 (unknown)",
		},
		{
			name:       "commit only — a build that never ran git describe",
			c:          "0d9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a19",
			wantCommit: "0d9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a19",
			wantString: "cmxweb unset (0d9f8e7d6c5b4a3f2e1d0c9b8a7f6e5d4c3b2a19)",
		},
		{
			name:       "neither — go run against a fresh checkout",
			wantString: "cmxweb unset (unknown)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldV, oldC := version.Version, version.Commit
			t.Cleanup(func() { version.Version, version.Commit = oldV, oldC })
			version.Version, version.Commit = tc.v, tc.c

			if got := version.Version; got != tc.wantVersion {
				t.Errorf("Get(): Version = %q, want %q", got, tc.wantVersion)
			}
			if got := version.Commit; got != tc.wantCommit {
				t.Errorf("Get(): Commit = %q, want %q", got, tc.wantCommit)
			}
			if got := version.String(); got != tc.wantString {
				t.Errorf("String() = %q, want %q", got, tc.wantString)
			}
		})
	}
}

// TestStringNeverPrintsBlank is the reason String exists at all: every part of the rendered form
// is non-empty in every quadrant of the matrix. A blank would be an unstamped build wearing a
// disguise; `unset`/`unknown` announce themselves.
func TestStringNeverPrintsBlank(t *testing.T) {
	oldV, oldC := version.Version, version.Commit
	t.Cleanup(func() { version.Version, version.Commit = oldV, oldC })
	for _, v := range []string{"", "v9.9.9"} {
		for _, c := range []string{"", "abc123"} {
			version.Version, version.Commit = v, c
			s := version.String()
			if strings.HasPrefix(s, "cmxweb  ") || strings.HasSuffix(s, " ()") || strings.Contains(s, "  ") {
				t.Errorf("String(%q, %q) = %q — a blank anywhere in the form means a stamp vanished", v, c, s)
			}
		}
	}
}

// TestLdflagsTargetsMatchMakefile parses the Makefile's LDFLAGS and checks the two -X targets
// against the package as reflect sees it. This is the half of the contract the linker enforces:
// if someone renames the package or the Makefile drifts from `$(MODULE)`, the stamp lands
// nowhere and every test above still passes against un-stamped variables.
func TestLdflagsTargetsMatchMakefile(t *testing.T) {
	// The package path, derived the way the toolchain sees it: go.mod's module line plus the
	// on-disk location (this file lives at internal/version, two levels under the module root).
	// reflect cannot supply it — PkgPath names the *type*, and Version is a bare `string`.
	pkgDir := modulePathOf(t) + "/internal/version"
	makefile := readRepoFile(t, "Makefile")
	moduleRe := regexp.MustCompile(`(?m)^MODULE\s*:=\s*(\S+)`)
	m := moduleRe.FindStringSubmatch(makefile)
	if m == nil {
		t.Fatal("Makefile: no `MODULE := …` line to resolve LDFLAGS against")
	}
	pkgPathRe := regexp.MustCompile(`-X\s+\$\(MODULE\)/([^\s=\\]+)\.([A-Za-z]\w*)=`)
	matches := pkgPathRe.FindAllStringSubmatch(makefile, -1)
	if len(matches) != 2 {
		t.Fatalf("Makefile LDFLAGS: found %d `-X $(MODULE)/…` targets, want exactly 2", len(matches))
	}
	seen := map[string]string{} // variable name -> package path from the Makefile
	for _, match := range matches {
		seen[match[2]] = m[1] + "/" + match[1]
	}
	// The variables reflect sees.
	if want := pkgDir; seen["Version"] != want {
		t.Errorf("Makefile stamps %s/internal/version.Version, but reflect says Version lives at %s", m[1], want)
	}
	if want := pkgDir; seen["Commit"] != want {
		t.Errorf("Makefile stamps %s/internal/version.Commit, but reflect says Commit lives at %s", m[1], want)
	}
	// And the declared types: `-X` onto a non-string is silently dropped.
	if ty := reflect.TypeOf(version.Version); ty.Kind() != reflect.String || ty.Name() != "string" {
		t.Errorf("Version is %s, not `string` — -ldflags -X would be dropped by the linker", ty)
	}
	if ty := reflect.TypeOf(version.Commit); ty.Kind() != reflect.String || ty.Name() != "string" {
		t.Errorf("Commit is %s, not `string` — -ldflags -X would be dropped by the linker", ty)
	}
}

// TestLdflagsStampingMatrix is the same four-quadrant matrix through the real linker: a temp
// program inside the module, built four times with the Makefile's flags, each time printed and
// compared. This is the level where a typo'd -X path stops mattering in principle and starts
// producing `cmxweb unset (unknown)` from a supposedly stamped binary.
func TestLdflagsStampingMatrix(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH: cannot exercise the linker level of the stamping contract")
	}
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("resolve module root: %v", err)
	}

	// The stamping program lives in a dot-prefixed directory: `go vet ./...` and the CI
	// ./... patterns skip dot-directories, so it never pollutes the build matrix — but the
	// go tool still compiles it by explicit path, and being inside the module tree it may
	// import the internal package. t.Cleanup removes it.
	dir := filepath.Join(repoRoot, ".wp15_stampcheck")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	prog := filepath.Join(dir, "main.go")
	if err := os.WriteFile(prog, []byte(stampCheckProgram), 0o644); err != nil {
		t.Fatalf("write stamp program: %v", err)
	}

	pkgPath := modulePathOf(t) + "/internal/version"
	stampVar := pkgPath + ".Version"
	stampCommit := pkgPath + ".Commit"
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "both stamped",
			args: []string{"-X", stampVar + "=v1.4.2", "-X", stampCommit + "=deadbeefcafe1234"},
			want: "stampcheck: v1.4.2 deadbeefcafe1234 | cmxweb v1.4.2 (deadbeefcafe1234)",
		},
		{
			name: "version only",
			args: []string{"-X", stampVar + "=v1.4.2"},
			want: "stampcheck: v1.4.2  | cmxweb v1.4.2 (unknown)",
		},
		{
			name: "commit only",
			args: []string{"-X", stampCommit + "=deadbeefcafe1234"},
			want: "stampcheck:  deadbeefcafe1234 | cmxweb unset (deadbeefcafe1234)",
		},
		{
			name: "neither",
			args: nil,
			want: "stampcheck:   | cmxweb unset (unknown)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "stampcheck"+exeSuffix())
			args := append([]string{"build", "-o", bin}, append([]string{"-ldflags", strings.Join(tc.args, " ")}, dir)...)
			if out, err := exec.Command(goTool, args...).CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s", err, out)
			}
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil {
				t.Fatalf("run stamped binary: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("stamped build printed %q, want %q", got, tc.want)
			}
		})
	}
}

// stampCheckProgram prints the injected pair and the rendered form, one line each — the program
// the stamping matrix builds. gofmt would keep it as-is; it lives in a dot-directory the
// repo's gofmt runs never see.
const stampCheckProgram = `package main

import (
	"fmt"

	"github.com/syst-m/cmux-manager-web/internal/version"
)

func main() {
	v, c := version.Get()
	fmt.Printf("stampcheck: %s %s | %s\n", v, c, version.String())
}
`

// readRepoFile reads a file at the module root (two levels above internal/version).
func readRepoFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRootOf(t), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

// modulePathOf is go.mod's `module` line — the same root the Makefile's `MODULE :=` must name.
func modulePathOf(t *testing.T) string {
	t.Helper()
	for _, line := range strings.Split(readRepoFile(t, "go.mod"), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return rest
		}
	}
	t.Fatal("go.mod: no module line")
	return ""
}

func repoRootOf(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatalf("resolve module root: %v", err)
	}
	return root
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
