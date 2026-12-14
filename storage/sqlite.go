package sqlite

import (
	"database/sql"

	_ "github.com/mattn/go-sqlite3"
)

type Sqlite struct {
	Db *sql.DB
}

var storagePath = "storage.db"


func New() (*Sqlite, error) {
	db,err := sql.Open("sqlite3",storagePath)

	if err != nil {return nil, err}
	
	_,err = db.Exec(`CREATE TABLE IF NOT EXISTS pastebin (
		id TEXT PRIMARY KEY UNIQUE,
		paste TEXT)`)
		
	if err != nil {return nil, err}
	
	return &Sqlite{
		Db: db,
	}, nil

}


func (s *Sqlite) Save(id, text string) (bool,error) {
    _, err := s.Db.Exec(
        `INSERT INTO pastebin (id, paste) VALUES (?, ?)`,
        id, text,
    )
	if err != nil {
		return false,err
	}
    return true,err
}


func (s *Sqlite) Get(id string) (string, error) {
	var text string
	err := s.Db.QueryRow(
		`SELECT paste FROM pastebin WHERE id = ?`,id,
	).Scan(&text)

	if err != nil {
		return "", err
	}

	return  text, nil
	
}