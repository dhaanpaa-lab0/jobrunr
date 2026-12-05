package web

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v2"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/queue"
)

// jobLookup supports the navbar's Job # box: /jobs?id=abc1234 -> /jobs/abc1234.
func jobLookup(c *fiber.Ctx) error {
	id := queue.NormalizeID(c.Query("id"))
	if id == "" {
		return c.Redirect("/")
	}
	return c.Redirect("/jobs/" + id)
}

func jobPage(c *fiber.Ctx) error {
	id := queue.NormalizeID(c.Params("id"))
	job, err := backend.Queue().Get(id)
	if errors.Is(err, queue.ErrNotFound) {
		c.Status(fiber.StatusNotFound)
		return render(c, JobNotFoundPage(id))
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "could not load job")
	}
	return render(c, JobPage(*job))
}

// csvDownload serves a saved CSV result (see the output folder) as a download.
func csvDownload(c *fiber.Ctx) error { return backend.SendCSV(c, c.Params("file")) }

// jobStream replays a job's stored output and follows it until it finishes.
func jobStream(c *fiber.Ctx) error {
	id := queue.NormalizeID(c.Params("id"))
	sqlJob := false
	if job, err := backend.Queue().Get(id); err == nil {
		sqlJob = job.Shell == queue.ShellSQL
	}
	return serveSSE(c, func(s *sseStream) {
		out := newOutputRenderer(sqlJob)
		err := backend.Queue().Watch(context.Background(), id, func(e queue.Event) error {
			switch e.Kind {
			case queue.EventStatus:
				return s.event("status", badgeHTML(e.Status))
			case queue.EventLine:
				for _, frag := range out.Line(e.Line) {
					if err := s.event("line", frag); err != nil {
						return err
					}
				}
				return nil
			default:
				return s.ping()
			}
		})
		if err != nil && !errors.Is(err, queue.ErrNotFound) {
			return // client went away
		}
		for _, frag := range out.Flush() {
			_ = s.event("line", frag)
		}
		if errors.Is(err, queue.ErrNotFound) {
			_ = s.event("status", badgeHTML("not found"))
		}
		if err == nil {
			if job, gerr := backend.Queue().Get(id); gerr == nil && job.Done() {
				if links := csvLinksHTML(job.CSVFiles); links != "" {
					_ = s.event("csv", links)
				}
			}
		}
		_ = s.event("done", "done")
	})
}
