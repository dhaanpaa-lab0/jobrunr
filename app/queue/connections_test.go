package queue

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestConnections(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	c := Connection{Name: "main", Host: "db", Database: "app", User: "me", Password: "secret"}
	if err := q.SaveConnection(c, true); err != nil {
		t.Fatal(err)
	}
	// Editing with a blank password keeps the stored one.
	c.Password, c.Host = "", "db2"
	if err := q.SaveConnection(c, true); err != nil {
		t.Fatal(err)
	}
	got, err := q.GetConnection("main")
	if err != nil || got.Password != "secret" || got.Host != "db2" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if p := got.Public(); !p.PasswordSet {
		t.Fatalf("PasswordSet = false")
	}
	// Without keepPassword a blank password clears it.
	c.Password = ""
	if err := q.SaveConnection(c, false); err != nil {
		t.Fatal(err)
	}
	if got, _ = q.GetConnection("main"); got.Password != "" {
		t.Fatalf("password not cleared")
	}

	for _, bad := range []Connection{
		{Name: "bad name", Host: "h", Database: "d", User: "u"},
		{Name: "x", Database: "d", User: "u"},
		{Name: "x", Host: "h", User: "u"},
		{Name: "x", Host: "h", Database: "d"},
		{Name: "x", Host: "h", Database: "d", User: "u", Port: 70000},
		{Name: "x", Host: "h", Database: "d", User: "u", SSLMode: "bogus"},
	} {
		if err := q.SaveConnection(bad, false); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}

	if err := q.DeleteConnection("main"); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetConnection("main"); !errors.Is(err, ErrConnNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestOSAuthConnectionNeedsNoHostUserOrPassword(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SaveConnection(Connection{Name: "local", Driver: "mariadb", Database: "d", OSAuth: true, User: "x", Password: "y"}, true); err != nil {
		t.Fatal(err)
	}
	got, err := q.GetConnection("local")
	if err != nil {
		t.Fatal(err)
	}
	if !got.OSAuth || got.User != "" || got.Password != "" || got.Host != "" {
		t.Fatalf("got %+v", got)
	}
	if err := q.SaveConnection(Connection{Name: "bad", Database: "d"}, true); err == nil {
		t.Fatal("host should still be required without OSAuth")
	}
}

func TestDuckDBConnectionNeedsOnlyDatabase(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SaveConnection(Connection{Name: "duck", Driver: "duckdb", Database: ":memory:", Host: "h", User: "u", Port: 1}, true); err != nil {
		t.Fatal(err)
	}
	got, err := q.GetConnection("duck")
	if err != nil {
		t.Fatal(err)
	}
	if got.Database != ":memory:" || got.Host != "" || got.User != "" || got.Port != 0 {
		t.Fatalf("got %+v", got)
	}
	if err := q.SaveConnection(Connection{Name: "bad", Driver: "duckdb"}, true); err == nil {
		t.Fatal("database should be required")
	}
}
