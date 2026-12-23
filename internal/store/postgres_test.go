package store

// postgres_test.go — the untagged third of M7's test split. postgres.go's round-trip tests need
// a server and live behind the integration tag in postgres_integration_test.go; what stays here
// is the one test that needs none: the DSN is parsed before anything dials, so a malformed DSN
// fails OpenPostgres on a machine with no Postgres at all.
//
// The file exists because of the shape OpenDB chose. sql.Open("pgx", dsn) is the one-liner, but
// it stores the DSN and defers parsing to the first connection — a typo in the manifest's secret
// surfaces as a CrashLoop-backoff's first *query* failure, wrapped three layers deep. The
// pgconn.ParseConfig → stdlib.OpenDB(*cc) pair parses at the call that builds the connection, so
// the failure names the DSN. This test is what says the pattern was chosen for its reason and not
// just named: the bad-DSN rows below must fail at OpenPostgres with no server listening.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestOpenPostgresBadDSN(t *testing.T) {
	cases := []struct {
		name string
		url  string
		// want in the error message names which side failed: the parse, or the dial the
		// schema apply had to make.
		want string
	}{
		{
			name: "not a DSN at all",
			url:  "://not-a-dsn",
			want: "parse postgres url",
		},
		{
			name: "an unknown sslmode",
			url:  "postgres://cmxweb@localhost/db?sslmode=bogus",
			want: "parse postgres url",
		},
		{
			// A DSN that parses perfectly and points at nothing: OpenDB is lazy, so the
			// failure arrives at the schema apply, still without a server.
			name: "a host that does not resolve",
			url:  "postgres://cmxweb@db-that-does-not-resolve.invalid/cmxweb_test",
			want: "apply postgres schema",
		},
		{
			// The classic closed port: nothing listens, nothing resolves ambiguously, and
			// the connect refusal arrives without root and without a firewall.
			name: "a closed port",
			url:  "postgres://cmxweb@127.0.0.1:1/cmxweb_test",
			want: "apply postgres schema",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := OpenPostgres(context.Background(), Config{Driver: DriverPostgres, URL: tc.url})
			if st != nil {
				// OpenPostgres closed its own pool on the schema-apply failure; Close is
				// idempotent for database/sql, but keep the assertion first so the error
				// message names what came back.
				t.Errorf("OpenPostgres(%q) = %v, want nil store", tc.url, st)
				_ = st.Close()
			}
			if err == nil {
				t.Fatalf("OpenPostgres(%q) = %v, want an error", tc.url, st)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("OpenPostgres(%q) err = %v, want it to mention %q", tc.url, err, tc.want)
			}
			// Neither row is a config rejection: Validate passed both (a DSN is present),
			// so the failure is the driver's, not the config's.
			if errors.Is(err, ErrInvalidConfig) {
				t.Errorf("OpenPostgres(%q) err wraps ErrInvalidConfig — a DSN-bearing config must fail at parse or schema time, not at Validate", tc.url)
			}
		})
	}
}
