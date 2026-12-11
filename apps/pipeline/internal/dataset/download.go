package dataset

import (
	"context"
	"crypto/md5" //nolint:gosec // G501: MD5 only checks published .md5 files (e.g. Geofabrik's); identity is SHA-256
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// Downloader fetches extracts over HTTP(S), resuming an interrupted download from the
// partial file it left behind.
type Downloader struct {
	Client *http.Client
	// Retries is how many more attempts a failed download gets in one run; each resumes
	// where the last stopped.
	Retries int
	// Backoff is the wait before the first retry; it doubles for each later one.
	Backoff time.Duration
	Log     *slog.Logger
}

// partMeta, stored beside a partial download, ties it to its URL and to the version of
// the remote file it holds, so a resume never splices two different files together.
type partMeta struct {
	URL          string `json:"url"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
}

// errRestart means the server can't continue the partial file: start it again.
var errRestart = errors.New("restart the download")

// Fetch downloads rawURL into part, continuing from what part already holds when it came
// from the same URL. A failure keeps part (and part+".meta") for the next run to resume;
// errors are DATASET_DOWNLOAD_FAILED, or TIMEOUT and INTERRUPTED when ctx ends.
func (d *Downloader) Fetch(ctx context.Context, rawURL, part string) error {
	metaPath := part + ".meta"
	meta := readMeta(metaPath)
	if meta.URL != rawURL {
		_ = os.Remove(part)
		meta = partMeta{URL: rawURL}
	}
	wait := d.Backoff
	var last error
	for attempt := 0; attempt <= d.Retries; attempt++ {
		if attempt > 0 {
			d.log().WarnContext(ctx, "download interrupted; resuming", "attempt", attempt+1, "error", last.Error())
			select {
			case <-ctx.Done():
				return errs.From(ctx.Err())
			case <-time.After(wait):
			}
			wait *= 2
		}
		err := d.attempt(ctx, rawURL, part, metaPath, &meta)
		if err == nil {
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return errs.From(ctxErr)
		}
		if errors.Is(err, errRestart) {
			_ = os.Remove(part)
			meta = partMeta{URL: rawURL}
		}
		var perm *permanentError
		if errors.As(err, &perm) {
			return downloadFailed(rawURL, perm)
		}
		last = err
	}
	return downloadFailed(rawURL, last)
}

func (d *Downloader) attempt(ctx context.Context, rawURL, part, metaPath string, meta *partMeta) error {
	var have int64
	if fi, err := os.Stat(part); err == nil {
		have = fi.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return &permanentError{err}
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
		// Only continue if the remote file is still the one we started: otherwise the server
		// answers 200 with the whole new file.
		switch {
		case meta.ETag != "" && !strings.HasPrefix(meta.ETag, "W/"):
			req.Header.Set("If-Range", meta.ETag)
		case meta.LastModified != "":
			req.Header.Set("If-Range", meta.LastModified)
		}
	}
	resp, err := d.client().Do(req) //nolint:gosec // G107: the URL is the operator's configured extract source
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	flags := os.O_WRONLY | os.O_CREATE
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		if start, ok := contentRangeStart(resp.Header.Get("Content-Range")); !ok || start != have {
			return errRestart
		}
		flags |= os.O_APPEND
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC // a fresh start, or the server ignored or refused the range
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0:
		return nil // the partial file is already complete; the checksum decides
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("server answered %s", resp.Status)
	default:
		return &permanentError{fmt.Errorf("server answered %s", resp.Status)}
	}
	if resp.StatusCode == http.StatusOK {
		meta.ETag, meta.LastModified = resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
		if err := writeMeta(metaPath, *meta); err != nil {
			return &permanentError{err}
		}
	}
	f, err := os.OpenFile(part, flags, 0o600) //nolint:gosec // G304: part is under the pipeline's data directory
	if err != nil {
		return &permanentError{err}
	}
	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return &permanentError{closeErr}
	}
	// A body cut short of its Content-Length fails io.Copy with io.ErrUnexpectedEOF; one
	// without a length can't be checked here, and the checksum catches it.
	return nil
}

// FetchSmall reads a small document such as a checksum file, at most limit bytes.
func (d *Downloader) FetchSmall(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, downloadFailed(rawURL, err)
	}
	resp, err := d.client().Do(req) //nolint:gosec // G107: the URL is the operator's configured checksum source
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, errs.From(ctxErr)
		}
		return nil, downloadFailed(rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, downloadFailed(rawURL, fmt.Errorf("server answered %s", resp.Status))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, downloadFailed(rawURL, err)
	}
	if int64(len(b)) > limit {
		return nil, downloadFailed(rawURL, fmt.Errorf("larger than %d bytes", limit))
	}
	return b, nil
}

func (d *Downloader) client() *http.Client {
	if d.Client != nil {
		return d.Client
	}
	return http.DefaultClient
}

func (d *Downloader) log() *slog.Logger {
	if d.Log != nil {
		return d.Log
	}
	return slog.New(slog.DiscardHandler)
}

type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func downloadFailed(rawURL string, cause error) error {
	return errs.Wrap(gen.ErrDatasetDownloadFailed, cause,
		errs.WithMessage("The dataset could not be downloaded from %s.", Redact(rawURL)))
}

// Redact drops credentials and the query string from a URL before it is shown or logged.
func Redact(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "(invalid URL)"
	}
	u.User = nil
	u.RawQuery, u.ForceQuery, u.Fragment = "", false, ""
	return u.String()
}

func contentRangeStart(v string) (int64, bool) {
	// "bytes 100-199/200"
	rest, ok := strings.CutPrefix(v, "bytes ")
	if !ok {
		return 0, false
	}
	start, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(start, 10, 64)
	return n, err == nil
}

func readMeta(path string) partMeta {
	var m partMeta
	b, err := os.ReadFile(path) //nolint:gosec // G304: path is under the pipeline's data directory
	if err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func writeMeta(path string, m partMeta) error {
	b, _ := json.Marshal(m)
	return os.WriteFile(path, b, 0o600)
}

// Checksum is a published checksum: SHA-256 or MD5, as hex.
type Checksum struct {
	Algorithm string // "sha256" or "md5"
	Hex       string
}

// ParseChecksum reads a checksum file in sha256sum/md5sum format ("<hex>  <name>") or a
// bare hex digest. The digest's length says which algorithm it is.
func ParseChecksum(b []byte) (Checksum, error) {
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return Checksum{}, errors.New("the checksum file is empty")
	}
	h := strings.ToLower(fields[0])
	if _, err := hex.DecodeString(h); err != nil {
		return Checksum{}, errors.New("the checksum file does not start with a hex digest")
	}
	switch len(h) {
	case 64:
		return Checksum{Algorithm: "sha256", Hex: h}, nil
	case 32:
		return Checksum{Algorithm: "md5", Hex: h}, nil
	default:
		return Checksum{}, fmt.Errorf("a %d-character digest is neither SHA-256 nor MD5", len(h))
	}
}

// Digests are a file's checksums and size.
type Digests struct {
	SHA256 string
	MD5    string
	Size   int64
}

// Of returns the digest of the named algorithm.
func (d Digests) Of(algorithm string) string {
	if algorithm == "md5" {
		return d.MD5
	}
	return d.SHA256
}

// HashFile reads the file once and returns its SHA-256, MD5 and size.
func HashFile(ctx context.Context, path string) (Digests, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path is under the pipeline's data directory
	if err != nil {
		return Digests{}, err
	}
	defer func() { _ = f.Close() }()
	s, m := sha256.New(), md5.New() //nolint:gosec // G401: see the import
	n, err := io.Copy(io.MultiWriter(s, m), &ctxReader{ctx: ctx, r: f})
	if err != nil {
		return Digests{}, err
	}
	return Digests{SHA256: hex.EncodeToString(s.Sum(nil)), MD5: hex.EncodeToString(m.Sum(nil)), Size: n}, nil
}

// ctxReader stops a long read when ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
