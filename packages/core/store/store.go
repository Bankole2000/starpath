// Package store connects to PostgreSQL, applies Starpath's migrations and runs work on
// behalf of an application under row-level security (docs/TECHNICAL.md, Domain and data
// model; ADR-007, ADR-010).
package store

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// AppRole is the database role that work on behalf of an application runs as. Row-level
// security restricts it to the rows of the application set by InApplication.
const AppRole = "starpath_app"

// ApplicationSetting is the transaction setting that holds the current application ID.
const ApplicationSetting = "starpath.application_id"

//go:embed migrations/*.sql
var embedded embed.FS

// Migrations returns the embedded migration files, named <version>_<name>.sql.
func Migrations() fs.FS {
	sub, err := fs.Sub(embedded, "migrations")
	if err != nil {
		panic(err) // the directory is embedded at build time
	}
	return sub
}

// Open connects a pool to databaseURL, with password when it is not "" (the URL never holds
// the password in the deployment bundle; it comes from STARPATH_DATABASE_PASSWORD_FILE).
// Errors are DATABASE_UNAVAILABLE and never contain the URL or the password.
func Open(ctx context.Context, databaseURL, password string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errs.New(gen.ErrDatabaseUnavailable, errs.WithMessage("The database URL is not valid."))
	}
	if password != "" {
		cfg.ConnConfig.Password = password
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errs.Wrap(gen.ErrDatabaseUnavailable, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, unavailable(ctx, err)
	}
	return pool, nil
}

// Migration is one applied or pending migration.
type Migration struct {
	Version int64  `json:"version"`
	Name    string `json:"name"`
}

// MigrateResult is what Migrate did: the migrations it applied (empty when the schema was
// already current) and the schema version afterwards.
type MigrateResult struct {
	Applied []Migration `json:"applied"`
	Version int64       `json:"version"`
}

// Migrate applies every pending migration. It is safe to run again (nothing is pending) and
// from several processes at once: a PostgreSQL advisory lock serializes them. Failures are
// MIGRATION_FAILED with the failing migration in details, or DATABASE_UNAVAILABLE.
func Migrate(ctx context.Context, pool *pgxpool.Pool) (MigrateResult, error) {
	provider, closeDB, err := newProvider(pool)
	if err != nil {
		return MigrateResult{}, err
	}
	defer closeDB()
	results, err := provider.Up(ctx)
	out := MigrateResult{Applied: []Migration{}}
	for _, r := range results {
		if r.Error == nil && r.Source != nil {
			out.Applied = append(out.Applied, Migration{Version: r.Source.Version, Name: name(r.Source.Path)})
		}
	}
	if err != nil {
		var partial *goose.PartialError
		if errors.As(err, &partial) && partial.Failed != nil && partial.Failed.Source != nil {
			return out, errs.Wrap(gen.ErrMigrationFailed, partial.Err,
				errs.WithDetail("version", partial.Failed.Source.Version),
				errs.WithDetail("migration", name(partial.Failed.Source.Path)))
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return out, errs.From(ctxErr)
		}
		return out, errs.Wrap(gen.ErrMigrationFailed, err)
	}
	if out.Version, err = provider.GetDBVersion(ctx); err != nil {
		return out, unavailable(ctx, err)
	}
	return out, nil
}

// Pending lists the migrations not yet applied.
func Pending(ctx context.Context, pool *pgxpool.Pool) ([]Migration, error) {
	provider, closeDB, err := newProvider(pool)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	statuses, err := provider.Status(ctx)
	if err != nil {
		return nil, unavailable(ctx, err)
	}
	out := []Migration{}
	for _, s := range statuses {
		if s.State == goose.StatePending {
			out = append(out, Migration{Version: s.Source.Version, Name: name(s.Source.Path)})
		}
	}
	return out, nil
}

func newProvider(pool *pgxpool.Pool) (*goose.Provider, func(), error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, nil, errs.Wrap(gen.ErrInternal, err)
	}
	db := stdlib.OpenDBFromPool(pool)
	provider, err := goose.NewProvider(goose.DialectPostgres, db, Migrations(), goose.WithSessionLocker(locker))
	if err != nil {
		_ = db.Close()
		return nil, nil, errs.Wrap(gen.ErrInternal, err)
	}
	return provider, func() { _ = db.Close() }, nil
}

var migrationName = regexp.MustCompile(`^\d+_(.+)\.sql$`)

func name(path string) string {
	if m := migrationName.FindStringSubmatch(path); m != nil {
		return m[1]
	}
	return path
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// InApplication runs fn in one transaction as AppRole with the application set to
// applicationID, so row-level security limits fn to that application's rows. The
// transaction commits when fn returns nil and rolls back otherwise. Both settings are local
// to the transaction, so the pooled connection is clean afterwards.
func InApplication(ctx context.Context, pool *pgxpool.Pool, applicationID string, fn func(pgx.Tx) error) error {
	if !uuidPattern.MatchString(applicationID) {
		return errs.New(gen.ErrInternal, errs.WithMessage("The application ID is not a UUID."))
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+AppRole); err != nil {
			return unavailable(ctx, err)
		}
		if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", ApplicationSetting, applicationID); err != nil {
			return unavailable(ctx, err)
		}
		return fn(tx)
	})
}

// unavailable reports a database error as DATABASE_UNAVAILABLE (or TIMEOUT and INTERRUPTED
// when the context ended). The cause is kept for logs and never shown.
func unavailable(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return errs.Wrap(gen.ErrDatabaseUnavailable, err)
}
