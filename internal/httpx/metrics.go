package httpx

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// metricMethods bounds the method label so a client cannot grow the map.
var metricMethods = map[string]bool{
	"GET": true, "HEAD": true, "POST": true, "PUT": true,
	"PATCH": true, "DELETE": true, "OPTIONS": true,
}

// metrics is an in-process Prometheus text exposition. One mutex keeps a
// scrape consistent with the writers instead of atomics per field.
type metrics struct {
	mu       sync.Mutex
	requests map[string]int64
	durSum   float64
	durCount int64
	views    int64
	unlocks  map[string]int64
}

func newMetrics() *metrics {
	return &metrics{
		requests: make(map[string]int64),
		unlocks:  make(map[string]int64),
	}
}

func (m *metrics) observe(method string, code int, d time.Duration) {
	if !metricMethods[method] {
		method = "other"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[method+" "+strconv.Itoa(code)]++
	m.durSum += d.Seconds()
	m.durCount++
}

func (m *metrics) countView() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.views++
}

func (m *metrics) countUnlock(result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unlocks[result]++
}

// render writes the exposition. docsOK false omits the document gauge so a
// database failure never blanks the whole scrape. Counters are copied out
// first so a stalled client cannot block observe.
func (m *metrics) render(w io.Writer, docs int64, docsOK bool) {
	m.mu.Lock()
	requests := maps.Clone(m.requests)
	unlocks := maps.Clone(m.unlocks)
	views, durSum, durCount := m.views, m.durSum, m.durCount
	m.mu.Unlock()

	if docsOK {
		fmt.Fprintf(w, "# HELP mdart_documents Documents currently stored.\n# TYPE mdart_documents gauge\n")
		fmt.Fprintf(w, "mdart_documents %d\n", docs)
	}
	fmt.Fprintf(w, "# HELP mdart_views_total Document views served.\n# TYPE mdart_views_total counter\n")
	fmt.Fprintf(w, "mdart_views_total %d\n", views)
	fmt.Fprintf(w, "# HELP mdart_unlock_attempts_total Password unlock attempts by result.\n# TYPE mdart_unlock_attempts_total counter\n")
	for _, result := range slices.Sorted(maps.Keys(unlocks)) {
		fmt.Fprintf(w, "mdart_unlock_attempts_total{result=%q} %d\n", result, unlocks[result])
	}
	fmt.Fprintf(w, "# HELP mdart_http_requests_total HTTP requests served.\n# TYPE mdart_http_requests_total counter\n")
	for _, key := range slices.Sorted(maps.Keys(requests)) {
		method, code, _ := strings.Cut(key, " ")
		fmt.Fprintf(w, "mdart_http_requests_total{method=%q,code=%q} %d\n", method, code, requests[key])
	}
	fmt.Fprintf(w, "# HELP mdart_http_request_duration_seconds HTTP request latency.\n# TYPE mdart_http_request_duration_seconds summary\n")
	fmt.Fprintf(w, "mdart_http_request_duration_seconds_sum %g\n", durSum)
	fmt.Fprintf(w, "mdart_http_request_duration_seconds_count %d\n", durCount)
}
