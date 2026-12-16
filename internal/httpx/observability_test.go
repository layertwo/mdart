package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sethforprivacy/mdart/internal/store"
)

func TestReadyzReportsStoreState(t *testing.T) {
	_, h := newTestServer(t, time.Now)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("ready = %d %s", w.Code, w.Body.String())
	}

	st, err := store.Open(store.Config{DBPath: ":memory:"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	dead := New(st, Config{APIToken: testToken, CookieSecret: []byte(testSecret), Version: "test-version"})
	_ = st.Close()
	w = httptest.NewRecorder()
	dead.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("dead ready = %d %s", w.Code, w.Body.String())
	}
}

func TestMetricsExposition(t *testing.T) {
	_, h := newTestServer(t, time.Now)
	rec := apiReq(h, "POST", "/api/v1/docs", "Bearer "+testToken, `{"markdown":"# hi"}`)
	var created docFull
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	apiReq(h, "GET", "/p/"+created.ID, "", "")
	apiReq(h, "GET", "/metrics", "", "")
	w := apiReq(h, "GET", "/metrics", "", "")
	body := w.Body.String()
	for _, want := range []string{
		"mdart_documents 1",
		"mdart_views_total 1",
		`mdart_http_requests_total{method="GET",code="200"}`,
		"mdart_http_request_duration_seconds_sum",
		"mdart_http_request_duration_seconds_count",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, created.ID) {
		t.Fatalf("metrics leak document id")
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("content-type = %q", ct)
	}
}

func TestMetricsOmitsDocumentsWhenCountFails(t *testing.T) {
	st, err := store.Open(store.Config{DBPath: ":memory:"})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	srv := New(st, Config{APIToken: testToken, CookieSecret: []byte(testSecret)})
	_ = st.Close()
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "mdart_documents") {
		t.Fatalf("documents gauge present without a working store")
	}
	if !strings.Contains(w.Body.String(), "mdart_http_requests_total") {
		t.Fatalf("http counters missing")
	}
}

func TestMetricsMethodCardinality(t *testing.T) {
	_, h := newTestServer(t, time.Now)
	apiReq(h, "TRACEXYZ", "/", "", "")
	body := apiReq(h, "GET", "/metrics", "", "").Body.String()
	if strings.Contains(body, "TRACEXYZ") || !strings.Contains(body, `method="other"`) {
		t.Fatalf("unbounded method label:\n%s", body)
	}
}

// blockingWriter stalls every Write until release is closed.
type blockingWriter struct {
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (w *blockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return len(p), nil
}

func TestRenderDoesNotBlockObserveWhileWriting(t *testing.T) {
	m := newMetrics()
	w := &blockingWriter{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan struct{})
	go func() { m.render(w, 0, true); close(done) }()
	<-w.started

	observed := make(chan struct{})
	go func() { m.observe("GET", 200, time.Millisecond); close(observed) }()
	select {
	case <-observed:
	case <-time.After(2 * time.Second):
		close(w.release)
		t.Fatal("observe blocked while render was writing")
	}
	close(w.release)
	<-done
}

func TestStatusRecorderAllowsFlush(t *testing.T) {
	rec := &statusRecorder{ResponseWriter: httptest.NewRecorder(), code: http.StatusOK}
	if err := http.NewResponseController(rec).Flush(); err != nil {
		t.Fatalf("Flush through statusRecorder: %v", err)
	}
}

func TestRenderIncludesCounters(t *testing.T) {
	m := newMetrics()
	m.observe("get", 200, 1500*time.Millisecond)
	m.countView()
	m.countUnlock("bad")
	m.countUnlock("bad")
	m.countUnlock("ok")

	var b strings.Builder
	m.render(&b, 3, true)
	body := b.String()
	for _, want := range []string{
		"mdart_documents 3",
		"mdart_views_total 1",
		`mdart_unlock_attempts_total{result="bad"} 2`,
		`mdart_unlock_attempts_total{result="ok"} 1`,
		`mdart_http_requests_total{method="other",code="200"} 1`,
		"mdart_http_request_duration_seconds_sum 1.5",
		"mdart_http_request_duration_seconds_count 1",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q:\n%s", want, body)
		}
	}
	if strings.Index(body, `result="bad"`) > strings.Index(body, `result="ok"`) {
		t.Fatalf("unlock results not sorted:\n%s", body)
	}
}
