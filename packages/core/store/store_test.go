package store_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

const (
	appA = "00000000-0000-4000-8000-00000000000a"
	appB = "00000000-0000-4000-8000-00000000000b"
)

func TestMigrationFilesAreNamedForGoose(t *testing.T) {
	entries, err := fs.ReadDir(store.Migrations(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no migrations embedded")
	}
	valid := regexp.MustCompile(`^\d{5}_[a-z0-9_]+\.sql$`)
	for _, e := range entries {
		if !valid.MatchString(e.Name()) {
			t.Errorf("migration %q is not named NNNNN_name.sql", e.Name())
		}
	}
}

func TestInApplicationRejectsAnIDThatIsNotAUUID(t *testing.T) {
	err := store.InApplication(context.Background(), nil, "x'; DROP TABLE agents; --", func(pgx.Tx) error {
		t.Fatal("fn must not run")
		return nil
	})
	if !errs.Is(err, gen.ErrInternal) {
		t.Fatalf("want INTERNAL, got %v", err)
	}
}

func TestOpenNeverShowsTheURLOrPassword(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const password = "s3cret-password-value"
	// A port nothing listens on, so the connection is refused.
	_, err := store.Open(ctx, "postgres://starpath@127.0.0.1:1/starpath?sslmode=disable&connect_timeout=2", password)
	if !errs.Is(err, gen.ErrDatabaseUnavailable) {
		t.Fatalf("want DATABASE_UNAVAILABLE, got %v", err)
	}
	body := errs.Body(err)
	text := body.Error.Message
	for k, v := range body.Error.Details {
		text += k + " " + strings.TrimSpace(strings.ReplaceAll(fmtAny(v), "\n", " "))
	}
	if strings.Contains(text, password) || strings.Contains(text, "127.0.0.1:1") {
		t.Fatalf("error body leaks connection details: %+v", body)
	}

	if _, err := store.Open(ctx, "::not a url::", password); !errs.Is(err, gen.ErrDatabaseUnavailable) {
		t.Fatalf("want DATABASE_UNAVAILABLE for a bad URL, got %v", err)
	}
}

func TestMigrateAppliesToAnEmptyDatabaseAndIsIdempotent(t *testing.T) {
	ctx, pool := freshDatabase(t)

	pending, err := store.Pending(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) == 0 {
		t.Fatal("an empty database should have pending migrations")
	}

	first, err := store.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if len(first.Applied) != len(pending) || first.Applied[0].Name != "initial_schema" || first.Version != pending[len(pending)-1].Version {
		t.Fatalf("first run applied %+v (version %d), want %+v", first.Applied, first.Version, pending)
	}

	second, err := store.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(second.Applied) != 0 || second.Version != first.Version {
		t.Fatalf("second run should apply nothing, got %+v", second)
	}
	if pending, err = store.Pending(ctx, pool); err != nil || len(pending) != 0 {
		t.Fatalf("after migrating, pending = %+v, %v", pending, err)
	}

	var postgis string
	if err := pool.QueryRow(ctx, "SELECT extversion FROM pg_extension WHERE extname = 'postgis'").Scan(&postgis); err != nil {
		t.Fatalf("postgis extension: %v", err)
	}
	for _, table := range []string{"dataset_versions", "applications", "agents", "credentials", "audit_records"} {
		var rls bool
		if err := pool.QueryRow(ctx, "SELECT relrowsecurity FROM pg_class WHERE oid = $1::regclass", table).Scan(&rls); err != nil {
			t.Fatalf("table %s: %v", table, err)
		}
		if want := table != "dataset_versions"; rls != want {
			t.Errorf("table %s: row-level security = %v, want %v", table, rls, want)
		}
	}
}

func TestConcurrentMigrationsDoNotConflict(t *testing.T) {
	ctx, pool := freshDatabase(t)
	var wg sync.WaitGroup
	results := make([]store.MigrateResult, 3)
	errsOut := make([]error, 3)
	for i := range results {
		wg.Go(func() { results[i], errsOut[i] = store.Migrate(ctx, pool) })
	}
	wg.Wait()
	applied := 0
	for i, err := range errsOut {
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		applied += len(results[i].Applied)
	}
	files, err := fs.ReadDir(store.Migrations(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if applied != len(files) {
		t.Fatalf("%d migrations ran, want each of the %d once", applied, len(files))
	}
}

func TestEachApplicationSeesOnlyItsOwnRows(t *testing.T) {
	ctx, pool := migrated(t)
	seed(t, ctx, pool)

	for _, tc := range []struct{ app, other string }{{appA, appB}, {appB, appA}} {
		err := store.InApplication(ctx, pool, tc.app, func(tx pgx.Tx) error {
			for _, q := range []struct{ table, sql string }{
				{"applications", "SELECT id::text FROM applications"},
				{"agents", "SELECT owner_application_id::text FROM agents"},
				{"credentials", "SELECT CASE principal_type WHEN 'application' THEN principal_id::text ELSE (SELECT owner_application_id::text FROM agents a WHERE a.id = c.principal_id) END FROM credentials c"},
				{"audit_records", "SELECT application_id::text FROM audit_records"},
				{"approval_requests", "SELECT application_id::text FROM approval_requests"},
			} {
				owners := strings1(t, ctx, tx, q.sql)
				if len(owners) == 0 {
					t.Errorf("%s: application %s sees none of its own rows", q.table, tc.app)
				}
				for _, o := range owners {
					if o != tc.app {
						t.Errorf("%s: application %s sees a row of %s", q.table, tc.app, o)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// Without an application set, the role sees no application-owned rows.
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+store.AppRole); err != nil {
			return err
		}
		for _, table := range []string{"applications", "agents", "credentials", "audit_records", "approval_requests"} {
			var n int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				return err
			}
			if n != 0 {
				t.Errorf("%s: %d rows visible with no application set", table, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The setting doesn't outlive the transaction on the pooled connection.
	var setting string
	if err := pool.QueryRow(ctx, "SELECT coalesce(current_setting($1, true), '')", store.ApplicationSetting).Scan(&setting); err != nil {
		t.Fatal(err)
	}
	if setting != "" {
		t.Errorf("the application setting leaked out of the transaction: %q", setting)
	}
}

func TestAnApplicationCannotWriteRowsForAnother(t *testing.T) {
	ctx, pool := migrated(t)
	seed(t, ctx, pool)

	err := store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO agents (id, name, owner_application_id) VALUES (gen_random_uuid(), 'sneaky', $1)", appB)
		return err
	})
	wantSQLState(t, err, "42501") // new row violates row-level security policy

	err = store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE agents SET name = 'renamed' WHERE owner_application_id = $1", appB)
		if err == nil && tag.RowsAffected() != 0 {
			t.Errorf("application A updated %d agents of application B", tag.RowsAffected())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheApplicationRoleCannotForgeOrRewriteApprovalRequests(t *testing.T) {
	ctx, pool := migrated(t)
	seed(t, ctx, pool)

	// A request for another application violates row-level security.
	err := store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO approval_requests (id, requested_by_type, requested_by_id, application_id, action, target, operation, expires_at)
			VALUES ('apr_00000000000000ff', 'application', $1::text, $1::uuid, 'credentials.revoke', 'credential:x', '{}', now() + interval '1 day')`, appB)
		return err
	})
	wantSQLState(t, err, "42501")

	// What a request asks for, and the request itself, can't be changed or removed.
	for _, stmt := range []string{
		"UPDATE approval_requests SET operation = '{\"params\": {}}'",
		"UPDATE approval_requests SET action = 'agents.update'",
		"UPDATE approval_requests SET expires_at = now() + interval '1 year'",
		"UPDATE approval_requests SET requested_by_id = 'someone-else'",
		"DELETE FROM approval_requests",
	} {
		err := store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, stmt)
			return err
		})
		wantSQLState(t, err, "42501") // permission denied
	}

	// Another application's request is invisible to a decision's update.
	err = store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE approval_requests SET status = 'declined', decided_by_type = 'operator', decided_by_id = 'x', decided_at = now() WHERE application_id = $1", appB)
		if err == nil && tag.RowsAffected() != 0 {
			t.Errorf("application A decided %d requests of application B", tag.RowsAffected())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAuditRecordsAreAppendOnlyForTheApplicationRole(t *testing.T) {
	ctx, pool := migrated(t)
	seed(t, ctx, pool)

	insert := "INSERT INTO audit_records (principal_type, principal_id, interface, action, result, application_id) VALUES ('application', $1::text, 'test', 'test.append', 'ok', $1::text::uuid)"
	if err := store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, insert, appA)
		return err
	}); err != nil {
		t.Fatalf("INSERT of an own audit record: %v", err)
	}
	wantSQLState(t, store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, insert, appB)
		return err
	}), "42501")

	for _, stmt := range []string{
		"UPDATE audit_records SET result = 'tampered'",
		"DELETE FROM audit_records",
		"TRUNCATE audit_records",
	} {
		err := store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, stmt)
			return err
		})
		wantSQLState(t, err, "42501") // permission denied
	}

	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_records WHERE result = 'tampered'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("audit records changed: %d, %v", n, err)
	}
}

func TestDatasetVersionsAreImmutableAndReadOnlyForApplications(t *testing.T) {
	ctx, pool := migrated(t)
	sha := strings.Repeat("ab", 32)
	if _, err := pool.Exec(ctx, `INSERT INTO dataset_versions (id, region, source_url, sha256, size_bytes, licence, bbox, validation, status)
		VALUES ($1, 'synthetic', NULL, $2, 1024, 'CC0-1.0', ST_MakeEnvelope(3.0, 6.0, 3.1, 6.1, 4326), '{"ok": true}', 'imported')`,
		"ds_"+sha[:12], sha); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE dataset_versions SET licence = 'changed'"); err == nil {
		t.Error("changing a dataset version's licence should fail")
	}
	if _, err := pool.Exec(ctx, "UPDATE dataset_versions SET bbox = ST_MakeEnvelope(0, 0, 1, 1, 4326)"); err == nil {
		t.Error("changing a dataset version's bounding box should fail")
	}
	if _, err := pool.Exec(ctx, "UPDATE dataset_versions SET status = 'published'"); err != nil {
		t.Errorf("changing the status should be allowed: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO dataset_versions (id, sha256, size_bytes, licence, validation, status)
		VALUES ('ds_000000000000', $1, 1, 'x', '{}', 'imported')`, strings.Repeat("cd", 32)); err == nil {
		t.Error("an id that doesn't match the checksum should be rejected")
	}

	err := store.InApplication(ctx, pool, appA, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM dataset_versions").Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			t.Errorf("applications should read dataset versions, saw %d", n)
		}
		_, err := tx.Exec(ctx, "DELETE FROM dataset_versions")
		return err
	})
	wantSQLState(t, err, "42501")
}

// ---------- helpers ----------

// freshDatabase creates an empty database on the test server (STARPATH_TEST_DATABASE_URL)
// and drops it when the test ends. It skips the test when the variable is unset.
func freshDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	adminURL := os.Getenv("STARPATH_TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("STARPATH_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to the test server: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "starpath_test_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	pool, err := store.Open(ctx, u.String(), "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return ctx, pool
}

func migrated(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx, pool := freshDatabase(t)
	if _, err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return ctx, pool
}

// seed writes, as the migration owner, one application of each kind of row for appA and appB.
func seed(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	for i, app := range []string{appA, appB} {
		stmts := []string{
			"INSERT INTO applications (id, name) VALUES ($1::text::uuid, 'app-' || $1::text)",
			"INSERT INTO agents (id, name, owner_application_id) VALUES (gen_random_uuid(), 'agent-' || $1::text, $1::text::uuid)",
			"INSERT INTO credentials (id, principal_type, principal_id, prefix, secret_hash) VALUES (gen_random_uuid(), 'application', $1::text::uuid, 'sp_app_' || left($1::text, 8) || right($1::text, 1), 'hash')",
			"INSERT INTO credentials (id, principal_type, principal_id, prefix, secret_hash) SELECT gen_random_uuid(), 'agent', id, 'sp_agt_' || right($1::text, 1), 'hash' FROM agents WHERE owner_application_id = $1::text::uuid",
			"INSERT INTO audit_records (principal_type, principal_id, interface, action, result, application_id) VALUES ('application', $1::text, 'test', 'seed', 'ok', $1::text::uuid)",
			"INSERT INTO approval_requests (id, requested_by_type, requested_by_id, application_id, action, target, operation, expires_at) VALUES ('apr_' || left(md5($1::text), 16), 'application', $1::text, $1::text::uuid, 'credentials.revoke', 'credential:x', '{}', now() + interval '1 day')",
		}
		for _, s := range stmts {
			if _, err := pool.Exec(ctx, s, app); err != nil {
				t.Fatalf("seed application %d: %s: %v", i, s, err)
			}
		}
	}
	// An operator credential and an agent without an application: no application sees them.
	if _, err := pool.Exec(ctx, "INSERT INTO credentials (id, principal_type, principal_id, prefix, secret_hash) VALUES (gen_random_uuid(), 'operator', gen_random_uuid(), 'sp_op_1', 'hash')"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO agents (id, name) VALUES (gen_random_uuid(), 'operator-agent')"); err != nil {
		t.Fatal(err)
	}
}

func strings1(t *testing.T, ctx context.Context, tx pgx.Tx, sql string) []string {
	t.Helper()
	rows, err := tx.Query(ctx, sql)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func wantSQLState(t *testing.T, err error, code string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("want SQLSTATE %s, got %v", code, err)
	}
	if pgErr.Code != code {
		t.Fatalf("want SQLSTATE %s, got %s (%s)", code, pgErr.Code, pgErr.Message)
	}
}

func fmtAny(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
