// Package server is the HTTP API and the HTML site.
// Each request runs on its own goroutine. Shared state is the SQLite handle
// and the in-memory rate limit. Paste text is stored unchanged and escaped by html/template.
package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/err0rgod/pastebin/storage"
	"github.com/err0rgod/pastebin/web"
	"github.com/gin-gonic/gin"
	gonanoid "github.com/matoous/go-nanoid/v2"
)

const (
	maxPasteBytes int64 = 1 << 20
	maxIDRetries        = 5
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Server struct {
	db         *sqlite.Sqlite
	storeLimit *ipLimit
	checkLimit *ipLimit
	newID      func() (string, error)
}

type storeRequest struct {
	Id   string `json:"id"`
	Text string `json:"text"`
}

type pageData struct {
	Title   string
	Error   string
	Text    string
	ID      string
	URL     string
	ShowNew bool
	Nonce   string
	Lookup  string
}

// Setup opens the database and serves until SIGINT or SIGTERM.
// Shutdown stops new connections, waits up to 10 seconds for current requests,
// then closes the database via defer.
func Setup() {
	db, err := sqlite.New(databasePath())
	if err != nil {
		log.Fatal(err)
	}

	s := &Server{
		db:         db,
		storeLimit: newIPLimit(30, time.Minute),
		checkLimit: newIPLimit(60, time.Minute),
	}
	defer db.Close()
	gin.SetMode(gin.ReleaseMode)
	router, err := s.router()
	if err != nil {
		log.Fatal(err)
	}

	addr := listenAddr()
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
	}
	slog.Info("listening", "addr", addr, "db", db.Path)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (s *Server) router() (*gin.Engine, error) {
	templates, err := template.ParseFS(web.Files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	staticFS, err := fs.Sub(web.Files, "static")
	if err != nil {
		return nil, err
	}
	router := gin.New()
	router.Use(
		gin.LoggerWithConfig(gin.LoggerConfig{SkipPaths: []string{"/health"}}),
		gin.Recovery(),
		secureHeaders(),
		limitBody(maxPasteBytes),
	)
	router.SetHTMLTemplate(templates)
	static := router.Group("/static", func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=3600")
		c.Next()
	})
	static.StaticFS("/", http.FS(staticFS))
	router.GET("/", homePage)
	router.GET("/health", s.health)
	router.GET("/favicon.ico", func(c *gin.Context) {
		c.Redirect(http.StatusMovedPermanently, "/static/logo.svg")
	})
	router.POST("/store", s.storeLimit.middleware(), s.storeText)
	router.GET("/check/:id", s.checkLimit.middleware(), s.checkID)
	router.GET("/raw/:uid", s.serveRaw)
	router.GET("/:uid", s.serveText)
	return router, nil
}

func (s *Server) health(c *gin.Context) {
	if err := s.db.Ping(); err != nil {
		slog.Error("health check failed", "err", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func databasePath() string {
	if path := os.Getenv("PASTEBIN_DB"); path != "" {
		return path
	}
	return "storage.db"
}

func listenAddr() string {
	if addr := os.Getenv("PASTEBIN_ADDR"); addr != "" {
		return addr
	}
	return ":8001"
}

func homePage(c *gin.Context) {
	lookup := strings.TrimSpace(c.Query("lookup"))
	if lookup != "" {
		if !validID(lookup) {
			render(c, http.StatusBadRequest, "home", pageData{
				Title:  "pastebin",
				Error:  browserError("invalid id"),
				Lookup: lookup,
			})
			return
		}
		c.Redirect(http.StatusSeeOther, "/"+lookup)
		return
	}
	render(c, http.StatusOK, "home", pageData{Title: "pastebin"})
}

func (s *Server) serveText(c *gin.Context) {
	uid := c.Param("uid")
	text, err := s.db.Get(uid)
	if err != nil {
		writeReadFailure(c, err)
		return
	}

	if acceptsHTML(c) {
		render(c, http.StatusOK, "paste", pageData{
			Title:   uid + " · pastebin",
			ID:      uid,
			Text:    text,
			URL:     pasteURL(c, uid),
			ShowNew: true,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"text": text})
}

func writeReadFailure(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sqlite.ErrNotFound):
		if acceptsHTML(c) {
			render(c, http.StatusNotFound, "notfound", pageData{
				Title:   "Not found · pastebin",
				ShowNew: true,
			})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
	case errors.Is(err, sqlite.ErrBusy):
		writeReadError(c, http.StatusServiceUnavailable, "database is busy")
	default:
		writeReadError(c, http.StatusInternalServerError, "could not read")
	}
}

func writeReadError(c *gin.Context, status int, msg string) {
	if acceptsHTML(c) {
		c.String(status, browserError(msg))
		return
	}
	c.JSON(status, gin.H{"error": msg})
}

func (s *Server) serveRaw(c *gin.Context) {
	text, err := s.db.Get(c.Param("uid"))
	if err != nil {
		writeReadFailure(c, err)
		return
	}
	c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(text))
}

func (s *Server) storeText(c *gin.Context) {
	asJSON := strings.HasPrefix(c.ContentType(), "application/json")

	var text, uid string
	if asJSON {
		var req storeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			status, msg := bindFailure(err)
			writeStoreError(c, true, status, msg, "", "")
			return
		}
		text = req.Text
		uid = strings.TrimSpace(req.Id)
	} else if err := c.Request.ParseForm(); err != nil {
		status, msg := bindFailure(err)
		writeStoreError(c, false, status, msg, "", "")
		return
	} else {
		text = c.Request.PostForm.Get("text")
		uid = strings.TrimSpace(c.Request.PostForm.Get("id"))
	}

	// Refuse bytes that are not UTF-8. The stored text is otherwise left unchanged
	// and escaped when a page renders it.
	if !utf8.ValidString(uid) {
		writeStoreError(c, asJSON, http.StatusBadRequest, "invalid id", "", "")
		return
	}
	if !utf8.ValidString(text) {
		writeStoreError(c, asJSON, http.StatusBadRequest, "invalid text", "", "")
		return
	}

	if strings.TrimSpace(text) == "" {
		writeStoreError(c, asJSON, http.StatusBadRequest, "empty paste", "", uid)
		return
	}

	if uid == "" {
		gen := s.newID
		if gen == nil {
			gen = func() (string, error) { return gonanoid.New(7) }
		}
		var saved bool
		for attempt := 0; attempt < maxIDRetries; attempt++ {
			candidate, err := gen()
			if err != nil {
				writeStoreError(c, asJSON, http.StatusInternalServerError, "could not make id", text, "")
				return
			}
			if !validID(candidate) {
				continue
			}
			_, err = s.db.Save(candidate, text)
			if err == nil {
				uid = candidate
				saved = true
				break
			}
			if errors.Is(err, sqlite.ErrIDTaken) {
				continue
			}
			if errors.Is(err, sqlite.ErrBusy) {
				writeStoreError(c, asJSON, http.StatusServiceUnavailable, "database is busy", text, "")
				return
			}
			writeStoreError(c, asJSON, http.StatusInternalServerError, "could not save", text, "")
			return
		}
		if !saved {
			writeStoreError(c, asJSON, http.StatusInternalServerError, "could not make id", text, "")
			return
		}
	} else {
		if !validID(uid) {
			writeStoreError(c, asJSON, http.StatusBadRequest, "invalid id", text, uid)
			return
		}
		if _, err := s.db.Save(uid, text); err != nil {
			if errors.Is(err, sqlite.ErrIDTaken) {
				writeStoreError(c, asJSON, http.StatusConflict, "id already taken", text, uid)
				return
			}
			if errors.Is(err, sqlite.ErrBusy) {
				writeStoreError(c, asJSON, http.StatusServiceUnavailable, "database is busy", text, uid)
				return
			}
			writeStoreError(c, asJSON, http.StatusInternalServerError, "could not save", text, uid)
			return
		}
	}

	if asJSON {
		c.JSON(http.StatusOK, gin.H{"id": uid})
		return
	}
	c.Redirect(http.StatusSeeOther, "/"+uid)
}

func (s *Server) checkID(c *gin.Context) {
	id := c.Param("id")
	if !validID(id) {
		c.JSON(http.StatusOK, gin.H{"available": false, "reason": "invalid"})
		return
	}
	taken, err := s.db.Taken(id)
	if errors.Is(err, sqlite.ErrBusy) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "database is busy"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not check"})
		return
	}
	if taken {
		c.JSON(http.StatusOK, gin.H{"available": false, "reason": "taken"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"available": true, "reason": "available"})
}

func writeStoreError(c *gin.Context, asJSON bool, status int, msg, text, id string) {
	if asJSON {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	c.HTML(status, "home", withNonce(c, pageData{
		Title: "pastebin",
		Error: browserError(msg),
		Text:  text,
		ID:    id,
	}))
}

func browserError(msg string) string {
	switch msg {
	case "invalid text":
		return "The paste must be valid text."
	case "empty paste":
		return "Write something before creating a link."
	case "could not save":
		return "Could not save that paste. Try again."
	case "could not make id":
		return "Could not make a link. Try again."
	case "paste is too large":
		return "That paste is larger than 1 MB."
	case "could not read":
		return "The paste could not be read. Try again."
	case "database is busy":
		return "The database is busy. Try again."
	case "id already taken":
		return "That id is already taken."
	case "invalid id":
		return "Use 1–64 letters, numbers, _ or -."
	default:
		return "Could not save that paste. Try again."
	}
}

func bindFailure(err error) (int, string) {
	if tooLarge(err) {
		return http.StatusRequestEntityTooLarge, "paste is too large"
	}
	return http.StatusBadRequest, "empty paste"
}

func tooLarge(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr)
}

func validID(id string) bool {
	switch id {
	case "static", "store", "raw", "health", "check", "robots.txt", "favicon.ico":
		return false
	}
	return idPattern.MatchString(id)
}

func acceptsHTML(c *gin.Context) bool {
	return strings.Contains(c.GetHeader("Accept"), "text/html")
}

// pasteURL builds the link shown after a paste is saved.
// X-Forwarded-Proto is honored only when the TCP peer is PASTEBIN_TRUSTED_PROXY.
func pasteURL(c *gin.Context, id string) string {
	scheme := "http"
	if c.Request.TLS != nil || (fromTrustedProxy(c) && strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")) {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host + "/" + id
}

func fromTrustedProxy(c *gin.Context) bool {
	trusted := strings.TrimSpace(os.Getenv("PASTEBIN_TRUSTED_PROXY"))
	return trusted != "" && remoteHost(c) == trusted
}

func remoteHost(c *gin.Context) string {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		return c.Request.RemoteAddr
	}
	return host
}

func render(c *gin.Context, status int, name string, data pageData) {
	c.HTML(status, name, withNonce(c, data))
}

func withNonce(c *gin.Context, data pageData) pageData {
	data.Nonce = nonceOf(c)
	return data
}

func nonceOf(c *gin.Context) string {
	value, _ := c.Get("csp-nonce")
	nonce, _ := value.(string)
	return nonce
}

func newNonce() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "fallback"
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// secureHeaders sets a nonce so the one inline theme script is allowed
// and every other script or style must come from this host.
func secureHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		nonce := newNonce()
		c.Set("csp-nonce", nonce)
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self' 'nonce-"+nonce+"'; style-src 'self'; img-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	}
}

func limitBody(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		c.Next()
	}
}
