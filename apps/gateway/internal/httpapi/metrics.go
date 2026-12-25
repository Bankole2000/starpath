package httpapi

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Metrics counts the gateway's requests for GET /metrics, in the Prometheus text exposition
// format (docs/TECHNICAL.md, Observability: request rate, latency, errors). Labels are the
// route pattern, never the raw path, so IDs in paths don't multiply series.
type Metrics struct {
	mu        sync.Mutex
	requests  map[requestKey]uint64
	errors    map[string]uint64 // by error code
	durations map[durationKey]*histogram
}

type requestKey struct{ method, route, status string }

type durationKey struct{ method, route string }

// buckets are the latency histogram's upper bounds, in seconds.
var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type histogram struct {
	counts []uint64 // per bucket, not cumulative
	sum    float64
	count  uint64
}

// NewMetrics returns an empty registry.
func NewMetrics() *Metrics {
	return &Metrics{requests: map[requestKey]uint64{}, errors: map[string]uint64{}, durations: map[durationKey]*histogram{}}
}

// observe records one finished request. code is its error code, or "".
func (m *Metrics) observe(method, route string, status int, code string, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[requestKey{method, route, strconv.Itoa(status)}]++
	if code != "" {
		m.errors[code]++
	}
	k := durationKey{method, route}
	h := m.durations[k]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(buckets))}
		m.durations[k] = h
	}
	s := d.Seconds()
	for i, b := range buckets {
		if s <= b {
			h.counts[i]++
			break
		}
	}
	h.sum += s
	h.count++
}

// Write writes every metric in the text exposition format, sorted so output is stable.
func (m *Metrics) Write(w io.Writer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b strings.Builder
	b.WriteString("# HELP starpath_gateway_http_requests_total Requests the gateway answered, by method, route and status.\n")
	b.WriteString("# TYPE starpath_gateway_http_requests_total counter\n")
	reqs := make([]requestKey, 0, len(m.requests))
	for k := range m.requests {
		reqs = append(reqs, k)
	}
	slices.SortFunc(reqs, func(a, c requestKey) int {
		return strings.Compare(a.method+a.route+a.status, c.method+c.route+c.status)
	})
	for _, k := range reqs {
		fmt.Fprintf(&b, "starpath_gateway_http_requests_total{method=%q,route=%q,status=%q} %d\n", k.method, k.route, k.status, m.requests[k])
	}

	b.WriteString("# HELP starpath_gateway_http_errors_total Error responses, by error code (errors.md).\n")
	b.WriteString("# TYPE starpath_gateway_http_errors_total counter\n")
	codes := make([]string, 0, len(m.errors))
	for c := range m.errors {
		codes = append(codes, c)
	}
	slices.Sort(codes)
	for _, c := range codes {
		fmt.Fprintf(&b, "starpath_gateway_http_errors_total{code=%q} %d\n", c, m.errors[c])
	}

	b.WriteString("# HELP starpath_gateway_http_request_duration_seconds Time to answer a request, by method and route.\n")
	b.WriteString("# TYPE starpath_gateway_http_request_duration_seconds histogram\n")
	durs := make([]durationKey, 0, len(m.durations))
	for k := range m.durations {
		durs = append(durs, k)
	}
	slices.SortFunc(durs, func(a, c durationKey) int { return strings.Compare(a.method+a.route, c.method+c.route) })
	for _, k := range durs {
		h := m.durations[k]
		var cum uint64
		for i, le := range buckets {
			cum += h.counts[i]
			fmt.Fprintf(&b, "starpath_gateway_http_request_duration_seconds_bucket{method=%q,route=%q,le=%q} %d\n",
				k.method, k.route, strconv.FormatFloat(le, 'g', -1, 64), cum)
		}
		fmt.Fprintf(&b, "starpath_gateway_http_request_duration_seconds_bucket{method=%q,route=%q,le=\"+Inf\"} %d\n", k.method, k.route, h.count)
		fmt.Fprintf(&b, "starpath_gateway_http_request_duration_seconds_sum{method=%q,route=%q} %s\n", k.method, k.route,
			strconv.FormatFloat(h.sum, 'g', -1, 64))
		fmt.Fprintf(&b, "starpath_gateway_http_request_duration_seconds_count{method=%q,route=%q} %d\n", k.method, k.route, h.count)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
