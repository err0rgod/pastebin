package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/err0rgod/pastebin/storage"
	"github.com/gin-gonic/gin"
)

func newTestApp(t *testing.T) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := sqlite.New(filepath.Join(t.TempDir(), "paste.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app := &Server{db: db, limit: newIPLimit(100, 0)}
	handler, err := app.router()
	if err != nil {
		t.Fatal(err)
	}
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
	rec := postJSON(t, handler, `{"text":"hello"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("store status %d body %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"id"`) {
		t.Fatalf("body %s", rec.Body.String())
	}
}

func TestEmptyAndInvalidID(t *testing.T) {
	handler := newTestApp(t)
	empty := postJSON(t, handler, `{"text":"  "}`)
	if empty.Code != http.StatusBadRequest || !strings.Contains(empty.Body.String(), "empty paste") {
		t.Fatalf("empty status %d body %s", empty.Code, empty.Body.String())
	}
	bad := postJSON(t, handler, `{"id":"bad id","text":"hello"}`)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "invalid id") {
		t.Fatalf("invalid status %d body %s", bad.Code, bad.Body.String())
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

func TestHealth(t *testing.T) {
	handler := newTestApp(t)
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"ok"`)) {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}
