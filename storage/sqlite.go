// Package sqlite stores pastes in one SQLite file.
// The handle is safe for concurrent use. SQLite still allows only one writer,
// so New enables WAL and a busy timeout. Callers map ErrBusy, ErrNotFound, and ErrIDTaken.
package sqlite

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/mattn/go-sqlite3"
)

// ErrIDTaken is returned when a paste id is already stored.
var ErrIDTaken = errors.New("id already taken")

// ErrNotFound is returned when no paste has that id.
var ErrNotFound = errors.New("paste not found")

// ErrBusy is returned when SQLite is still locked after the busy timeout.
var ErrBusy = errors.New("database is busy")

type Sqlite struct {
	Db   *sql.DB
	Path string
}

// New opens path, creates the paste table, and checks that the file can be reached.
// A relative path is resolved from the current directory once, at startup.
// journal_mode=WAL lets readers proceed during a save. busy_timeout makes a
// second writer wait up to five seconds instead of failing at once.
func New(path string) (*Sqlite, error) {
	if path == "" {
		path = "storage.db"
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(abs),
		RawQuery: "_journal_mode=WAL&_busy_timeout=5000",
	}).String()
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS pastebin (
		id TEXT PRIMARY KEY,
		paste TEXT)`)
	if err != nil {
		db.Close()
		return nil, err
	}

	return &Sqlite{
		Db:   db,
		Path: abs,
	}, nil

}

func (s *Sqlite) Close() error {
	return s.Db.Close()
}

// Ping reports whether the database file still answers.
func (s *Sqlite) Ping() error {
	return s.Db.Ping()
}

func (s *Sqlite) Save(id, text string) (bool, error) {
	_, err := s.Db.Exec(
		`INSERT INTO pastebin (id, paste) VALUES (?, ?)`,
		id, text,
	)
	if err != nil {
		if idTaken(err) {
			return false, ErrIDTaken
		}
		if isBusy(err) {
			return false, ErrBusy
		}
		return false, err
	}
	return true, nil
}

func idTaken(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sqlite3.ErrConstraintUnique) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique")
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sqlite3.ErrBusy) || errors.Is(err, sqlite3.ErrLocked) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "database is locked") || strings.Contains(msg, "database is busy")
}

func (s *Sqlite) Get(id string) (string, error) {
	var text string
	err := s.Db.QueryRow(
		`SELECT paste FROM pastebin WHERE id = ?`, id,
	).Scan(&text)

	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		if isBusy(err) {
			return "", ErrBusy
		}
		return "", err
	}

	return text, nil

}

func (s *Sqlite) Taken(id string) (bool, error) {
	err := s.Db.QueryRow(`SELECT 1 FROM pastebin WHERE id = ?`, id).Scan(new(int))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if isBusy(err) {
		return false, ErrBusy
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
