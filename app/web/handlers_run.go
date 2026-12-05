package web

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/auth"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/queue"
)

func runPage(c *fiber.Ctx) error { return render(c, RunPage(toolOptions())) }

// setImmediateState tells the Run page (see app.js) whether to disable the
// "Execute Immediate" button for the selected tool.
func setImmediateState(c *fiber.Ctx, disabled bool) {
	c.Set("HX-Trigger", fmt.Sprintf(`{"immediate-state":{"disabled":%t}}`, disabled))
}

// runParams returns the parameter inputs for the selected tool.
func runParams(c *fiber.Ctx) error {
	name := strings.TrimSpace(c.Query("tool"))
	if name == "" {
		setImmediateState(c, false)
		return c.Status(fiber.StatusOK).Send(nil)
	}
	tool := toolmanager.GetTool(name)
	if tool == nil {
		return flashError(c, fiber.StatusNotFound, "tool not found")
	}
	setImmediateState(c, tool.DisableImmediate)
	conns, _ := backend.Queue().ListConnections()
	return render(c, ToolParams(*tool, conns))
}

// formArgs collects the tool parameters posted as arg.<name> fields.
func formArgs(c *fiber.Ctx) map[string]interface{} {
	args := map[string]interface{}{}
	c.Request().PostArgs().VisitAll(func(k, v []byte) {
		if name, ok := strings.CutPrefix(string(k), "arg."); ok && name != "" {
			args[name] = string(v)
		}
	})
	return args
}

// formRunAt reads the optional schedule fields: run_at (RFC 3339, filled in by
// app.js from the local date/time picker) or delay_hours/delay_minutes.
func formRunAt(c *fiber.Ctx) (time.Time, error) {
	num := func(name string) (int, error) {
		v := strings.TrimSpace(c.FormValue(name))
		if v == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, errors.New("delay hours and minutes must be whole numbers")
		}
		return n, nil
	}
	h, err := num("delay_hours")
	if err != nil {
		return time.Time{}, err
	}
	m, err := num("delay_minutes")
	if err != nil {
		return time.Time{}, err
	}
	return backend.ResolveRunAt(c.FormValue("run_at"), h, m)
}

// runQueue puts the selected tool on the job queue and shows its job number.
func runQueue(c *fiber.Ctx) error {
	tool := strings.TrimSpace(c.FormValue("tool"))
	if tool == "" {
		return flashError(c, fiber.StatusUnprocessableEntity, "Select a tool first")
	}
	runAt, err := formRunAt(c)
	if err != nil {
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	job, err := backend.EnqueueTool(tool, formArgs(c), backend.SubmitOptions(auth.PrincipalOf(c), backend.EnqueueOptions{RunAt: runAt, SubmitPassword: c.FormValue("tool_password")}))
	switch {
	case errors.Is(err, backend.ErrToolNotFound):
		return flashError(c, fiber.StatusNotFound, "tool not found")
	case errors.Is(err, backend.ErrSubmitDenied):
		return flashError(c, fiber.StatusUnauthorized, "Tool password is missing or incorrect")
	case errors.Is(err, backend.ErrBadCommand):
		return flashError(c, fiber.StatusUnprocessableEntity, strings.TrimPrefix(err.Error(), backend.ErrBadCommand.Error()+": "))
	case err != nil:
		log.Errorf("enqueue failed: %v", err)
		return flashError(c, fiber.StatusInternalServerError, "could not queue job")
	}
	return render(c, QueuedBanner(job.ID, job.RunAt))
}

// Immediate runs: the POST validates and stores the rendered command under a
// one-shot token; the output pane then opens the SSE stream that runs it.
const immediateTTL = 2 * time.Minute

type pendingRun struct {
	rendered toolmanager.Rendered
	expires  time.Time
}

var (
	pendingMu   sync.Mutex
	pendingRuns = map[string]pendingRun{}
)

func storePending(r toolmanager.Rendered) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	now := time.Now()
	pendingMu.Lock()
	defer pendingMu.Unlock()
	for t, p := range pendingRuns { // drop runs that were never started
		if now.After(p.expires) {
			delete(pendingRuns, t)
		}
	}
	pendingRuns[token] = pendingRun{rendered: r, expires: now.Add(immediateTTL)}
	return token, nil
}

func takePending(token string) (toolmanager.Rendered, bool) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	p, ok := pendingRuns[token]
	delete(pendingRuns, token)
	if !ok || time.Now().After(p.expires) {
		return toolmanager.Rendered{}, false
	}
	return p.rendered, true
}

func runImmediate(c *fiber.Ctx) error {
	name := strings.TrimSpace(c.FormValue("tool"))
	if name == "" {
		return flashError(c, fiber.StatusUnprocessableEntity, "Select a tool first")
	}
	tool := toolmanager.GetTool(name)
	if tool == nil {
		return flashError(c, fiber.StatusNotFound, "tool not found")
	}
	if err := tool.CheckSubmitPassword(c.FormValue("tool_password")); err != nil && !auth.PrincipalOf(c).BypassesToolPassword() {
		return flashError(c, fiber.StatusUnauthorized, "Tool password is missing or incorrect")
	}
	if tool.DisableImmediate {
		return flashError(c, fiber.StatusForbidden, "immediate execution is disabled for this tool; use Execute to queue it")
	}
	rendered, err := backend.RenderCommand(tool, formArgs(c))
	if err != nil {
		return flashError(c, fiber.StatusUnprocessableEntity, err.Error())
	}
	rendered.ToolName = strings.ToUpper(name)
	token, err := storePending(rendered)
	if err != nil {
		log.Errorf("immediate token: %v", err)
		return flashError(c, fiber.StatusInternalServerError, "could not start the run")
	}
	return render(c, OutputPane("/run/stream/"+token, "pending"))
}

// runStream executes a pending immediate run and streams its output.
func runStream(c *fiber.Ctx) error {
	rendered, ok := takePending(c.Params("token"))
	return serveSSE(c, func(s *sseStream) {
		if !ok {
			_ = s.event("status", badgeHTML("expired"))
			_ = s.event("done", "done")
			return
		}
		_ = s.event("status", badgeHTML(queue.StatusRunning))

		// Keep idle streams alive (a quiet command, e.g. a long ping) and let
		// proxies see traffic. Stops when the command ends.
		finished := make(chan struct{})
		go func() {
			t := time.NewTicker(15 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					if s.ping() != nil {
						return
					}
				case <-finished:
					return
				}
			}
		}()
		out := newOutputRenderer(rendered.Shell == queue.ShellSQL)
		success, csvFiles := backend.StreamCommandCSV(rendered, func(line string) {
			for _, frag := range out.Line(line) {
				_ = s.event("line", frag)
			}
		})
		for _, frag := range out.Flush() {
			_ = s.event("line", frag)
		}
		close(finished)

		status := queue.StatusComplete
		if !success {
			status = queue.StatusFailed
		}
		_ = s.event("status", badgeHTML(status))
		if links := csvLinksHTML(csvFiles); links != "" {
			_ = s.event("csv", links)
		}
		_ = s.event("done", "done")
	})
}
