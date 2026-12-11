package sqlrun

import (
	"reflect"
	"strings"
	"testing"
)

func TestMongoshInvocation(t *testing.T) {
	tests := []struct {
		name  string
		c     Conn
		uri   string
		flags []string
	}{
		{"plain", Conn{Driver: DriverMongoDB, Host: "db", Database: "app"}, "mongodb://db:27017/app", nil},
		{"auth+port+tls require", Conn{Driver: DriverMongoDB, Host: "db", Port: 27018, Database: "app", User: "me", Password: "p@ss/w:rd", SSLMode: "require"},
			"mongodb://me:p%40ss%2Fw%3Ard@db:27018/app?authSource=admin", []string{"--tls", "--tlsAllowInvalidCertificates"}},
		{"auth source + verify", Conn{Driver: DriverMongoDB, Host: "db", Database: "app", User: "me", Password: "x", AuthSource: "users", SSLMode: "verify-full"},
			"mongodb://me:x@db:27017/app?authSource=users", []string{"--tls"}},
		{"ipv6", Conn{Driver: DriverMongoDB, Host: "::1", Database: "app"}, "mongodb://[::1]:27017/app", nil},
		{"srv", Conn{Driver: DriverMongoDB, Host: "mongodb+srv://cluster0.abc.mongodb.net", Database: "app", User: "me", Password: "pw"},
			"mongodb+srv://me:pw@cluster0.abc.mongodb.net/app?authSource=admin", nil},
		{"uri with db and options", Conn{Driver: DriverMongoDB, Host: "mongodb://a:1,b:2/other?replicaSet=rs0", Database: "app", User: "me", Password: "pw"},
			"mongodb://me:pw@a:1,b:2/other?replicaSet=rs0&authSource=admin", nil},
		{"uri with credentials keeps them", Conn{Driver: DriverMongoDB, Host: "mongodb://u:secretpw@h/db?authSource=x", Database: "app", User: "me", Password: "other"},
			"mongodb://u:secretpw@h/db?authSource=x", nil},
	}
	for _, tt := range tests {
		uri, flags, _, err := MongoshInvocation(tt.c)
		if err != nil || uri != tt.uri || !reflect.DeepEqual(flags, tt.flags) {
			t.Errorf("%s: uri=%q flags=%v err=%v\n want uri=%q flags=%v", tt.name, uri, flags, err, tt.uri, tt.flags)
		}
	}
	if _, _, _, err := MongoshInvocation(Conn{Driver: DriverPostgres, Host: "x"}); err == nil {
		t.Fatal("non-MongoDB connection accepted")
	}
	if _, _, _, err := MongoshInvocation(Conn{Driver: DriverMongoDB}); err == nil {
		t.Fatal("hostless connection accepted")
	}
}

func TestRedact(t *testing.T) {
	_, _, secrets, _ := MongoshInvocation(Conn{Driver: DriverMongoDB, Host: "db", Database: "a", User: "me", Password: "p@ssword1"})
	for _, line := range []string{
		"connecting to mongodb://me:p%40ssword1@db:27017/a",
		"auth failed for p@ssword1",
	} {
		if got := Redact(line, secrets); strings.Contains(got, "ssword1") || strings.Contains(got, "p%40") {
			t.Errorf("not redacted: %q", got)
		}
	}
	// A very short password must not garble ordinary output.
	_, _, secrets, _ = MongoshInvocation(Conn{Driver: DriverMongoDB, Host: "db", Database: "a", User: "me", Password: "x"})
	if got := Redact("example output", secrets); got != "example output" {
		t.Errorf("short secret garbled output: %q", got)
	}
}
