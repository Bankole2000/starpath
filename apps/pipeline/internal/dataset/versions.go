package dataset

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Versions reads and records rows of dataset_versions (packages/core/store migrations).
type Versions struct {
	DB *pgxpool.Pool
}

const selectVersion = `SELECT id, COALESCE(region, ''), COALESCE(source_url, ''), sha256, size_bytes, licence,
	COALESCE(ST_XMin(bbox), 0), COALESCE(ST_YMin(bbox), 0), COALESCE(ST_XMax(bbox), 0), COALESCE(ST_YMax(bbox), 0),
	imported_at, validation
	FROM dataset_versions`

// List returns every version, newest import first.
func (v *Versions) List(ctx context.Context) ([]gen.DatasetVersion, error) {
	rows, err := v.DB.Query(ctx, selectVersion+` ORDER BY imported_at DESC, id`)
	if err != nil {
		return nil, dbError(ctx, err)
	}
	out, err := pgx.CollectRows(rows, scanVersion)
	if err != nil {
		return nil, dbError(ctx, err)
	}
	if out == nil {
		out = []gen.DatasetVersion{}
	}
	return out, nil
}

// Get returns one version, or DATASET_NOT_FOUND.
func (v *Versions) Get(ctx context.Context, id string) (gen.DatasetVersion, error) {
	return v.one(ctx, selectVersion+` WHERE id = $1`, id)
}

// BySHA256 returns the version of a file, or DATASET_NOT_FOUND.
func (v *Versions) BySHA256(ctx context.Context, sha string) (gen.DatasetVersion, error) {
	return v.one(ctx, selectVersion+` WHERE sha256 = $1`, sha)
}

func (v *Versions) one(ctx context.Context, query string, arg string) (gen.DatasetVersion, error) {
	rows, err := v.DB.Query(ctx, query, arg)
	if err != nil {
		return gen.DatasetVersion{}, dbError(ctx, err)
	}
	dv, err := pgx.CollectExactlyOneRow(rows, scanVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return gen.DatasetVersion{}, errs.New(gen.ErrDatasetNotFound, errs.WithDetail("id", arg))
	}
	if err != nil {
		return gen.DatasetVersion{}, dbError(ctx, err)
	}
	return dv, nil
}

// errDuplicate means the row exists already (the same file was imported concurrently).
var errDuplicate = errors.New("dataset version exists")

// Insert records a version in one transaction and returns it as stored (importedAt is the
// database's clock). It returns errDuplicate when the file's row already exists.
func (v *Versions) Insert(ctx context.Context, dv gen.DatasetVersion) (gen.DatasetVersion, error) {
	validation, err := json.Marshal(dv.Validation)
	if err != nil {
		return gen.DatasetVersion{}, errs.Wrap(gen.ErrInternal, err)
	}
	var source *string
	if dv.SourceURL != "" {
		source = &dv.SourceURL
	}
	var stored gen.DatasetVersion
	err = pgx.BeginFunc(ctx, v.DB, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO dataset_versions
			(id, region, source_url, sha256, size_bytes, licence, bbox, validation, status)
			VALUES ($1, $2, $3, $4, $5, $6, ST_MakeEnvelope($7, $8, $9, $10, 4326), $11, 'imported')`,
			dv.ID, dv.Region, source, dv.Sha256, int64(dv.SizeBytes), dv.Licence,
			dv.Bbox[0], dv.Bbox[1], dv.Bbox[2], dv.Bbox[3], validation)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, selectVersion+` WHERE id = $1`, dv.ID)
		if err != nil {
			return err
		}
		stored, err = pgx.CollectExactlyOneRow(rows, scanVersion)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return gen.DatasetVersion{}, errDuplicate
	}
	if err != nil {
		return gen.DatasetVersion{}, dbError(ctx, err)
	}
	return stored, nil
}

func scanVersion(row pgx.CollectableRow) (gen.DatasetVersion, error) {
	var dv gen.DatasetVersion
	var size int64
	var validation []byte
	dv.Bbox = make([]float64, 4)
	err := row.Scan(&dv.ID, &dv.Region, &dv.SourceURL, &dv.Sha256, &size, &dv.Licence,
		&dv.Bbox[0], &dv.Bbox[1], &dv.Bbox[2], &dv.Bbox[3], &dv.ImportedAt, &validation)
	if err != nil {
		return dv, err
	}
	dv.SizeBytes = int(size)
	dv.ImportedAt = dv.ImportedAt.UTC()
	if err := json.Unmarshal(validation, &dv.Validation); err != nil {
		return dv, err
	}
	if dv.Validation.Problems == nil {
		dv.Validation.Problems = []gen.DatasetProblem{}
	}
	return dv, nil
}

func dbError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return errs.Wrap(gen.ErrDatabaseUnavailable, err)
}
