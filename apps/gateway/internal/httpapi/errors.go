package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/authz"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// toHTTP maps an error to the code and HTTP status the M2 wave contract gives it
// (docs/ROADMAP.md, Errors; errors.md):
//   - codes with an HTTP status keep it (401, 403, 404, 400, 409, 429, 503, 504, 500);
//   - an unreachable database or Redis is 503 DEPENDENCY_UNAVAILABLE;
//   - everything else, which has no HTTP meaning, is 500 INTERNAL, so internal codes and
//     messages never reach a client.
func toHTTP(err error) (*errs.Error, int) {
	e := errs.From(err)
	switch e.Code {
	case gen.ErrDatabaseUnavailable, gen.ErrRedisUnavailable:
		return errs.Wrap(gen.ErrDependencyUnavailable, e), http.StatusServiceUnavailable
	}
	if status := gen.Errors[e.Code].HTTPStatus; status != 0 {
		return e, status
	}
	return errs.Wrap(gen.ErrInternal, e), http.StatusInternalServerError
}

// writeError writes err as an error body (error.v1.json) with its status and headers:
// WWW-Authenticate on 401, Retry-After on 429. The cause is never written.
func writeError(w http.ResponseWriter, err error) {
	e, status := toHTTP(err)
	if rec, ok := w.(*recorder); ok {
		rec.code = string(e.Code)
		rec.err = err
	}
	h := w.Header()
	switch status {
	case http.StatusUnauthorized:
		h.Set("WWW-Authenticate", "Bearer")
	case http.StatusTooManyRequests:
		if s, ok := authz.RetryAfter(e); ok {
			h.Set("Retry-After", strconv.Itoa(s))
		}
	}
	writeJSON(w, status, errs.Body(e))
}

// writeJSON writes v as JSON with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may have gone; nothing to do then
}
