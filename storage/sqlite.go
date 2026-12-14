package sqlite

import (
	"database/sql"
	"errors"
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

func New(path string) (*Sqlite, error) {
	if path == "" {
		path = "storage.db"
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", abs+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS pastebin (
		id TEXT PRIMARY KEY UNIQUE,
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
	if errors.Is(err, sqlite3.ErrConstraintUnique) {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "unique")
}

func isBusy(err error) bool {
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
