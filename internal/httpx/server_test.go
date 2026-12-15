package httpx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sethforprivacy/mdart/internal/store"
)

const (
	testToken  = "0123456789abcdef0123456789abcdef"
	testSecret = "fedcba9876543210fedcba9876543210"
)

func newTestServer(t *testing.T, nowFn func() time.Time) (*Server, http.Handler) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := New(st, Config{
		APIToken:     testToken,
		BaseURL:      "https://md.example.com",
		CookieSecret: []byte(testSecret),
		CookieSecure: true,
		MaxBody:      1024,
		UnlockLimit:  3,
		UnlockWindow: time.Minute,
		Now:          nowFn,
	})
	return srv, srv.Handler()
}

func apiReq(h http.Handler, method, path, auth string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestAuthAndSecurityHeaders(t *testing.T) {
	_, h := newTestServer(t, time.Now)

	// Missing, wrong, and bare (no "Bearer " prefix) tokens must fail.
	for _, hdr := range []string{"", "Bearer wrong", testToken} {
		w := apiReq(h, "GET", "/api/v1/docs", hdr, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("auth=%q: status = %d, want 401", hdr, w.Code)
		}
		if w.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("missing WWW-Authenticate header")
		}
	}

	// Valid bearer succeeds and carries security headers.
	w := apiReq(h, "GET", "/api/v1/docs", "Bearer "+testToken, "")
	if w.Code != http.StatusOK {
		t.Fatalf("valid auth: status = %d", w.Code)
	}
	if w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("missing Referrer-Policy: no-referrer")
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing nosniff header")
	}
	if !strings.Contains(w.Header().Get("X-Robots-Tag"), "noindex") {
		t.Errorf("missing X-Robots-Tag")
	}

	// robots.txt and healthz.
	rw := apiReq(h, "GET", "/robots.txt", "", "")
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Disallow: /") {
		t.Errorf("unexpected robots.txt: %d %q", rw.Code, rw.Body.String())
	}
	hw := apiReq(h, "GET", "/healthz", "", "")
	if hw.Code != http.StatusOK {
		t.Errorf("healthz = %d", hw.Code)
	}
}

func TestValidationAndStrictJSON(t *testing.T) {
	_, h := newTestServer(t, time.Now)
	auth := "Bearer " + testToken

	// Unknown field rejected.
	w := apiReq(h, "POST", "/api/v1/docs", auth, `{"markdown":"hi","expires":"1d"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("unknown field: status = %d, want 400", w.Code)
	}

	// Trailing JSON rejected.
	w = apiReq(h, "POST", "/api/v1/docs", auth, `{"markdown":"hi"}{"extra":1}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("trailing JSON: status = %d, want 400", w.Code)
	}

	// Invalid custom IDs rejected.
	for _, badID := range []string{"../x", "a/b", "has space", "-dash"} {
		b, _ := json.Marshal(map[string]string{"id": badID, "markdown": "hi"})
		w = apiReq(h, "POST", "/api/v1/docs", auth, string(b))
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad id %q: status = %d, want 400", badID, w.Code)
		}
	}

	// Oversized body returns 413.
	big, _ := json.Marshal(map[string]string{"markdown": strings.Repeat("a", 2048)})
	w = apiReq(h, "POST", "/api/v1/docs", auth, string(big))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: status = %d, want 413", w.Code)
	}

	// Invalid TTL rejected.
	w = apiReq(h, "POST", "/api/v1/docs", auth, `{"markdown":"hi","ttl":"+30d"}`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("bad ttl: status = %d, want 400", w.Code)
	}
}

func TestCRUDExpiryAndDuplicateH1(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	_, h := newTestServer(t, func() time.Time { return now })
	auth := "Bearer " + testToken

	w := apiReq(h, "POST", "/api/v1/docs", auth, `{"title":"My Doc","markdown":"# My Doc\n\nHello world","ttl":"2h"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var created docFull
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	// Rendered page has CSP, strips duplicate H1, includes Raw link.
	vw := apiReq(h, "GET", "/p/"+created.ID, "", "")
	if vw.Code != http.StatusOK {
		t.Fatalf("view = %d", vw.Code)
	}
	if !strings.Contains(vw.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("missing CSP header on HTML page")
	}
	if strings.Count(vw.Body.String(), "<h1") != 1 {
		t.Errorf("expected single H1 (duplicate stripped), body:\n%s", vw.Body.String())
	}
	if !strings.Contains(vw.Body.String(), "/p/"+created.ID+"/raw") {
		t.Errorf("expected raw link in footer")
	}

	// Raw endpoint preserves original markdown verbatim.
	rw := apiReq(h, "GET", "/p/"+created.ID+"/raw", "", "")
	if rw.Code != http.StatusOK || !strings.HasPrefix(rw.Body.String(), "# My Doc") {
		t.Errorf("raw mismatch: %d %q", rw.Code, rw.Body.String())
	}

	// Advance clock past TTL: reader returns HTML 404, raw returns 404, cleanup deletes it.
	now = now.Add(3 * time.Hour)
	vw = apiReq(h, "GET", "/p/"+created.ID, "", "")
	if vw.Code != http.StatusNotFound || !strings.Contains(vw.Header().Get("Content-Type"), "text/html") {
		t.Errorf("expired view: %d %s", vw.Code, vw.Header().Get("Content-Type"))
	}
	rw = apiReq(h, "GET", "/p/"+created.ID+"/raw", "", "")
	if rw.Code != http.StatusNotFound {
		t.Errorf("expired raw = %d, want 404", rw.Code)
	}
	cw := apiReq(h, "POST", "/api/v1/cleanup", auth, `{"expired":true}`)
	if cw.Code != http.StatusOK || !strings.Contains(cw.Body.String(), `"deleted":1`) {
		t.Errorf("cleanup = %d %s", cw.Code, cw.Body.String())
	}
}

func TestPasswordCookieExpiryInvalidationAndRateLimit(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	_, h := newTestServer(t, func() time.Time { return now })
	auth := "Bearer " + testToken

	// Create password-protected doc.
	w := apiReq(h, "POST", "/api/v1/docs", auth, `{"title":"Secret","markdown":"Top secret","password":"pw1"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", w.Code, w.Body.String())
	}
	var doc docFull
	_ = json.Unmarshal(w.Body.Bytes(), &doc)

	// Unauthenticated view & raw are blocked.
	if w := apiReq(h, "GET", "/p/"+doc.ID, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("locked view = %d, want 401", w.Code)
	}
	if w := apiReq(h, "GET", "/p/"+doc.ID+"/raw", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("locked raw = %d, want 401", w.Code)
	}

	// Query-string password must NOT unlock.
	qReq := httptest.NewRequest("POST", "/p/"+doc.ID+"/unlock?password=pw1", nil)
	qReq.RemoteAddr = "203.0.113.1:1234"
	qw := httptest.NewRecorder()
	h.ServeHTTP(qw, qReq)
	if qw.Code != http.StatusUnauthorized || qw.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("query-string unlock = %d cache=%q", qw.Code, qw.Header().Get("Cache-Control"))
	}

	// Valid POST form unlock issues cookie.
	unlock := func(ip, pw string) *httptest.ResponseRecorder {
		form := url.Values{"password": {pw}}.Encode()
		req := httptest.NewRequest("POST", "/p/"+doc.ID+"/unlock", bytes.NewBufferString(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	uw := unlock("203.0.113.2", "pw1")
	if uw.Code != http.StatusSeeOther {
		t.Fatalf("valid unlock = %d", uw.Code)
	}
	cookies := uw.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != cookieName {
		t.Fatalf("expected %s cookie, got %+v", cookieName, cookies)
	}
	sess := cookies[0]

	// Cookie unlocks both view and raw.
	req := httptest.NewRequest("GET", "/p/"+doc.ID+"/raw", nil)
	req.AddCookie(sess)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, req)
	if rw.Code != http.StatusOK {
		t.Fatalf("unlocked raw = %d, want 200", rw.Code)
	}

	// Changing the password immediately invalidates the old cookie.
	pwUpdate := apiReq(h, "PUT", "/api/v1/docs/"+doc.ID, auth, `{"password":"pw2"}`)
	if pwUpdate.Code != http.StatusOK {
		t.Fatalf("password update = %d", pwUpdate.Code)
	}
	req = httptest.NewRequest("GET", "/p/"+doc.ID, nil)
	req.AddCookie(sess)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, req)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("old cookie survived password change: status = %d", rw.Code)
	}

	// Unlock with new password, then verify server-side expiry after 24h.
	uw2 := unlock("203.0.113.3", "pw2")
	if uw2.Code != http.StatusSeeOther {
		t.Fatalf("unlock with pw2 = %d", uw2.Code)
	}
	sess2 := uw2.Result().Cookies()[0]
	now = now.Add(25 * time.Hour)
	req = httptest.NewRequest("GET", "/p/"+doc.ID, nil)
	req.AddCookie(sess2)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, req)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("expired cookie was still accepted: status = %d", rw.Code)
	}

	// Rate limit kicks in after UnlockLimit (3) attempts from same IP.
	for i := 0; i < 3; i++ {
		if rec := unlock("203.0.113.9", "nope"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, rec.Code)
		}
	}
	if rec := unlock("203.0.113.9", "pw2"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th attempt = %d, want 429", rec.Code)
	}
}
