// Package httpx is the small HTTP client behind the `http` object of Lua and
// JavaScript scripts: GET and POST requests with a size and time limit.
package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// MaxBody caps a response body (and a request body).
	MaxBody = 8 << 20
	// DefaultTimeout applies when the script does not choose one; the job's own
	// timeout (the context) still wins when it is shorter.
	DefaultTimeout = 30 * time.Second
	// MaxTimeout is the longest a single request may be given.
	MaxTimeout = 10 * time.Minute
)

// Request is one HTTP call. Method is GET or POST.
type Request struct {
	Method  string
	URL     string
	Headers map[string]string
	Body    string
	// JSON marks Body as JSON: Content-Type defaults to application/json.
	JSON    bool
	Timeout time.Duration // 0 = DefaultTimeout
}

// Response is what came back. Header names are lower-cased; a header sent
// several times is joined with ", ".
type Response struct {
	Status  int
	OK      bool // status 200-299
	Body    string
	Headers map[string]string
}

// Do performs the request. Only http and https URLs are allowed. A non-2xx
// status is not an error: the script inspects Status/OK.
func Do(ctx context.Context, r Request) (*Response, error) {
	method := strings.ToUpper(strings.TrimSpace(r.Method))
	if method != http.MethodGet && method != http.MethodPost {
		return nil, fmt.Errorf("unsupported HTTP method %q: use GET or POST", r.Method)
	}
	u, err := url.Parse(strings.TrimSpace(r.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid URL %q: it must start with http:// or https://", r.URL)
	}
	if len(r.Body) > MaxBody {
		return nil, fmt.Errorf("request body is larger than %d MB", MaxBody>>20)
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if timeout > MaxTimeout {
		timeout = MaxTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body io.Reader
	if method == http.MethodPost {
		body = bytes.NewReader([]byte(r.Body))
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if method == http.MethodPost && r.JSON {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "jobrunr")
	for k, v := range r.Headers {
		if strings.TrimSpace(k) == "" {
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("request to %s timed out after %s", u.Host, timeout)
		}
		if ue, ok := errors.AsType[*url.Error](err); ok { // drop the URL: it may carry credentials
			err = ue.Err
		}
		return nil, fmt.Errorf("request to %s failed: %w", u.Host, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return nil, fmt.Errorf("reading response from %s: %w", u.Host, err)
	}
	if len(b) > MaxBody {
		return nil, fmt.Errorf("response is larger than %d MB", MaxBody>>20)
	}
	out := &Response{Status: resp.StatusCode, OK: resp.StatusCode >= 200 && resp.StatusCode < 300, Body: string(b), Headers: map[string]string{}}
	for k, v := range resp.Header {
		out.Headers[strings.ToLower(k)] = strings.Join(v, ", ")
	}
	return out, nil
}
