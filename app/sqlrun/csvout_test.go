package sqlrun

import (
	"context"
	"encoding/csv"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func readCSV(t *testing.T, path string) [][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestSafeCells(t *testing.T) {
	got := safeCells([]string{"=SUM(A1)", "@x", "-5", "+1.5", "-abc", "+cmd", "plain", "", "a=b"})
	want := []string{"'=SUM(A1)", "'@x", "-5", "+1.5", "'-abc", "'+cmd", "plain", "", "a=b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestDuckDBCSVFullResultsAndMultipleSets(t *testing.T) {
	dir := t.TempDir()
	out := NewCSVOutput(dir, "job1")
	ctx := WithCSV(context.Background(), out)
	var lines []string
	// 1500 rows exceeds the on-screen MaxRows; the CSV must hold them all.
	err := Run(ctx, Conn{Driver: DriverDuckDB, Database: ":memory:"}, `
SELECT i AS id, CASE WHEN i = 1 THEN NULL ELSE 'a,"b"' || i END AS txt, '=1+1' AS f FROM range(1500) t(i);
SELECT 'second' AS s;`, func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lines, "\n"))
	}
	files := out.Close(true)
	if !reflect.DeepEqual(files, []string{"job1.csv", "job1_2.csv"}) {
		t.Fatalf("files = %v", files)
	}
	rows := readCSV(t, filepath.Join(dir, "job1.csv"))
	if len(rows) != 1501 || !reflect.DeepEqual(rows[0], []string{"id", "txt", "f"}) {
		t.Fatalf("%d rows, header %v", len(rows), rows[0])
	}
	if !reflect.DeepEqual(rows[1], []string{"0", `a,"b"0`, "'=1+1"}) || rows[2][1] != "" {
		t.Fatalf("row values: %q %q", rows[1], rows[2])
	}
	if got := readCSV(t, filepath.Join(dir, "job1_2.csv")); !reflect.DeepEqual(got, [][]string{{"s"}, {"second"}}) {
		t.Fatalf("second set: %v", got)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "CSV saved: job1.csv (1500 rows)") || !strings.Contains(joined, "showing the first 1000") {
		t.Fatalf("output:\n%s", joined)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(m) != 0 {
		t.Fatalf("leftover part files: %v", m)
	}
}

func TestCSVDeletedWhenJobFails(t *testing.T) {
	dir := t.TempDir()
	out := NewCSVOutput(dir, "bad")
	ctx := WithCSV(context.Background(), out)
	err := Run(ctx, Conn{Driver: DriverDuckDB, Database: ":memory:"}, `SELECT 1 AS a; SELECT nope FROM nothing;`, func(string) {})
	if err == nil {
		t.Fatal("expected failure")
	}
	if files := out.Close(false); len(files) != 0 {
		t.Fatalf("files kept: %v", files)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*")); len(m) != 0 {
		t.Fatalf("files left behind: %v", m)
	}
}

func TestCSVBeforeFile(t *testing.T) {
	s := func(v string) *string { return &v }
	run := func(hook func(CSVFile, func(string)) error) (*CSVOutput, string, error) {
		dir := t.TempDir()
		c := NewCSVOutput(dir, "job")
		c.BeforeFile = hook
		c.begin([]string{"a"})
		c.row([]*string{s("1")})
		_, _, err := c.end(func(string) {})
		return c, dir, err
	}

	var got CSVFile
	_, dir, err := run(func(f CSVFile, _ func(string)) error {
		got = f
		if _, err := os.Stat(filepath.Join(filepath.Dir(f.Path), f.Name)); err == nil {
			t.Error("final file exists before the hook ran")
		}
		return nil
	})
	if err != nil || got.Name != "job.csv" || got.Rows != 1 {
		t.Fatalf("hook ok: err=%v file=%+v", err, got)
	}
	if _, err := os.Stat(filepath.Join(dir, "job.csv")); err != nil {
		t.Errorf("file not created after hook: %v", err)
	}

	_, dir, err = run(func(CSVFile, func(string)) error { return errors.New("nope") })
	if err == nil {
		t.Fatal("expected the hook error")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("rejected file left behind: %v", entries)
	}
}

func TestCSVAfterFile(t *testing.T) {
	dir := t.TempDir()
	c := NewCSVOutput(dir, "job")
	var got CSVFile
	c.AfterFile = func(f CSVFile, _ func(string)) {
		got = f
		if _, err := os.Stat(f.Path); err != nil {
			t.Errorf("file should exist when the hook runs: %v", err)
		}
	}
	v := "1"
	c.begin([]string{"a"})
	c.row([]*string{&v})
	if _, _, err := c.end(func(string) {}); err != nil {
		t.Fatal(err)
	}
	if got.Name != "job.csv" || got.Rows != 1 || got.Path != filepath.Join(dir, "job.csv") {
		t.Errorf("hook got %+v", got)
	}
}
