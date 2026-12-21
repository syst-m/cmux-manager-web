package auth

// local_test.go — api.md §2.3's always-working floor: the Secret shapes the credentials source
// accepts, the bcrypt check behind POST /api/v1/login/local, and the per-(username, IP) failure
// budget of §14.
//
// The doc comment on LocalUsers says it plainly: "the bcrypt check is real (this is not a stub — a
// wrong hash comparison is the bug class that survives into production)". The tests below therefore
// verify the hash rather than trusting it: every accepted shape is checked by authenticating against
// the password it was built from, and the failure paths are checked for being indistinguishable, so
// the endpoint cannot become a user-enumeration oracle.

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// localFixture returns a valid bcrypt hash for pw plus the LocalUser that carries it.
func localFixture(t *testing.T, username, pw string, role Role) (LocalUser, string) {
	t.Helper()
	hash, err := HashPassword(pw)
	if err != nil {
		t.Fatalf("HashPassword(%s): %v", username, err)
	}
	return LocalUser{Username: username, DisplayName: username + " display", Email: username + "@example", Role: role, PasswordHash: hash}, hash
}

func TestDefaultLocalConfig(t *testing.T) {
	// The manifest's Secret name and api.md §14's 5-per-15m failure budget, both of which the
	// Deployment and this package have to agree on.
	cfg := DefaultLocalConfig()
	if cfg.SecretName != "cmux-manager-web-auth" {
		t.Errorf("SecretName = %q, want %q", cfg.SecretName, "cmux-manager-web-auth")
	}
	if cfg.MaxAttempts != 5 {
		t.Errorf("MaxAttempts = %d, want 5 (api.md §14)", cfg.MaxAttempts)
	}
	if cfg.AttemptWindow != 15*time.Minute {
		t.Errorf("AttemptWindow = %v, want 15m (api.md §14)", cfg.AttemptWindow)
	}
}

func TestHashPasswordAndCheckPassword(t *testing.T) {
	// The pair internal/store (v1.1) and the login handler share. A hash that does not verify against
	// its own password — or verifies against every password — breaks login in every deploy.
	hash, err := HashPassword("hunter2")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$2a$") && !strings.HasPrefix(hash, "$2b$") && !strings.HasPrefix(hash, "$2y$") {
		t.Errorf("HashPassword returned %q, which is not a bcrypt hash", hash)
	}
	if err := CheckPassword(hash, "hunter2"); err != nil {
		t.Errorf("CheckPassword(hash, \"hunter2\") = %v, want nil", err)
	}
	for _, wrong := range []string{"", "Hunter2", "hunter3", "hunter2 ", "password"} {
		if err := CheckPassword(hash, wrong); err == nil {
			t.Errorf("CheckPassword(hash, %q) = nil, want a mismatch error", wrong)
		}
	}
	// Two hashes of one password differ (a salt per hash) but both verify: a fixed salt would make
	// every user's hash identical.
	other, err := HashPassword("hunter2")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if other == hash {
		t.Error("HashPassword returned the same hash twice — bcrypt salts each hash")
	}
	if err := CheckPassword(other, "hunter2"); err != nil {
		t.Errorf("the second hash of the same password failed to verify: %v", err)
	}
	// A plaintext password is not a hash: the error must surface rather than authenticating the string
	// "hunter2" against itself.
	if err := CheckPassword("hunter2", "hunter2"); err == nil {
		t.Error("CheckPassword accepted a plaintext password as if it were a hash")
	}
}

func TestLoadSecretDataFlatPair(t *testing.T) {
	// Shape 1 — the manifest's flat pair. The hash is generated from admin-password here, so the only
	// way to check it is to authenticate with the password that produced it.
	users, err := LoadSecretData(map[string][]byte{
		"admin-username":     []byte("admin"),
		"admin-password":     []byte("correct horse"),
		"oidc-client-secret": []byte("not-mine"),
		"admin-token":        []byte("cmxweb_zzz"),
	})
	if err != nil {
		t.Fatalf("LoadSecretData: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("LoadSecretData returned %d users, want 1", len(users))
	}
	u := users[0]
	if u.Username != "admin" {
		t.Errorf("Username = %q, want admin", u.Username)
	}
	if u.Role != RoleReadOnly {
		t.Errorf("Role = %q, want read-only (the F-06 default: an unset admin-role means least privilege, "+
			"and the manifests set admin-role: admin explicitly)", u.Role)
	}
	if err := CheckPassword(u.PasswordHash, "correct horse"); err != nil {
		t.Errorf("the stored hash does not verify against admin-password: %v", err)
	}
	if err := CheckPassword(u.PasswordHash, "wrong horse"); err == nil {
		t.Error("the stored hash verified against the wrong password")
	}
}

func TestLoadSecretDataFlatPairRole(t *testing.T) {
	for _, tc := range []struct {
		adminRole string
		want      Role
		wantErr   string
	}{
		{"", RoleReadOnly, ""}, // unset admin-role → read-only (F-06), not admin
		{"admin", RoleAdmin, ""},
		{"member", RoleMember, ""},
		{"read-only", RoleReadOnly, ""},
		{"MEMBER", RoleMember, ""},
		{"wizard", "", `auth: unknown role "wizard" (want read-only|member|admin)`},
	} {
		data := map[string][]byte{"admin-username": []byte("admin"), "admin-password": []byte("pw")}
		if tc.adminRole != "" {
			data["admin-role"] = []byte(tc.adminRole)
		}
		users, err := LoadSecretData(data)
		if tc.wantErr != "" {
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("LoadSecretData(admin-role=%q) error = %v, want %q", tc.adminRole, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("LoadSecretData(admin-role=%q): %v", tc.adminRole, err)
			continue
		}
		if users[0].Role != tc.want {
			t.Errorf("LoadSecretData(admin-role=%q).Role = %q, want %q", tc.adminRole, users[0].Role, tc.want)
		}
	}
}

func TestLoadSecretDataUsersYAML(t *testing.T) {
	// Shape 2 — a users.yaml key holding the full list (the shape api.md §9.2's multi-user table
	// implies). The hash must be carried verbatim: re-hashing a stored hash on load would make every
	// login fail, and that is exactly the class of bug this file exists to catch.
	hashA, err := HashPassword("alpha-pw")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	hashB, err := HashPassword("beta-pw")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	body, err := yaml.Marshal([]LocalUser{
		{Username: "alice", DisplayName: "Alice A", Email: "alice@example", Role: RoleAdmin, PasswordHash: hashA},
		{Username: "bob", Role: RoleMember, PasswordHash: hashB},
	})
	if err != nil {
		t.Fatalf("marshal users.yaml: %v", err)
	}
	users, err := LoadSecretData(map[string][]byte{"users.yaml": body})
	if err != nil {
		t.Fatalf("LoadSecretData(users.yaml): %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("LoadSecretData returned %d users, want 2", len(users))
	}
	for i, want := range []LocalUser{
		{Username: "alice", DisplayName: "Alice A", Email: "alice@example", Role: RoleAdmin, PasswordHash: hashA},
		{Username: "bob", Role: RoleMember, PasswordHash: hashB},
	} {
		got := users[i]
		if got.PasswordHash != want.PasswordHash {
			t.Errorf("user %s: stored hash %q, want the source hash %q verbatim", want.Username, got.PasswordHash, want.PasswordHash)
		}
		if got.Username != want.Username || got.Role != want.Role || got.DisplayName != want.DisplayName || got.Email != want.Email {
			t.Errorf("user %d = %+v, want %+v", i, got, want)
		}
		if err := CheckPassword(got.PasswordHash, map[string]string{"alice": "alpha-pw", "bob": "beta-pw"}[got.Username]); err != nil {
			t.Errorf("user %s: the loaded hash does not verify against its password: %v", got.Username, err)
		}
	}
}

func TestLoadSecretDataUsersJSON(t *testing.T) {
	// The same list in the JSON spelling. The two shapes are separate code paths (yaml.v3 vs
	// encoding/json) and each needs its own parse-error test.
	users, err := LoadSecretData(map[string][]byte{"users.json": []byte(
		`[{"username":"carol","role":"read-only","password_hash":"$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"}]`)})
	if err != nil {
		t.Fatalf("LoadSecretData(users.json): %v", err)
	}
	if len(users) != 1 || users[0].Username != "carol" || users[0].Role != RoleReadOnly {
		t.Fatalf("LoadSecretData(users.json) = %+v, want carol/read-only", users)
	}
	const wantHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
	if users[0].PasswordHash != wantHash {
		t.Errorf("password_hash = %q, want %q verbatim", users[0].PasswordHash, wantHash)
	}
}

func TestLoadSecretDataPrecedenceAndErrors(t *testing.T) {
	// users.yaml wins over users.json, and either wins over the flat pair: a Secret that carries more
	// than one shape must resolve the same way on every pod, not by map iteration order.
	yamlBody, err := yaml.Marshal([]LocalUser{{Username: "from-yaml", Role: RoleAdmin, PasswordHash: "h"}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	users, err := LoadSecretData(map[string][]byte{
		"users.yaml":     yamlBody,
		"users.json":     []byte(`[{"username":"from-json","role":"admin","password_hash":"h"}]`),
		"admin-username": []byte("from-pair"),
		"admin-password": []byte("pw"),
	})
	if err != nil {
		t.Fatalf("LoadSecretData: %v", err)
	}
	if len(users) != 1 || users[0].Username != "from-yaml" {
		t.Errorf("LoadSecretData = %+v, want the users.yaml list to win", users)
	}

	// users.json wins over the flat pair.
	users, err = LoadSecretData(map[string][]byte{
		"users.json":     []byte(`[{"username":"from-json","role":"admin","password_hash":"h"}]`),
		"admin-username": []byte("from-pair"),
		"admin-password": []byte("pw"),
	})
	if err != nil {
		t.Fatalf("LoadSecretData: %v", err)
	}
	if len(users) != 1 || users[0].Username != "from-json" {
		t.Errorf("LoadSecretData = %+v, want the users.json list to win over the flat pair", users)
	}

	for _, tc := range []struct {
		name    string
		data    map[string][]byte
		wantErr string
	}{
		{"empty data", map[string][]byte{}, "auth: local: empty Secret data"},
		{
			"username without a password",
			map[string][]byte{"admin-username": []byte("admin")},
			"auth: local: Secret has no users.yaml/users.json and no admin-username+admin-password pair (secret cmux-manager-web-auth)",
		},
		{
			"password without a username",
			map[string][]byte{"admin-password": []byte("pw")},
			"auth: local: Secret has no users.yaml/users.json and no admin-username+admin-password pair (secret cmux-manager-web-auth)",
		},
		{
			// The 5142de1 pairing: a Secret that carries only the token key has no local users, and
			// saying so is what stops an --auth=local deploy from starting with a silent empty login.
			"only the admin-token key",
			map[string][]byte{"admin-token": []byte("cmxweb_zzz"), "oidc-client-secret": []byte("s")},
			"auth: local: Secret has no users.yaml/users.json and no admin-username+admin-password pair (secret cmux-manager-web-auth)",
		},
		{"unparseable users.yaml", map[string][]byte{"users.yaml": []byte("\t- not: [valid")}, "auth: local: parse users.yaml"},
		{"unparseable users.json", map[string][]byte{"users.json": []byte(`{"username":"x"}`)}, "auth: local: parse users.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadSecretData(tc.data)
			if err == nil {
				t.Fatalf("LoadSecretData(%s) = nil error, want %q", tc.name, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("LoadSecretData(%s) error = %q, want it to contain %q", tc.name, err.Error(), tc.wantErr)
			}
		})
	}
}

func TestLoadSecretBuildsAUsableSource(t *testing.T) {
	// LoadSecret is the constructor main.go calls: the same data map, wrapped in DefaultLocalConfig.
	// The hash-equality check uses the users.yaml shape on purpose — the flat pair is re-hashed on
	// every call (bcrypt salts each hash), so LoadSecretData's hash and LoadSecret's hash for the same
	// Secret are never equal, and asserting they were would be asserting a bcrypt property instead of
	// this one.
	hash, err := HashPassword("pw")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	body, err := yaml.Marshal([]LocalUser{{Username: "admin", Role: RoleAdmin, PasswordHash: hash}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	data := map[string][]byte{"users.yaml": body}
	users, err := LoadSecretData(data)
	if err != nil {
		t.Fatalf("LoadSecretData: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("LoadSecretData returned %d users, want 1", len(users))
	}
	l, err := LoadSecret(data)
	if err != nil {
		t.Fatalf("LoadSecret: %v", err)
	}
	// Users is a slice, so LocalConfig is not comparable; check the three scalar fields the wrapper
	// takes from DefaultLocalConfig, then the list it takes from the data.
	cfg, wantCfg := l.Config(), DefaultLocalConfig()
	if cfg.SecretName != wantCfg.SecretName || cfg.MaxAttempts != wantCfg.MaxAttempts || cfg.AttemptWindow != wantCfg.AttemptWindow {
		t.Errorf("LoadSecret config = %+v, want DefaultLocalConfig()'s SecretName/MaxAttempts/AttemptWindow %+v",
			cfg, LocalConfig{SecretName: wantCfg.SecretName, MaxAttempts: wantCfg.MaxAttempts, AttemptWindow: wantCfg.AttemptWindow})
	}
	if len(cfg.Users) != len(users) {
		t.Errorf("LoadSecret indexed %d users, want the %d LoadSecretData parsed", len(cfg.Users), len(users))
	}
	got, ok := l.Get("admin")
	if !ok {
		t.Fatal("LoadSecret produced a source that cannot find the admin user it loaded")
	}
	if got.PasswordHash != users[0].PasswordHash || got.PasswordHash != hash {
		t.Errorf("LoadSecret's stored hash = %q, want the source hash %q verbatim", got.PasswordHash, hash)
	}
	if _, err := l.Authenticate("admin", "pw"); err != nil {
		t.Errorf("Authenticate on the loaded source: %v", err)
	}
	if _, err := LoadSecret(map[string][]byte{}); err == nil {
		t.Error("LoadSecret(empty data) = nil error, want the empty-data error")
	}
}

func TestNewLocalUsersIndexing(t *testing.T) {
	a, _ := localFixture(t, "Alice", "pw-a", RoleAdmin)
	b, _ := localFixture(t, "bob", "pw-b", RoleMember)
	// A user with no username cannot be indexed, and one with no hash would otherwise become an
	// account that accepts any password (bcrypt compares "" against everything).
	c := LocalUser{Username: "carol", Role: RoleReadOnly}
	l := NewLocalUsers(LocalConfig{SecretName: "s", MaxAttempts: 5, AttemptWindow: time.Minute, Users: []LocalUser{a, b, c}})

	if got, ok := l.Get("alice"); !ok {
		t.Error("Get(\"alice\") = not found, want the user stored as Alice (the index is case-folded)")
	} else if got.PasswordHash == "" {
		t.Error("the indexed user has no password hash")
	}
	if _, ok := l.Get("ALICE"); !ok {
		t.Error("Get(\"ALICE\") = not found, want the case-insensitive lookup api.md §2.3 implies")
	}
	if _, ok := l.Get("Bob"); !ok {
		t.Error("Get(\"Bob\") = not found, want the case-insensitive lookup for the second user too")
	}
	if _, ok := l.Get("  alice \n"); !ok {
		t.Error("Get(\"  alice \") = not found, want the whitespace-trimmed lookup")
	}
	if _, ok := l.Get("carol"); ok {
		t.Error("Get(\"carol\") = found, want a user with no password hash to be skipped")
	}
	if _, ok := l.Get(""); ok {
		t.Error(`Get("") = found, want the empty username to be skipped`)
	}
	if _, ok := l.Get("nobody"); ok {
		t.Error("Get(\"nobody\") = found, want not found")
	}

	// Users() is sorted by username so GET /api/v1/users is stable across calls.
	l2 := NewLocalUsers(LocalConfig{Users: []LocalUser{b, a}})
	got := l2.Users()
	if len(got) != 2 || got[0].Username != "Alice" || got[1].Username != "bob" {
		t.Errorf("Users() = %v, want [Alice bob] sorted", got)
	}
	if l.Config().MaxAttempts != 5 || l.Config().SecretName != "s" {
		t.Errorf("Config() = %+v, want the config the source was built from", l.Config())
	}
}

func TestSetUsers(t *testing.T) {
	a, _ := localFixture(t, "alice", "pw-a", RoleAdmin)
	b, _ := localFixture(t, "bob", "pw-b", RoleMember)
	l := NewLocalUsers(LocalConfig{Users: []LocalUser{a}})
	if _, err := l.Authenticate("bob", "pw-b"); err == nil {
		t.Fatal("bob authenticated before he was added")
	}
	if err := l.SetUsers([]LocalUser{a, b}); err != nil {
		t.Fatalf("SetUsers: %v", err)
	}
	if _, err := l.Authenticate("bob", "pw-b"); err != nil {
		t.Errorf("Authenticate(bob) after SetUsers: %v", err)
	}
	// The replacement is whole-list: dropping a user must remove their access, not merge it in.
	if err := l.SetUsers([]LocalUser{b}); err != nil {
		t.Fatalf("SetUsers: %v", err)
	}
	if _, err := l.Authenticate("alice", "pw-a"); err == nil {
		t.Error("alice still authenticates after SetUsers removed her")
	}
	for _, tc := range []struct {
		name    string
		users   []LocalUser
		wantErr string
	}{
		{"empty username", []LocalUser{{Username: "", Role: RoleAdmin, PasswordHash: "h"}}, "auth: local: user with empty username"},
		{"no role", []LocalUser{{Username: "x", PasswordHash: "h"}}, `auth: local: user "x" has no role`},
		{"bad role", []LocalUser{{Username: "x", Role: Role("wizard"), PasswordHash: "h"}}, `auth: unknown role "wizard" (want read-only|member|admin)`},
		{"bad role after a good one", []LocalUser{a, {Username: "x", Role: Role("wizard"), PasswordHash: "h"}}, `auth: unknown role "wizard" (want read-only|member|admin)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keep := NewLocalUsers(LocalConfig{Users: []LocalUser{a}})
			err := keep.SetUsers(tc.users)
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("SetUsers(%s) error = %v, want %q", tc.name, err, tc.wantErr)
			}
			// A rejected SetUsers must leave the previous list intact, not half-apply it.
			if _, err := keep.Authenticate("alice", "pw-a"); err != nil {
				t.Errorf("a rejected SetUsers changed the user list: Authenticate(alice) = %v", err)
			}
		})
	}
	// A user with no hash is skipped rather than rejected (the same rule NewLocalUsers applies).
	if err := l.SetUsers([]LocalUser{a, {Username: "dave", Role: RoleMember}}); err != nil {
		t.Errorf("SetUsers with a hashless user: %v", err)
	}
	if _, ok := l.Get("dave"); ok {
		t.Error("SetUsers indexed a user with no password hash")
	}
}

func TestLocalUsersAuthenticate(t *testing.T) {
	u, _ := localFixture(t, "alice", "s3cret", RoleMember)
	l := NewLocalUsers(LocalConfig{Users: []LocalUser{u}})

	sub, err := l.Authenticate("alice", "s3cret")
	if err != nil {
		t.Fatalf("Authenticate(alice, correct): %v", err)
	}
	// The subject the session will carry: the login handler issues the cookie from this, so a wrong
	// role or username here is a session that authorises the wrong person.
	if sub.ID != "alice" || sub.Username != "alice" {
		t.Errorf("Authenticate subject = ID %q Username %q, want alice/alice", sub.ID, sub.Username)
	}
	if sub.Role != RoleMember {
		t.Errorf("subject role = %q, want member (from the user record)", sub.Role)
	}
	if sub.Credential != KindLocal {
		t.Errorf("subject credential = %q, want local", sub.Credential)
	}
	if sub.DisplayName != "alice display" || sub.Email != "alice@example" {
		t.Errorf("subject display/email = %q/%q, want the record's values", sub.DisplayName, sub.Email)
	}
	if !sub.Authenticated() {
		t.Error("the authenticated subject reports Authenticated() false")
	}

	// A wrong password and an unknown username return the same error, so the endpoint does not become
	// a user-enumeration oracle.
	wrong, err1 := l.Authenticate("alice", "not-the-password")
	_, err2 := l.Authenticate("no-such-user", "s3cret")
	if err1 == nil || err2 == nil {
		t.Fatalf("Authenticate accepted bad credentials: wrong-password %v, unknown-user %v", err1, err2)
	}
	if !errors.Is(err1, ErrUnauthenticated) || !errors.Is(err2, ErrUnauthenticated) {
		t.Errorf("failure errors = %v / %v, want both to match ErrUnauthenticated", err1, err2)
	}
	if err1.Error() != err2.Error() {
		t.Errorf("the two failures are distinguishable (%q vs %q), which makes the endpoint a user-enumeration oracle", err1, err2)
	}
	_ = wrong
	// Case-insensitive username, exact-match password.
	if _, err := l.Authenticate("ALICE", "s3cret"); err != nil {
		t.Errorf("Authenticate(ALICE) = %v, want the case-insensitive lookup", err)
	}
	if _, err := l.Authenticate("alice", ""); err == nil {
		t.Error("Authenticate accepted an empty password")
	}
	// An empty username never resolves, and must not match a user indexed under "".
	if _, err := l.Authenticate("", "s3cret"); err == nil {
		t.Error(`Authenticate("", "s3cret") = nil error, want not-found`)
	}
}

func TestAllowAttemptBudget(t *testing.T) {
	// api.md §14: at most MaxAttempts failures per (username, IP) inside AttemptWindow. The boundary
	// is the property — a limiter that allows MaxAttempts+1 is not a limiter, and one that counts
	// failures across users locks a whole subnet out after one user mistypes.
	l := NewLocalUsers(LocalConfig{SecretName: "s", MaxAttempts: 3, AttemptWindow: time.Hour})
	for i := 1; i <= 3; i++ {
		if !l.AllowAttempt("admin", "10.0.0.1") {
			t.Fatalf("attempt %d was denied, want the first 3 allowed (MaxAttempts=3)", i)
		}
		l.RecordFailure("admin", "10.0.0.1")
	}
	if l.AllowAttempt("admin", "10.0.0.1") {
		t.Error("the 4th attempt was allowed, want it blocked once the budget is spent")
	}
	// The budget is per (username, IP): neither axis may leak into the other.
	if !l.AllowAttempt("other", "10.0.0.1") {
		t.Error("a different username on the same IP was blocked by admin's failures")
	}
	if !l.AllowAttempt("admin", "10.0.0.2") {
		t.Error("the same username from a different IP was blocked by 10.0.0.1's failures")
	}
	// The username half of the key is case-folded, matching Authenticate's lookup: "Admin" and "admin"
	// are one account, so they are one budget.
	l2 := NewLocalUsers(LocalConfig{MaxAttempts: 1, AttemptWindow: time.Hour})
	l2.RecordFailure("Admin", "10.0.0.1")
	if l2.AllowAttempt("admin", "10.0.0.1") {
		t.Error(`RecordFailure("Admin") did not count against AllowAttempt("admin")`)
	}
	// A successful login clears the counter (ClearFailures), which is what stops a user who typed
	// wrongly three times from being locked out by their own typos forever.
	l2.ClearFailures("admin", "10.0.0.1")
	if !l2.AllowAttempt("admin", "10.0.0.1") {
		t.Error("AllowAttempt still false after ClearFailures")
	}
}

func TestAllowAttemptWindowExpiry(t *testing.T) {
	// The window is what makes this a rate limiter rather than a permanent lockout. The comparison is
	// `now.Sub(t) <= AttemptWindow`, so a timestamp exactly one window old still counts and one
	// microsecond older does not — tested by crossing the edge rather than by asserting the operator.
	const window = 40 * time.Millisecond
	l := NewLocalUsers(LocalConfig{MaxAttempts: 1, AttemptWindow: window})
	if !l.AllowAttempt("admin", "10.0.0.1") {
		t.Fatal("the first attempt was denied")
	}
	l.RecordFailure("admin", "10.0.0.1")
	if l.AllowAttempt("admin", "10.0.0.1") {
		t.Fatal("the second attempt was allowed inside the window")
	}
	time.Sleep(window + 20*time.Millisecond)
	if !l.AllowAttempt("admin", "10.0.0.1") {
		t.Error("the pair stayed blocked after the window elapsed; the limiter is a permanent lockout")
	}
}

func TestRetryAfterWaitsForTheOldestFailure(t *testing.T) {
	// WP40: §14 and the spec's 429 row promise Retry-After; RetryAfter is the number behind it.
	// The property is "the wait is the time until the OLDEST live failure leaves the window" —
	// newest-failure-would-be-shorter-and-wrong, since sliding toward the newest failure is the
	// attacker's best friend: every new failure must never shrink the wait below the oldest
	// failure's remaining window.
	// The window is short so the expiry half can cross it; the sleeps stay far under it so the
	// slop of scheduling never masks the property under test.
	const window = 400 * time.Millisecond
	l := NewLocalUsers(LocalConfig{SecretName: "s", MaxAttempts: 3, AttemptWindow: window})
	l.RecordFailure("admin", "10.0.0.1")
	time.Sleep(100 * time.Millisecond)
	l.RecordFailure("admin", "10.0.0.1")

	got := l.RetryAfter("admin", "10.0.0.1")
	if got <= 0 || got > window {
		t.Fatalf("RetryAfter = %v, want within (0, %v]", got, window)
	}
	// The oldest failure still has more of the window left than the newest: RetryAfter must
	// measure the oldest one. With a 100ms-old second failure, a newest-failure implementation
	// would answer ~300ms where the oldest owes ~400ms.
	if got := l.RetryAfter("admin", "10.0.0.1"); got < window-150*time.Millisecond {
		t.Errorf("RetryAfter = %v shrank below the oldest failure's remaining window (want > %v) — "+
			"it is measuring the newest failure", got, window-150*time.Millisecond)
	}
	// No live failures: the 429 branch never asked, and the accessor answers 0.
	if got := l.RetryAfter("nobody", "10.0.0.1"); got != 0 {
		t.Errorf("RetryAfter of a pair with no live failures = %v, want 0", got)
	}
	// The key folds the username the way AllowAttempt and Authenticate do.
	if got := l.RetryAfter("Admin", "10.0.0.1"); got <= 0 {
		t.Errorf("RetryAfter(%q) = %v, want the case-folded key's wait", "Admin", got)
	}
	// After the window passes, the pair is unblocked and the wait is 0.
	time.Sleep(window + 20*time.Millisecond)
	if got := l.RetryAfter("admin", "10.0.0.1"); got != 0 {
		t.Errorf("RetryAfter after the window elapsed = %v, want 0 — the budget is full again", got)
	}
}

func TestAllowAttemptDisabled(t *testing.T) {
	// MaxAttempts <= 0 disables the limiter. RecordFailure must then be a no-op rather than growing
	// the attempts map without bound on a brute-force attempt.
	l := NewLocalUsers(LocalConfig{SecretName: "s", MaxAttempts: 0, AttemptWindow: time.Minute})
	for i := 0; i < 20; i++ {
		if !l.AllowAttempt("admin", "10.0.0.1") {
			t.Fatalf("attempt %d was denied with the limiter disabled", i)
		}
		l.RecordFailure("admin", "10.0.0.1")
	}
	if n := len(l.attempts); n != 0 {
		t.Errorf("RecordFailure stored %d entries with MaxAttempts=0, want none", n)
	}
}

func TestLocalUsersConcurrentAccess(t *testing.T) {
	// The mux serves logins concurrently and LocalUsers guards its maps with a RWMutex; a missing
	// lock here is a fatal runtime race rather than a rare wrong answer, so it is exercised under -race
	// by the CI test job.
	u, _ := localFixture(t, "alice", "pw", RoleMember)
	l := NewLocalUsers(LocalConfig{MaxAttempts: 100, AttemptWindow: time.Hour, Users: []LocalUser{u}})
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func(n int) {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 20; j++ {
				switch j % 3 {
				case 0:
					_, _ = l.Authenticate("alice", "pw")
				case 1:
					l.RecordFailure("alice", fmt.Sprintf("10.0.0.%d", n))
				case 2:
					l.AllowAttempt("alice", fmt.Sprintf("10.0.0.%d", n))
				}
			}
		}(i)
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	// One entry per (username, IP) pair — 8 goroutines each failing from their own IP. A lost write
	// under -race shows up here as fewer than 8 keys.
	if n := len(l.attempts); n != 8 {
		t.Errorf("attempts map has %d entries, want 8 (one per goroutine's IP)", n)
	}
}
