package sqlite

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func newTestDB(t *testing.T) *Sqlite {
	t.Helper()
	db, err := New(filepath.Join(t.TempDir(), "paste.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSaveAndGet(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Save("abc", "hello"); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get("abc")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestGetMissing(t *testing.T) {
	db := newTestDB(t)
	_, err := db.Get("missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestTaken(t *testing.T) {
	db := newTestDB(t)
	taken, err := db.Taken("missing")
	if err != nil || taken {
		t.Fatalf("missing: taken %v err %v", taken, err)
	}
	if _, err := db.Save("stored", "text"); err != nil {
		t.Fatal(err)
	}
	taken, err = db.Taken("stored")
	if err != nil || !taken {
		t.Fatalf("stored: taken %v err %v", taken, err)
	}
}

func TestDuplicateID(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.Save("same", "one"); err != nil {
		t.Fatal(err)
	}
	_, err := db.Save("same", "two")
	if !errors.Is(err, ErrIDTaken) {
		t.Fatalf("got %v", err)
	}
	got, err := db.Get("same")
	if err != nil {
		t.Fatal(err)
	}
	if got != "one" {
		t.Fatalf("first paste was replaced: %q", got)
	}
}

func TestConcurrentSaves(t *testing.T) {
	db := newTestDB(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range []string{"one", "two"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, err := db.Save(id, id)
			errs <- err
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent save failed: %v", err)
		}
	}
	for _, id := range []string{"one", "two"} {
		got, err := db.Get(id)
		if err != nil {
			t.Fatalf("get %s failed: %v", id, err)
		}
		if got != id {
			t.Fatalf("paste %s = %q", id, got)
		}
	}
}

func TestSpecialCharsInPath(t *testing.T) {
	db, err := New(filepath.Join(t.TempDir(), "paste#1?v=2%20.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Save("ok", "value"); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get("ok")
	if err != nil || got != "value" {
		t.Fatalf("got %q err %v", got, err)
	}
}
