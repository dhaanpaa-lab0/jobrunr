package queue

import (
	"context"
	"time"
)

// Event is one step in a job's observable history.
type Event struct {
	Kind   string // "status", "line" or "ping"
	Status string // for "status"
	Line   string // for "line"
}

const (
	EventStatus = "status"
	EventLine   = "line"
	EventPing   = "ping"
)

// pingInterval is how often Watch calls emit with a ping while a job is quiet,
// so a transport can notice that the client went away.
const pingInterval = 15 * time.Second

// Watch replays the stored output of a job and then follows it live until the
// job finishes. emit is called for every status change and output line (in
// order); if emit returns an error the watch stops and returns it. While the
// job is quiet, emit is called periodically with a ping event so that
// disconnected clients are noticed. Watch returns ErrNotFound for an unknown
// job and nil once a finished job's output has been fully delivered.
func (q *Queue) Watch(ctx context.Context, id string, emit func(Event) error) error {
	id = NormalizeID(id)
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	var cursor uint64
	lastStatus := ""
	for {
		changed := q.Changed() // grab before reading so no update is missed
		job, err := q.Get(id)
		if err != nil {
			return err
		}
		lines, last, err := q.Lines(id, cursor)
		if err != nil {
			return err
		}
		cursor = last
		if job.Status != lastStatus {
			lastStatus = job.Status
			if err := emit(Event{Kind: EventStatus, Status: job.Status}); err != nil {
				return err
			}
		}
		for _, l := range lines {
			if err := emit(Event{Kind: EventLine, Line: l}); err != nil {
				return err
			}
		}
		if job.Done() && len(lines) == 0 {
			return nil
		}
		if len(lines) > 0 {
			continue // re-check immediately; the job may have finished meanwhile
		}
		select {
		case <-changed:
		case <-ticker.C:
			if err := emit(Event{Kind: EventPing}); err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
