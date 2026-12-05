package httpx

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetAndPost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Seen", r.Method+"|"+r.Header.Get("Content-Type")+"|"+r.Header.Get("X-Token"))
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	g, err := Do(context.Background(), Request{Method: "get", URL: srv.URL})
	if err != nil || g.Status != 201 || !g.OK || g.Headers["x-seen"] != "GET||" {
		t.Fatalf("get: %+v %v", g, err)
	}
	p, err := Do(context.Background(), Request{Method: "POST", URL: srv.URL, Body: `{"a":1}`, JSON: true, Headers: map[string]string{"X-Token": "t"}})
	if err != nil || p.Body != `{"a":1}` || p.Headers["x-seen"] != "POST|application/json|t" {
		t.Fatalf("post: %+v %v", p, err)
	}
}

func TestRejects(t *testing.T) {
	for _, r := range []Request{
		{Method: "DELETE", URL: "http://example.com"},
		{Method: "GET", URL: "file:///etc/passwd"},
		{Method: "GET", URL: "ftp://example.com"},
		{Method: "GET", URL: "not a url"},
	} {
		if _, err := Do(context.Background(), r); err == nil {
			t.Errorf("%+v: expected an error", r)
		}
	}
}

func TestNon2xxIsNotAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", 500) }))
	defer srv.Close()
	r, err := Do(context.Background(), Request{Method: "GET", URL: srv.URL})
	if err != nil || r.OK || r.Status != 500 || !strings.Contains(r.Body, "nope") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(500 * time.Millisecond) }))
	defer srv.Close()
	_, err := Do(context.Background(), Request{Method: "GET", URL: srv.URL, Timeout: 50 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("got %v", err)
	}
}
