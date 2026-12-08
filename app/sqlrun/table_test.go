package sqlrun

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

//go:fix inline
func sp(s string) *string { return new(s) }

func TestTable(t *testing.T) {
	got := strings.Join(Table(
		[]string{"id", "name"},
		[][]*string{{new("1"), new("alice")}, {new("22"), nil}, {new("3"), new("日本\nx")}},
		3), "\n")
	want := strings.Join([]string{
		"+----+--------+",
		"| id | name   |",
		"+----+--------+",
		"| 1  | alice  |",
		"| 22 | NULL   |",
		"| 3  | 日本↵x |",
		"+----+--------+",
		"(3 rows)",
	}, "\n")
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTableSingularAndTruncation(t *testing.T) {
	out := Table([]string{"c"}, [][]*string{{new(strings.Repeat("x", 200))}}, 1)
	if out[len(out)-1] != "(1 row)" {
		t.Fatalf("footer = %q", out[len(out)-1])
	}
	if !strings.Contains(out[3], "…") {
		t.Fatalf("long value not truncated: %q", out[3])
	}
	rows := make([][]*string, MaxRows+5)
	for i := range rows {
		rows[i] = []*string{new("v")}
	}
	out = Table([]string{"c"}, rows, len(rows))
	if want := "(1005 rows, showing the first 1000)"; out[len(out)-1] != want {
		t.Fatalf("footer = %q", out[len(out)-1])
	}
}

func TestEnvRoundTrip(t *testing.T) {
	in := Conn{Host: "db", Port: 5433, Database: "d", User: "u", Password: "p w", SSLMode: "require"}
	out, ok := ConnFromEnv(in.Env())
	if !ok || out != in {
		t.Fatalf("got %+v", out)
	}
}

// Integration test: set JOBRUNR_TEST_PG to "host:port/db/user" (trust or
// password-less auth) to run against a live server.
func TestRunAgainstServer(t *testing.T) {
	spec := os.Getenv("JOBRUNR_TEST_PG")
	if spec == "" {
		t.Skip("JOBRUNR_TEST_PG not set")
	}
	hp, rest, _ := strings.Cut(spec, "/")
	host, port, _ := strings.Cut(hp, ":")
	db, user, _ := strings.Cut(rest, "/")
	c := Conn{Host: host, Database: db, User: user}
	if port != "" {
		c.Port = 5432
		if _, err := fmtSscan(port, &c.Port); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var lines []string
	err := Run(ctx, c, "SELECT 1 AS a, 'x' AS b, NULL AS c; CREATE TEMP TABLE t(i int); INSERT INTO t VALUES (1),(2); SELECT * FROM t", func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lines, "\n"))
	}
	out := strings.Join(lines, "\n")
	for _, want := range []string{"| a | b | c    |", "| 1 | x | NULL |", "CREATE TABLE", "INSERT 0 2", "(2 rows)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	lines = nil
	if err := Run(ctx, c, "SELECT 1; SELECT * FROM no_such_table", func(l string) { lines = append(lines, l) }); err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(strings.Join(lines, "\n"), "no_such_table") {
		t.Errorf("error not emitted: %v", lines)
	}
}

func fmtSscan(s string, v *int) (int, error) { return fmt.Sscanf(s, "%d", v) }

func TestMariaEnvRoundTrip(t *testing.T) {
	in := Conn{Driver: DriverMariaDB, Host: "db", Port: 3307, Database: "d", User: "u", Password: "p w", SSLMode: "require"}
	out, ok := ConnFromEnv(in.Env())
	if !ok || out != in {
		t.Fatalf("got %+v", out)
	}
}

func TestSplitStatements(t *testing.T) {
	got := SplitStatements("-- hi\nSELECT 'a;b', \"c;d\", `e;f`; # note;\nSET @x = 1;;\n/* c; */ SELECT 'it''s'; /*!40101 SET x=1 */;\n-- trailing")
	want := []string{"SELECT 'a;b', \"c;d\", `e;f`", "SET @x = 1", "SELECT 'it''s'", "/*!40101 SET x=1 */"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if strings.TrimSpace(got[i]) != want[i] {
			t.Fatalf("stmt %d: got %q want %q", i, got[i], want[i])
		}
	}
}

// Integration test: set JOBRUNR_TEST_MARIADB to "host:port/db/user/password".
func TestRunMariaDBAgainstServer(t *testing.T) {
	spec := os.Getenv("JOBRUNR_TEST_MARIADB")
	if spec == "" {
		t.Skip("JOBRUNR_TEST_MARIADB not set")
	}
	parts := strings.SplitN(spec, "/", 4)
	if len(parts) < 3 {
		t.Fatal("want host:port/db/user[/password]")
	}
	host, port, _ := strings.Cut(parts[0], ":")
	c := Conn{Driver: DriverMariaDB, Host: host, Database: parts[1], User: parts[2]}
	if len(parts) == 4 {
		c.Password = parts[3]
	}
	fmt.Sscanf(port, "%d", &c.Port)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var lines []string
	err := Run(ctx, c, "SELECT 1 AS a, 'x' AS b, NULL AS c; CREATE TEMPORARY TABLE t(i int); INSERT INTO t VALUES (1),(2); SELECT * FROM t", func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lines, "\n"))
	}
	out := strings.Join(lines, "\n")
	for _, w := range []string{"| a | b | c    |", "OK, 2 rows affected", "(2 rows)"} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in:\n%s", w, out)
		}
	}
}

func TestOSAuthEnvRoundTrip(t *testing.T) {
	for _, d := range []string{DriverPostgres, DriverMariaDB} {
		in := Conn{Driver: d, Database: "d", OSAuth: true}
		out, ok := ConnFromEnv(in.Env())
		if d == DriverPostgres {
			in.Driver = "" // postgres connections carry no driver marker
		}
		if !ok || out != in {
			t.Fatalf("%s: got %+v want %+v", d, out, in)
		}
	}
}

// Integration test: JOBRUNR_TEST_MARIADB_SOCKET=/path/to.sock with a database
// "test" and a unix_socket user for the current OS user.
func TestMariaDBOSAuth(t *testing.T) {
	sock := os.Getenv("JOBRUNR_TEST_MARIADB_SOCKET")
	if sock == "" {
		t.Skip("JOBRUNR_TEST_MARIADB_SOCKET not set")
	}
	var lines []string
	err := Run(context.Background(), Conn{Driver: DriverMariaDB, Host: sock, Database: "jr", OSAuth: true},
		"SELECT CURRENT_USER() AS who", func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lines, "\n"))
	}
	t.Log("\n" + strings.Join(lines, "\n"))
}

// Integration test: JOBRUNR_TEST_PG_SOCKETDIR=/dir:port for a server using peer auth.
func TestPostgresOSAuth(t *testing.T) {
	spec := os.Getenv("JOBRUNR_TEST_PG_SOCKETDIR")
	if spec == "" {
		t.Skip("JOBRUNR_TEST_PG_SOCKETDIR not set")
	}
	dir, port, _ := strings.Cut(spec, ":")
	c := Conn{Host: dir, Database: "jr", OSAuth: true}
	fmt.Sscanf(port, "%d", &c.Port)
	var lines []string
	if err := Run(context.Background(), c, "SELECT current_user AS who", func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lines, "\n"))
	}
	t.Log("\n" + strings.Join(lines, "\n"))
}

func TestParseMongoScript(t *testing.T) {
	s, err := ParseMongoScript(`{"collection":"orders","pipeline":[{"$match":{"customer":"ann"}},{"$limit":2}]}`)
	if err != nil || s.Collection != "orders" || len(s.Pipeline) != 2 {
		t.Fatalf("got %+v, %v", s, err)
	}
	for _, bad := range []string{`[{"$limit":1}]`, `{"pipeline":[{"$limit":1}]}`, `{"collection":"c"}`, `{nope`} {
		if _, err := ParseMongoScript(bad); err == nil {
			t.Fatalf("expected error for %s", bad)
		}
	}
}

func TestMongoEnvRoundTrip(t *testing.T) {
	in := Conn{Driver: DriverMongoDB, Host: "db", Port: 27018, Database: "d", User: "u", Password: "p", AuthSource: "admin", SSLMode: "require"}
	out, ok := ConnFromEnv(in.Env())
	if !ok || out != in {
		t.Fatalf("got %+v", out)
	}
}

// Integration test: JOBRUNR_TEST_MONGODB="host:port/db/user/password/authSource" with a
// collection "orders" holding documents with customer and total fields.
func TestRunMongoDBAgainstServer(t *testing.T) {
	spec := os.Getenv("JOBRUNR_TEST_MONGODB")
	if spec == "" {
		t.Skip("JOBRUNR_TEST_MONGODB not set")
	}
	p := strings.Split(spec, "/")
	host, port, _ := strings.Cut(p[0], ":")
	c := Conn{Driver: DriverMongoDB, Host: host, Database: p[1], User: p[2], Password: p[3], AuthSource: p[4]}
	fmt.Sscanf(port, "%d", &c.Port)
	var lines []string
	err := Run(context.Background(), c,
		`{"collection":"orders","pipeline":[{"$group":{"_id":"$customer","orders":{"$sum":1},"total":{"$sum":"$total"}}},{"$sort":{"_id":1}}]}`,
		func(l string) { lines = append(lines, l) })
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(lines, "\n"))
	}
	out := strings.Join(lines, "\n")
	t.Log("\n" + out)
	for _, w := range []string{"| _id | orders | total |", "| ann | 2      | 15.5  |", "(2 rows)"} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q", w)
		}
	}
	lines = nil
	err = Run(context.Background(), c, `{"collection":"orders","pipeline":[{"$bogus":1}]}`, func(l string) { lines = append(lines, l) })
	if err == nil || !strings.Contains(err.Error(), "MongoDB error") {
		t.Fatalf("expected a MongoDB error, got %v", err)
	}
}
