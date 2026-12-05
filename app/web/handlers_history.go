package web

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/backend"
	"nexussds.com/jobrunr/app/queue"
)

const historyLimit = 200

func filteredJobs(c *fiber.Ctx) ([]queue.Job, string, error) {
	jobs, err := backend.Queue().List(historyLimit)
	if err != nil {
		return nil, "", err
	}
	q := c.Query("q")
	if q == "" {
		return jobs, q, nil
	}
	out := jobs[:0]
	for _, j := range jobs {
		if matchesFilter(j, q) {
			out = append(out, j)
		}
	}
	return out, q, nil
}

func historyPage(c *fiber.Ctx) error {
	jobs, q, err := filteredJobs(c)
	if err != nil {
		log.Errorf("history: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not load job history")
	}
	return render(c, HistoryPage(jobs, q))
}

// historyRows is polled by the history table.
func historyRows(c *fiber.Ctx) error {
	jobs, _, err := filteredJobs(c)
	if err != nil {
		log.Errorf("history rows: %v", err)
		return flashError(c, fiber.StatusInternalServerError, "could not load job history")
	}
	return render(c, HistoryRows(jobs))
}
