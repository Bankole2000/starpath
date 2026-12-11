// Package dataset imports OSM extracts as immutable, content-addressed dataset versions
// (FR-003, ADR-008): download with resume, checksum verification, PBF validation, then the
// verified file moved into <dataDir>/sources/<id>.osm.pbf and its row inserted. A failed
// import leaves no row and no stored file; only an interrupted download keeps its partial
// file, under sources/.partial, for the next run to resume.
package dataset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/apps/pipeline/internal/synth"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// DefaultLicence is the licence of OpenStreetMap extracts.
const DefaultLicence = "ODbL-1.0"

// checksumLimit bounds the size of a checksum file.
const checksumLimit = 64 << 10

// Importer imports and checks dataset versions.
type Importer struct {
	Versions *Versions
	DataDir  string
	Download Downloader
	// DownloadTimeout bounds fetching the checksum and the extract (DATASET_DOWNLOAD_TIMEOUT).
	DownloadTimeout time.Duration
	// Inspect reads a PBF file; use Isolated in a server process.
	Inspect Inspector
	Log     *slog.Logger
}

// Source says what to import from a URL.
type Source struct {
	URL         string
	ChecksumURL string
	Region      string // default: the file name without .osm.pbf
	Licence     string // default: DefaultLicence
}

// Options change how an import treats a version that exists already.
type Options struct {
	// IfAbsent returns an existing version instead of DATASET_ALREADY_IMPORTED.
	IfAbsent bool
}

var idPattern = regexp.MustCompile(`^ds_[0-9a-f]{12}$`)

// SourcesDir is where stored files live.
func (im *Importer) SourcesDir() string { return filepath.Join(im.DataDir, "sources") }

func (im *Importer) partialDir() string { return filepath.Join(im.SourcesDir(), ".partial") }

// StoredPath is the stored file of a version.
func (im *Importer) StoredPath(id string) string {
	return filepath.Join(im.SourcesDir(), id+".osm.pbf")
}

// ImportURL downloads, verifies and records an extract.
func (im *Importer) ImportURL(ctx context.Context, src Source, opts Options) (gen.DatasetVersion, error) {
	if err := checkURL("--source-url", src.URL); err != nil {
		return gen.DatasetVersion{}, err
	}
	if err := checkURL("--checksum-url", src.ChecksumURL); err != nil {
		return gen.DatasetVersion{}, err
	}
	if src.Region == "" {
		src.Region = regionFromURL(src.URL)
	}
	if src.Licence == "" {
		src.Licence = DefaultLicence
	}
	if err := os.MkdirAll(im.partialDir(), 0o750); err != nil {
		return gen.DatasetVersion{}, errs.Wrap(gen.ErrInternal, err)
	}

	dctx, cancel := context.WithTimeout(ctx, im.DownloadTimeout)
	defer cancel()
	raw, err := im.Download.FetchSmall(dctx, src.ChecksumURL, checksumLimit)
	if err != nil {
		return gen.DatasetVersion{}, err
	}
	want, err := ParseChecksum(raw)
	if err != nil {
		return gen.DatasetVersion{}, errs.Wrap(gen.ErrDatasetDownloadFailed, err,
			errs.WithMessage("The checksum file at %s is not a SHA-256 or MD5 checksum.", Redact(src.ChecksumURL)))
	}
	// A SHA-256 names the version before anything is downloaded: don't fetch it twice.
	if want.Algorithm == "sha256" {
		if existing, err := im.Versions.BySHA256(ctx, want.Hex); err == nil {
			return im.alreadyImported(existing, opts)
		} else if !errs.Is(err, gen.ErrDatasetNotFound) {
			return gen.DatasetVersion{}, err
		}
	}

	part := filepath.Join(im.partialDir(), urlKey(src.URL)+".osm.pbf.part")
	im.log().InfoContext(ctx, "downloading dataset", "url", Redact(src.URL))
	if err := im.Download.Fetch(dctx, src.URL, part); err != nil {
		if errs.Is(err, gen.ErrTimeout) {
			return gen.DatasetVersion{}, errs.Wrap(gen.ErrTimeout, err,
				errs.WithMessage("The download did not finish within %s.", im.DownloadTimeout),
				errs.WithHint("Run the import again to resume it, or raise STARPATH_DATASET_DOWNLOAD_TIMEOUT."))
		}
		return gen.DatasetVersion{}, err
	}
	return im.record(ctx, part, want, gen.DatasetVersion{SourceURL: src.URL, Region: src.Region, Licence: src.Licence}, opts)
}

// ImportSynthetic records the bundled synthetic dataset (TASK-008), offline.
func (im *Importer) ImportSynthetic(ctx context.Context, opts Options) (gen.DatasetVersion, error) {
	file := synth.PBF()
	if err := os.MkdirAll(im.partialDir(), 0o750); err != nil {
		return gen.DatasetVersion{}, errs.Wrap(gen.ErrInternal, err)
	}
	part := filepath.Join(im.partialDir(), "synthetic.osm.pbf.part")
	if err := os.WriteFile(part, file, 0o600); err != nil {
		return gen.DatasetVersion{}, errs.Wrap(gen.ErrInternal, err)
	}
	want := Checksum{Algorithm: "sha256", Hex: synth.SHA256(file)}
	meta := gen.DatasetVersion{
		SourceURL: "synthetic:" + strings.TrimSuffix(synth.FileName, ".osm.pbf"),
		Region:    synth.Region,
		Licence:   synth.Licence,
	}
	return im.record(ctx, part, want, meta, opts)
}

// record verifies a complete download and stores it. Every failure removes part.
func (im *Importer) record(ctx context.Context, part string, want Checksum, meta gen.DatasetVersion, opts Options) (gen.DatasetVersion, error) {
	discard := func() {
		_ = os.Remove(part)
		_ = os.Remove(part + ".meta")
	}
	sums, err := HashFile(ctx, part)
	if err != nil {
		discard()
		return gen.DatasetVersion{}, fileError(ctx, err)
	}
	if got := sums.Of(want.Algorithm); got != want.Hex {
		discard()
		return gen.DatasetVersion{}, errs.New(gen.ErrDatasetChecksumMismatch,
			errs.WithDetail("algorithm", want.Algorithm),
			errs.WithDetail("expected", want.Hex),
			errs.WithDetail("actual", got))
	}
	if sums.Size == 0 {
		discard()
		return gen.DatasetVersion{}, errs.New(gen.ErrDatasetEmpty, errs.WithMessage("The dataset file is empty."))
	}
	validation, bbox, err := im.validate(ctx, part)
	if err != nil {
		discard()
		return gen.DatasetVersion{}, err
	}

	id := "ds_" + sums.SHA256[:12]
	if existing, err := im.Versions.BySHA256(ctx, sums.SHA256); err == nil {
		discard()
		return im.alreadyImported(existing, opts)
	} else if !errs.Is(err, gen.ErrDatasetNotFound) {
		discard()
		return gen.DatasetVersion{}, err
	}

	stored := im.StoredPath(id)
	if err := moveIntoPlace(part, stored); err != nil {
		discard()
		return gen.DatasetVersion{}, errs.Wrap(gen.ErrInternal, err)
	}
	_ = os.Remove(part + ".meta")
	meta.ID, meta.Sha256, meta.SizeBytes = id, sums.SHA256, int(sums.Size)
	meta.Bbox, meta.Validation = bbox[:], validation
	dv, err := im.Versions.Insert(ctx, meta)
	if errors.Is(err, errDuplicate) {
		// Imported concurrently by another run: its file is the same bytes at the same path.
		existing, gerr := im.Versions.BySHA256(ctx, sums.SHA256)
		if gerr != nil {
			return gen.DatasetVersion{}, gerr
		}
		return im.alreadyImported(existing, opts)
	}
	if err != nil {
		_ = os.Remove(stored)
		return gen.DatasetVersion{}, err
	}
	im.log().InfoContext(ctx, "dataset version imported", "id", dv.ID, "size_bytes", dv.SizeBytes,
		"nodes", validation.Nodes, "ways", validation.Ways, "relations", validation.Relations)
	return dv, nil
}

// validate reads the file as PBF. Unreadable files are DATASET_INVALID, files without map
// data DATASET_EMPTY.
func (im *Importer) validate(ctx context.Context, file string) (gen.DatasetValidation, [4]float64, error) {
	st, err := im.Inspect(ctx, file)
	if err != nil {
		return gen.DatasetValidation{}, [4]float64{}, err
	}
	v := gen.DatasetValidation{Ok: true, Nodes: st.Nodes, Ways: st.Ways, Relations: st.Relations, Problems: st.Problems}
	if v.Problems == nil {
		v.Problems = []gen.DatasetProblem{}
	}
	switch {
	case st.Nodes+st.Ways+st.Relations == 0:
		return v, st.BBox, errs.New(gen.ErrDatasetEmpty, errs.WithDetail("validation", v))
	case st.Nodes == 0:
		return v, st.BBox, errs.New(gen.ErrDatasetInvalid,
			errs.WithMessage("The dataset has ways or relations but no nodes, so it has no location."),
			errs.WithDetail("validation", v))
	case len(st.Problems) > 0:
		v.Ok = false
		return v, st.BBox, errs.New(gen.ErrDatasetInvalid, errs.WithDetail("validation", v))
	}
	return v, st.BBox, nil
}

// Check verifies a stored version again (`data validate`): its file against the recorded
// SHA-256, then as PBF. It returns the check, with the error that sets the exit code when
// the check fails; a missing version or file is DATASET_NOT_FOUND, with no check.
func (im *Importer) Check(ctx context.Context, id string) (gen.DatasetCheck, error) {
	if !idPattern.MatchString(id) {
		return gen.DatasetCheck{}, errs.New(gen.ErrDatasetNotFound, errs.WithDetail("id", id))
	}
	dv, err := im.Versions.Get(ctx, id)
	if err != nil {
		return gen.DatasetCheck{}, err
	}
	file := im.StoredPath(id)
	sums, err := HashFile(ctx, file)
	if errors.Is(err, os.ErrNotExist) {
		return gen.DatasetCheck{}, errs.New(gen.ErrDatasetNotFound,
			errs.WithMessage("The stored file of dataset version %s is missing.", id),
			errs.WithHint("The version can't be used. Import the dataset again into a fresh data directory, or restore the file from a backup."),
			errs.WithDetail("id", id))
	}
	if err != nil {
		return gen.DatasetCheck{}, fileError(ctx, err)
	}
	check := gen.DatasetCheck{ID: id, Sha256: sums.SHA256, SizeBytes: int(sums.Size)}
	if sums.SHA256 != dv.Sha256 {
		check.Validation = gen.DatasetValidation{Problems: []gen.DatasetProblem{{
			Code:    string(gen.ErrDatasetChecksumMismatch),
			Message: fmt.Sprintf("the stored file's SHA-256 is %s; %s was recorded at import", sums.SHA256, dv.Sha256),
		}}}
		return check, errs.New(gen.ErrDatasetChecksumMismatch,
			errs.WithMessage("The stored file of dataset version %s has changed since it was imported.", id),
			errs.WithHint("Treat the version as corrupted: restore the file from a backup or import the dataset again."),
			errs.WithDetail("id", id), errs.WithDetail("expected", dv.Sha256), errs.WithDetail("actual", sums.SHA256))
	}
	v, _, err := im.validate(ctx, file)
	if err != nil {
		e := errs.From(err)
		if v.Problems == nil {
			v.Problems = []gen.DatasetProblem{}
		}
		v.Ok = false
		if len(v.Problems) == 0 {
			v.Problems = append(v.Problems, gen.DatasetProblem{Code: string(e.Code), Message: e.Message})
		}
		check.Validation = v
		return check, err
	}
	check.Ok, check.Validation = true, v
	return check, nil
}

func (im *Importer) alreadyImported(existing gen.DatasetVersion, opts Options) (gen.DatasetVersion, error) {
	if opts.IfAbsent {
		return existing, nil
	}
	return gen.DatasetVersion{}, errs.New(gen.ErrDatasetAlreadyImported, errs.WithDetail("id", existing.ID))
}

func (im *Importer) log() *slog.Logger {
	if im.Log != nil {
		return im.Log
	}
	return slog.New(slog.DiscardHandler)
}

// moveIntoPlace makes the verified file durable, then renames it to its stored name (one
// directory, so the rename is atomic).
func moveIntoPlace(part, stored string) error {
	f, err := os.OpenFile(part, os.O_RDWR, 0) //nolint:gosec // G304: part is under the pipeline's data directory; writable because Windows syncs only writable files
	if err != nil {
		return err
	}
	syncErr := f.Sync()
	_ = f.Close()
	if syncErr != nil {
		return syncErr
	}
	// Stored sources are public map data, read later by the engine build jobs.
	if err := os.Chmod(part, 0o644); err != nil { //nolint:gosec // G302: see above
		return err
	}
	if err := os.Rename(part, stored); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(stored)); err == nil {
		_ = d.Sync() // not supported on every platform; the rename has happened either way
		_ = d.Close()
	}
	return nil
}

func checkURL(flag, raw string) error {
	if raw == "" {
		return errs.New(gen.ErrUsageInvalid,
			errs.WithMessage("%s is required to import from a URL.", flag),
			errs.WithHint("Pass --source-url and --checksum-url (or set dataset.sourceUrl and dataset.checksumUrl in starpath.yaml), or use --synthetic."))
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errs.New(gen.ErrUsageInvalid, errs.WithMessage("%s must be an http or https URL.", flag))
	}
	return nil
}

func regionFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err == nil {
		base := path.Base(u.Path)
		for _, suffix := range []string{".osm.pbf", ".pbf"} {
			base = strings.TrimSuffix(base, suffix)
		}
		if base != "" && base != "." && base != "/" {
			return base
		}
	}
	return "unknown"
}

// urlKey names a URL's partial download.
func urlKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

func fileError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return errs.From(ctxErr)
	}
	return errs.Wrap(gen.ErrInternal, err)
}
