// Package log sets up Starpath's structured JSON logging (docs/TECHNICAL.md, Logging and
// observability): every line has time, level, service, version, request_id (when the
// context carries one) and msg, and nothing secret or precisely located reaches the output.
//
// Redaction happens in the handler, so it applies whatever a caller logs:
//   - attributes whose key names a secret (password, secret, token, authorization, api key,
//     credential, cookie) are replaced by "[REDACTED]";
//   - registered secret values (Redactor.Add) are replaced wherever they appear: in the
//     message, in string attributes and in error text;
//   - attributes whose key names a coordinate (lat, lon, lng, latitude, longitude) are
//     rounded to Options.CoordinateDecimals.
package log

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strings"
	"sync"
)

// DefaultCoordinateDecimals is the default of LOG_COORDINATE_DECIMALS: 3 decimals, about
// 100 m (docs/TECHNICAL.md).
const DefaultCoordinateDecimals = 3

// Redacted replaces secret values in log output.
const Redacted = "[REDACTED]"

// Options configures a logger.
type Options struct {
	Service string
	Version string
	// Level is debug, info, warn or error; anything else means info.
	Level string
	// CoordinateDecimals rounds coordinate attributes; negative means the default.
	CoordinateDecimals int
	// Redactor holds secret values to scrub; nil creates a new one.
	Redactor *Redactor
}

// New returns a JSON logger writing to w.
func New(w io.Writer, o Options) *slog.Logger {
	if o.Redactor == nil {
		o.Redactor = &Redactor{}
	}
	decimals := o.CoordinateDecimals
	if decimals < 0 {
		decimals = DefaultCoordinateDecimals
	}
	s := scrubber{redactor: o.Redactor, decimals: decimals}
	inner := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       ParseLevel(o.Level),
		ReplaceAttr: s.replace,
	})
	return slog.New(&contextHandler{Handler: inner}).With(
		slog.String("service", o.Service),
		slog.String("version", o.Version),
	)
}

// ParseLevel maps debug, info, warn and error to slog levels (info otherwise).
func ParseLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// ---------- request IDs ----------

type requestIDKey struct{}

// WithRequestID returns a context whose log lines carry the request ID.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID returns the context's request ID, or "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// contextHandler adds request_id from the context to each record.
type contextHandler struct{ slog.Handler }

func (h *contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if id := RequestID(ctx); id != "" {
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.Handler.Handle(ctx, r)
}

func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &contextHandler{h.Handler.WithAttrs(attrs)}
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{h.Handler.WithGroup(name)}
}

// ---------- redaction ----------

// Redactor holds secret values that must never be logged. It is safe for concurrent use.
type Redactor struct {
	mu      sync.RWMutex
	secrets []string
}

// Add registers secret values (e.g. passwords read from secret files). Values shorter
// than 4 characters are ignored: replacing them everywhere would garble ordinary text.
func (r *Redactor) Add(values ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range values {
		if len(v) >= 4 {
			r.secrets = append(r.secrets, v)
		}
	}
}

// Scrub replaces every registered secret in s.
func (r *Redactor) Scrub(s string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, v := range r.secrets {
		s = strings.ReplaceAll(s, v, Redacted)
	}
	return s
}

var secretKeyParts = []string{"password", "passwd", "secret", "token", "authorization", "apikey", "api_key", "credential", "cookie", "private_key"}

// IsSecretKey reports whether an attribute key names a secret.
func IsSecretKey(key string) bool {
	k := strings.ToLower(strings.ReplaceAll(key, "-", "_"))
	for _, part := range secretKeyParts {
		if strings.Contains(k, part) {
			return true
		}
	}
	return false
}

var coordinateKeys = map[string]bool{"lat": true, "lon": true, "lng": true, "latitude": true, "longitude": true}

type scrubber struct {
	redactor *Redactor
	decimals int
}

func (s scrubber) replace(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindGroup {
		return a // ReplaceAttr is called again for each attribute in the group
	}
	if IsSecretKey(a.Key) {
		return slog.String(a.Key, Redacted)
	}
	if coordinateKeys[strings.ToLower(a.Key)] {
		if f, ok := asFloat(a.Value); ok {
			p := math.Pow(10, float64(s.decimals))
			return slog.Float64(a.Key, math.Round(f*p)/p)
		}
	}
	switch a.Value.Kind() {
	case slog.KindString:
		return slog.String(a.Key, s.redactor.Scrub(a.Value.String()))
	case slog.KindAny:
		switch v := a.Value.Any().(type) {
		case error:
			return slog.String(a.Key, s.redactor.Scrub(v.Error()))
		case fmt.Stringer:
			return slog.String(a.Key, s.redactor.Scrub(v.String()))
		case []byte:
			return slog.String(a.Key, s.redactor.Scrub(string(v)))
		}
	}
	return a
}

func asFloat(v slog.Value) (float64, bool) {
	switch v.Kind() {
	case slog.KindFloat64:
		return v.Float64(), true
	case slog.KindInt64:
		return float64(v.Int64()), true
	default:
		return 0, false
	}
}
