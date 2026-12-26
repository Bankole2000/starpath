package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/Bankole2000/starpath/packages/contracts"
	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
	"github.com/Bankole2000/starpath/packages/core/store"
)

// DefaultMaxBodyBytes bounds a request body when Deps.MaxBodyBytes is 0.
const DefaultMaxBodyBytes = 1 << 20

// decode reads r's JSON body, validates it against schema (every problem is reported with
// its path, as VALIDATION_FAILED) and decodes it into v.
func (d Deps) decode(r *http.Request, schema string, v any) error {
	raw, err := d.readBody(r)
	if err != nil {
		return err
	}
	return decodeJSON(raw, schema, v)
}

// readBody reads r's body, at most MaxBodyBytes.
func (d Deps) readBody(r *http.Request) ([]byte, error) {
	limit := d.MaxBodyBytes
	if limit <= 0 {
		limit = DefaultMaxBodyBytes
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, invalid("", "The request body could not be read.")
	}
	if int64(len(raw)) > limit {
		return nil, invalid("", "The request body is larger than "+strconv.FormatInt(limit, 10)+" bytes.")
	}
	return raw, nil
}

// decodeJSON validates raw against schema (every problem is reported with its path, as
// VALIDATION_FAILED) and decodes it into v.
func decodeJSON(raw []byte, schema string, v any) error {
	if len(raw) == 0 {
		return invalid("", "The request needs a JSON body.")
	}
	if err := contracts.ValidateJSON(schema, raw); err != nil {
		var verr *contracts.ValidationError
		if errors.As(err, &verr) {
			problems := make([]map[string]string, 0, len(verr.Problems))
			for _, p := range verr.Problems {
				path := p.Path
				if path == "" {
					path = "/"
				}
				problems = append(problems, map[string]string{"path": path, "message": p.Message})
			}
			return errs.New(gen.ErrValidationFailed, errs.WithDetail("problems", problems))
		}
		return invalid("", "The request body is not JSON.")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return invalid("", "The request body doesn't match "+schema+".")
	}
	return nil
}

// invalid is VALIDATION_FAILED for one problem.
func invalid(path, message string) error {
	if path == "" {
		path = "/"
	}
	return errs.New(gen.ErrValidationFailed, errs.WithDetail("problems", []map[string]string{{"path": path, "message": message}}))
}

// page reads the cursor and limit query parameters.
func page(r *http.Request) (store.Page, error) {
	q := r.URL.Query()
	p := store.Page{Cursor: q.Get("cursor")}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return p, invalid("limit", "Must be a whole number of at least 1.")
		}
		p.Limit = n
	}
	return p, nil
}

var (
	uuidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	actionPattern = regexp.MustCompile(`^[a-z]+(\.[a-z]+)+$`)
)

// optionalTime reads an RFC 3339 query parameter, or nil.
func optionalTime(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		return nil, invalid(name, "Must be a date and time such as 2026-12-25T10:00:00Z.")
	}
	return &t, nil
}
