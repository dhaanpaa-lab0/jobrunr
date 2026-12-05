package web

import (
	"bufio"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

// sseStream writes Server-Sent Events. It is safe for concurrent use.
type sseStream struct {
	mu sync.Mutex
	w  *bufio.Writer
}

// event sends a named event; newlines in data become multiple data: lines.
func (s *sseStream) event(name, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.w.WriteString("event: " + name + "\n"); err != nil {
		return err
	}
	for _, line := range strings.Split(data, "\n") {
		if _, err := s.w.WriteString("data: " + line + "\n"); err != nil {
			return err
		}
	}
	if _, err := s.w.WriteString("\n"); err != nil {
		return err
	}
	return s.w.Flush()
}

// ping sends a comment that keeps the connection alive; a write error means
// the client is gone.
func (s *sseStream) ping() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.w.WriteString(": ping\n\n"); err != nil {
		return err
	}
	return s.w.Flush()
}

// serveSSE starts an event stream and runs fn on the response writer's goroutine.
func serveSSE(c *fiber.Ctx, fn func(s *sseStream)) error {
	c.Set(fiber.HeaderContentType, "text/event-stream")
	c.Set(fiber.HeaderCacheControl, "no-cache")
	c.Set(fiber.HeaderConnection, "keep-alive")
	c.Set("X-Accel-Buffering", "no") // disable proxy buffering
	c.Context().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
		fn(&sseStream{w: w})
	}))
	return nil
}
