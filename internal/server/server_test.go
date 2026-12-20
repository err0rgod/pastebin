package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/err0rgod/pastebin/storage"
	"github.com/gin-gonic/gin"
)

func newTestServer(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := sqlite.New(filepath.Join(t.TempDir(), "paste.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app := &Server{
		db:         db,
		storeLimit: newIPLimit(100, 0),
		checkLimit: newIPLimit(100, 0),
	}
	handler, err := app.router()
	if err != nil {
		t.Fatal(err)
	}
	return app, handler
}

func newTestApp(t *testing.T) http.Handler {
	t.Helper()
	_, handler := newTestServer(t)
	return handler
}

func postJSON(t *testing.T, handler http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/store", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestStoreAndRead(t *testing.T) {
	handler := newTestApp(t)
	rec := postJSON(t, handler, `{"text":"hello world"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("store status %d body %s", rec.Code, rec.Body.String())
	}
	var saved struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved.ID == "" {
		t.Fatalf("body %s err %v", rec.Body.String(), err)
	}

	req := httptest.NewRequest(http.MethodGet, "/"+saved.ID, nil)
	req.Header.Set("Accept", "application/json")
	got := httptest.NewRecorder()
	handler.ServeHTTP(got, req)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"hello world"`) {
		t.Fatalf("json get status %d body %s", got.Code, got.Body.String())
	}

	rawReq := httptest.NewRequest(http.MethodGet, "/raw/"+saved.ID, nil)
	rawRec := httptest.NewRecorder()
	handler.ServeHTTP(rawRec, rawReq)
	if rawRec.Code != http.StatusOK || rawRec.Body.String() != "hello world" {
		t.Fatalf("raw get status %d body %q", rawRec.Code, rawRec.Body.String())
	}
	if ct := rawRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("raw content-type %q", ct)
	}
}

func TestEmptyAndInvalidID(t *testing.T) {
	handler := newTestApp(t)
	empty := postJSON(t, handler, `{"text":"  "}`)
	if empty.Code != http.StatusBadRequest || !strings.Contains(empty.Body.String(), "empty paste") {
		t.Fatalf("empty status %d body %s", empty.Code, empty.Body.String())
	}
	for _, id := range []string{"bad id", "check", "robots.txt", "store", "raw", "health"} {
		bad := postJSON(t, handler, `{"id":"`+id+`","text":"hello"}`)
		if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "invalid id") {
			t.Fatalf("id %q: status %d body %s", id, bad.Code, bad.Body.String())
		}
	}
}

func TestDuplicateAndMissing(t *testing.T) {
	handler := newTestApp(t)
	first := postJSON(t, handler, `{"id":"taken","text":"one"}`)
	if first.Code != http.StatusOK {
		t.Fatal(first.Body.String())
	}
	second := postJSON(t, handler, `{"id":"taken","text":"two"}`)
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "id already taken") {
		t.Fatalf("duplicate status %d body %s", second.Code, second.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/missing", nil)
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status %d", rec.Code)
	}
}

func TestCheckID(t *testing.T) {
	handler := newTestApp(t)
	if rec := postJSON(t, handler, `{"id":"used1","text":"hi"}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	cases := []struct {
		id   string
		want string
	}{
		{"fresh1", `"available":true`},
		{"used1", `"reason":"taken"`},
		{"check", `"reason":"invalid"`},
		{"bad%20id", `"reason":"invalid"`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/check/"+tc.id, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("check %q: status %d body %s", tc.id, rec.Code, rec.Body.String())
		}
	}
}

func TestGeneratedIDRetriesOnCollision(t *testing.T) {
	app, handler := newTestServer(t)
	if rec := postJSON(t, handler, `{"id":"collide","text":"first"}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	seq := []string{"collide", "check", "fresh99"}
	idx := 0
	app.newID = func() (string, error) {
		id := seq[idx]
		idx++
		return id, nil
	}
	rec := postJSON(t, handler, `{"text":"second"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"fresh99"`) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestHTMLEscapingAndSecurityHeaders(t *testing.T) {
	handler := newTestApp(t)
	payload := `<script>alert("xss")</script>`
	if rec := postJSON(t, handler, `{"id":"xss1","text":"<script>alert(\"xss\")</script>"}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/xss1", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), payload) {
		t.Fatalf("unescaped HTML in response body")
	}
	if !strings.Contains(rec.Body.String(), "&lt;script&gt;") {
		t.Fatalf("expected escaped script tag in body")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "'nonce-") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("unexpected CSP %q", csp)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
}

func TestTrustedProxyHeaders(t *testing.T) {
	handler := newTestApp(t)
	if rec := postJSON(t, handler, `{"id":"proto1","text":"hi"}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	t.Setenv("PASTEBIN_TRUSTED_PROXY", "127.0.0.1")

	untrusted := httptest.NewRequest(http.MethodGet, "/proto1", nil)
	untrusted.RemoteAddr = "203.0.113.5:1234"
	untrusted.Host = "paste.example"
	untrusted.Header.Set("Accept", "text/html")
	untrusted.Header.Set("X-Forwarded-Proto", "https")
	uRec := httptest.NewRecorder()
	handler.ServeHTTP(uRec, untrusted)
	if !strings.Contains(uRec.Body.String(), "http://paste.example/proto1") {
		t.Fatalf("untrusted proxy spoofed scheme: %s", uRec.Body.String())
	}

	trusted := httptest.NewRequest(http.MethodGet, "/proto1", nil)
	trusted.RemoteAddr = "127.0.0.1:4321"
	trusted.Host = "paste.example"
	trusted.Header.Set("Accept", "text/html")
	trusted.Header.Set("X-Forwarded-Proto", "https")
	tRec := httptest.NewRecorder()
	handler.ServeHTTP(tRec, trusted)
	if !strings.Contains(tRec.Body.String(), "https://paste.example/proto1") {
		t.Fatalf("trusted proxy scheme ignored: %s", tRec.Body.String())
	}
}

func TestSeparateRateLimitsAndRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := sqlite.New(filepath.Join(t.TempDir(), "paste.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app := &Server{
		db:         db,
		storeLimit: newIPLimit(1, time.Minute),
		checkLimit: newIPLimit(2, time.Minute),
	}
	handler, err := app.router()
	if err != nil {
		t.Fatal(err)
	}

	// Exhaust /check twice.
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/check/free1", nil)
		req.RemoteAddr = "198.51.100.1:1000"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("check %d status %d", i, rec.Code)
		}
	}
	checkBlocked := httptest.NewRequest(http.MethodGet, "/check/free1", nil)
	checkBlocked.RemoteAddr = "198.51.100.1:1000"
	cbRec := httptest.NewRecorder()
	handler.ServeHTTP(cbRec, checkBlocked)
	if cbRec.Code != http.StatusTooManyRequests || cbRec.Header().Get("Retry-After") == "" {
		t.Fatalf("check blocked status %d retry-after %q", cbRec.Code, cbRec.Header().Get("Retry-After"))
	}

	// /store still has its own budget.
	storeReq := httptest.NewRequest(http.MethodPost, "/store", strings.NewReader(`{"text":"allowed"}`))
	storeReq.RemoteAddr = "198.51.100.1:1000"
	storeReq.Header.Set("Content-Type", "application/json")
	sRec := httptest.NewRecorder()
	handler.ServeHTTP(sRec, storeReq)
	if sRec.Code != http.StatusOK {
		t.Fatalf("store unexpectedly blocked: status %d body %s", sRec.Code, sRec.Body.String())
	}

	// Second /store hits 429 with Retry-After.
	storeBlocked := httptest.NewRequest(http.MethodPost, "/store", strings.NewReader(`{"text":"blocked"}`))
	storeBlocked.RemoteAddr = "198.51.100.1:1000"
	storeBlocked.Header.Set("Content-Type", "application/json")
	sbRec := httptest.NewRecorder()
	handler.ServeHTTP(sbRec, storeBlocked)
	if sbRec.Code != http.StatusTooManyRequests || sbRec.Header().Get("Retry-After") == "" {
		t.Fatalf("store blocked status %d retry-after %q", sbRec.Code, sbRec.Header().Get("Retry-After"))
	}
}

func TestIPLimitEvictsExpiredEntries(t *testing.T) {
	lim := newIPLimit(5, time.Minute)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if ok, _ := lim.allow("1.1.1.1", start); !ok {
		t.Fatal("expected first hit allowed")
	}
	if ok, _ := lim.allow("2.2.2.2", start); !ok {
		t.Fatal("expected second ip allowed")
	}
	if len(lim.hits) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(lim.hits))
	}
	after := start.Add(2 * time.Minute)
	if ok, _ := lim.allow("3.3.3.3", after); !ok {
		t.Fatal("expected post-expiry hit allowed")
	}
	if len(lim.hits) != 1 {
		t.Fatalf("expected expired entries evicted, got %d", len(lim.hits))
	}
}

func TestOversize(t *testing.T) {
	handler := newTestApp(t)
	body := `{"text":"` + strings.Repeat("a", int(maxPasteBytes)) + `"}`
	rec := postJSON(t, handler, body)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestOpenByID(t *testing.T) {
	handler := newTestApp(t)
	saved := postJSON(t, handler, `{"id":"lookup1","text":"found me"}`)
	if saved.Code != http.StatusOK {
		t.Fatal(saved.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/?lookup=lookup1", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/lookup1" {
		t.Fatalf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	bad := httptest.NewRequest(http.MethodGet, "/?lookup=bad%20id", nil)
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid lookup status %d", badRec.Code)
	}
}

func TestHealthAndClosedDB(t *testing.T) {
	app, handler := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"ok"`)) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	app.db.Close()
	down := httptest.NewRecorder()
	handler.ServeHTTP(down, httptest.NewRequest(http.MethodGet, "/health", nil))
	if down.Code != http.StatusServiceUnavailable {
		t.Fatalf("closed db health status %d body %s", down.Code, down.Body.String())
	}
}
