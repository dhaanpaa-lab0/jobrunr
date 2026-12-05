package queue

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"nexussds.com/jobrunr/app/sqlrun"
)

func waitDone(t *testing.T, q *Queue, ids ...string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for _, id := range ids {
		for {
			j, err := q.Get(id)
			if err != nil {
				t.Fatal(err)
			}
			if j.Done() {
				if j.Status != StatusComplete {
					t.Fatalf("job %s status %s", id, j.Status)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("timeout waiting for %s", id)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

func run(t *testing.T, workers, jobs int) (time.Duration, *Queue, []string) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), workers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	start := time.Now()
	var ids []string
	for i := 0; i < jobs; i++ {
		j, err := q.Enqueue("T", Spec{Command: "sleep 0.5"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	waitDone(t, q, ids...)
	return time.Since(start), q, ids
}

func TestJobIDFormat(t *testing.T) {
	_, q, ids := run(t, 1, 1)
	_ = q
	if !regexp.MustCompile(`^[0-9a-z]{7}$`).MatchString(ids[0]) {
		t.Fatalf("bad id %q", ids[0])
	}
}

func TestSingleWorkerIsSequential(t *testing.T) {
	d, _, _ := run(t, 1, 3)
	if d < 1500*time.Millisecond {
		t.Fatalf("expected sequential run >=1.5s, got %v", d)
	}
}

func TestMultipleWorkersRunInParallel(t *testing.T) {
	d, q, ids := run(t, 3, 3)
	if d > 1200*time.Millisecond {
		t.Fatalf("expected parallel run <1.2s, got %v", d)
	}
	for _, id := range ids {
		if j, _ := q.Get(id); j.Status != StatusComplete {
			t.Fatalf("%s: %s", id, j.Status)
		}
	}
}

func TestListNewestFirstWithLimit(t *testing.T) {
	_, q, ids := run(t, 3, 3)
	all, err := q.List(0)
	if err != nil || len(all) != 3 {
		t.Fatalf("got %d jobs, err %v", len(all), err)
	}
	if !all[0].Created.After(all[2].Created) && !all[0].Created.Equal(all[2].Created) {
		t.Fatal("not newest first")
	}
	if all[0].ID != ids[2] {
		t.Fatalf("newest should be %s, got %s", ids[2], all[0].ID)
	}
	two, _ := q.List(2)
	if len(two) != 2 {
		t.Fatalf("limit not applied: %d", len(two))
	}
}

func TestPruneRemovesOnlyOldFinishedJobs(t *testing.T) {
	_, q, ids := run(t, 3, 2)
	old, fresh := ids[0], ids[1]
	// Age one finished job by 40 days.
	q.update(old, func(j *Job) {
		past := time.Now().Add(-40 * 24 * time.Hour)
		j.Finished = &past
	})
	// A long-running pending-looking job must never be pruned.
	running, _ := q.Enqueue("T", Spec{Command: "sleep 2"}, nil)
	q.update(running.ID, func(j *Job) {
		past := time.Now().Add(-40 * 24 * time.Hour)
		j.Created, j.Finished = past, &past // old, but not Done
	})

	n, err := q.Prune(30 * 24 * time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("pruned %d, err %v", n, err)
	}
	if _, err := q.Get(old); err != ErrNotFound {
		t.Fatalf("old job should be gone: %v", err)
	}
	if lines, _, _ := q.Lines(old, 0); len(lines) != 0 {
		t.Fatal("old job output should be gone")
	}
	if _, err := q.Get(fresh); err != nil {
		t.Fatalf("fresh job removed: %v", err)
	}
	if _, err := q.Get(running.ID); err != nil {
		t.Fatalf("unfinished job removed: %v", err)
	}
	waitDone(t, q, running.ID)
}

func TestSettingsCRUD(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "s.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	for _, bad := range []string{"", "has space", "a/b", string(make([]byte, 200))} {
		if err := q.SetSetting(bad, "x"); err != ErrInvalidKey {
			t.Fatalf("key %q should be invalid, got %v", bad, err)
		}
	}
	if err := q.SetSetting("b.key", "2"); err != nil {
		t.Fatal(err)
	}
	q.SetSetting("a_key", "1")
	q.SetSetting("b.key", "updated")
	list, _ := q.ListSettings()
	if len(list) != 2 || list[0].Key != "a_key" || list[1].Value != "updated" {
		t.Fatalf("unexpected list %+v", list)
	}
	if v, err := q.GetSetting("a_key"); err != nil || v != "1" {
		t.Fatalf("get: %q %v", v, err)
	}
	q.DeleteSetting("a_key")
	if _, err := q.GetSetting("a_key"); err != ErrNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
	if err := q.DeleteSetting("missing"); err != nil {
		t.Fatal(err)
	}
}

func TestScriptJobRunsMultipleLinesWithEnv(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "sc.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	script := "set -e\nfor i in 1 2; do\n  echo \"line $i $NAME\"\ndone\necho err >&2\n"
	job, err := q.Enqueue("T", Spec{Command: script, Shell: "sh", Env: []string{"NAME=bob"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, q, job.ID)
	lines, _, _ := q.Lines(job.ID, 0)
	want := []string{"line 1 bob", "line 2 bob", "err"}
	if len(lines) != len(want) {
		t.Fatalf("lines %q", lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines %q", lines)
		}
	}
	// Env must never leak through the public view or the history list.
	all, _ := q.List(0)
	if len(all[0].Env) != 0 || len(job.Public().Env) != 0 {
		t.Fatal("env leaked")
	}
}

func TestScriptFailureMarksJobFailed(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "sf.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	job, _ := q.Enqueue("T", Spec{Command: "echo hi\nexit 3", Shell: "sh"}, nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j, _ := q.Get(job.ID); j.Done() {
			if j.Status != StatusFailed {
				t.Fatalf("status %s", j.Status)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timeout")
}

func TestTimeoutKillsScriptAndChildren(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "to.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	// The background child inherits the output pipe; the whole group must die.
	start := time.Now()
	job, _ := q.Enqueue("T", Spec{Command: "echo started\nsleep 30 &\nsleep 30\n", Shell: "sh", Timeout: time.Second}, nil)
	deadline := time.Now().Add(8 * time.Second)
	for {
		j, _ := q.Get(job.ID)
		if j.Done() {
			if j.Status != StatusFailed {
				t.Fatalf("status %s", j.Status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job was not killed by its timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
	lines, _, _ := q.Lines(job.ID, 0)
	if len(lines) < 2 || lines[0] != "started" || !strings.Contains(lines[len(lines)-1], "timed out after 1s") {
		t.Fatalf("lines %q", lines)
	}
}

func runTimeoutScript(t *testing.T, script string) (lines []string, took time.Duration) {
	t.Helper()
	q, err := Open(filepath.Join(t.TempDir(), "g.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	start := time.Now()
	job, _ := q.Enqueue("T", Spec{Command: script, Shell: "sh", Timeout: time.Second}, nil)
	deadline := time.Now().Add(12 * time.Second)
	for {
		if j, _ := q.Get(job.ID); j.Done() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
	lines, _, _ = q.Lines(job.ID, 0)
	return lines, time.Since(start)
}

func TestTimeoutLetsTrapRunBeforeKill(t *testing.T) {
	old := termGrace
	t.Cleanup(func() { termGrace = old })
	termGrace = 3 * time.Second
	lines, took := runTimeoutScript(t, "trap 'echo cleanup-done' TERM\nsleep 30 &\nwait\n")
	joined := strings.Join(lines, "|")
	if !strings.Contains(joined, "cleanup-done") {
		t.Fatalf("trap did not run: %q", joined)
	}
	if took > 3*time.Second {
		t.Fatalf("should finish right after SIGTERM, took %v", took)
	}
}

func TestTimeoutEscalatesToKillWhenTermIgnored(t *testing.T) {
	old := termGrace
	t.Cleanup(func() { termGrace = old })
	termGrace = 700 * time.Millisecond
	// TERM is ignored (and inherited by sleep), so only SIGKILL can stop it.
	lines, took := runTimeoutScript(t, "trap '' TERM\nsleep 30 &\nsleep 30\n")
	if took > 6*time.Second || took < 1500*time.Millisecond {
		t.Fatalf("expected ~1.7s (timeout + grace), took %v", took)
	}
	if !strings.Contains(lines[len(lines)-1], "timed out") {
		t.Fatalf("lines %q", lines)
	}
}

func TestWatchReplaysAndFollows(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "w.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	job, _ := q.Enqueue("T", Spec{Command: "echo one\nsleep 0.3\necho two >&2\n", Shell: "sh"}, nil)

	collect := func() (statuses, lines []string) {
		err := q.Watch(context.Background(), job.ID, func(e Event) error {
			switch e.Kind {
			case EventStatus:
				statuses = append(statuses, e.Status)
			case EventLine:
				lines = append(lines, e.Line)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	// live: attached while the job runs
	statuses, lines := collect()
	if strings.Join(lines, ",") != "one,two" || statuses[len(statuses)-1] != StatusComplete {
		t.Fatalf("live: %v %v", statuses, lines)
	}
	// replay: job already finished
	statuses, lines = collect()
	if strings.Join(lines, ",") != "one,two" || strings.Join(statuses, ",") != StatusComplete {
		t.Fatalf("replay: %v %v", statuses, lines)
	}
	// unknown job
	if err := q.Watch(context.Background(), "nope123", func(Event) error { return nil }); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	// emit error stops the watch
	stop := errors.New("client gone")
	if err := q.Watch(context.Background(), job.ID, func(Event) error { return stop }); err != stop {
		t.Fatalf("expected stop error, got %v", err)
	}
	// cancelled context stops a watch of a quiet running job
	slow, _ := q.Enqueue("T", Spec{Command: "sleep 5", Shell: "sh"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := q.Watch(ctx, slow.ID, func(Event) error { return nil }); err != context.DeadlineExceeded {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}

func TestScheduledJobWaitsUntilDue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.db")
	q, err := Open(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })

	runAt := time.Now().Add(2 * time.Second)
	j, err := q.Enqueue("T", Spec{Command: "echo hi", RunAt: runAt}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != StatusScheduled || j.RunAt == nil {
		t.Fatalf("want scheduled job with run_at, got %s %v", j.Status, j.RunAt)
	}
	time.Sleep(500 * time.Millisecond)
	if got, _ := q.Get(j.ID); got.Status != StatusScheduled {
		t.Fatalf("ran early: status %s", got.Status)
	}
	waitDone(t, q, j.ID)
	got, _ := q.Get(j.ID)
	if got.Started.Before(runAt) {
		t.Fatalf("started %s before run_at %s", got.Started, runAt)
	}

	// A time in the past (or zero) runs immediately.
	p, _ := q.Enqueue("T", Spec{Command: "echo hi", RunAt: time.Now().Add(-time.Hour)}, nil)
	if p.Status != StatusPending || p.RunAt != nil {
		t.Fatalf("past run_at should be immediate, got %s", p.Status)
	}
}

func TestCSVSavedOnSuccessAndPrunedWithJob(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	out := t.TempDir()
	q.SetOutputDir(out)
	env := sqlrun.Conn{Driver: sqlrun.DriverDuckDB, Database: ":memory:"}.Env()

	ok, _ := q.Enqueue("T", Spec{Command: "SELECT 1 AS a", Shell: ShellSQL, Env: env, CSV: true}, nil)
	bad, _ := q.Enqueue("T", Spec{Command: "SELECT 1 AS a; SELECT x FROM nope", Shell: ShellSQL, Env: env, CSV: true}, nil)
	off, _ := q.Enqueue("T", Spec{Command: "SELECT 1 AS a", Shell: ShellSQL, Env: env}, nil)
	deadline := time.Now().Add(10 * time.Second)
	for _, id := range []string{ok.ID, bad.ID, off.ID} {
		for j, _ := q.Get(id); !j.Done(); j, _ = q.Get(id) {
			if time.Now().After(deadline) {
				t.Fatal("timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if j, _ := q.Get(ok.ID); len(j.CSVFiles) != 1 || j.CSVFiles[0] != ok.ID+".csv" {
		t.Fatalf("ok job files: %v", j.CSVFiles)
	}
	if j, _ := q.Get(bad.ID); len(j.CSVFiles) != 0 {
		t.Fatalf("failed job kept files: %v", j.CSVFiles)
	}
	if j, _ := q.Get(off.ID); len(j.CSVFiles) != 0 {
		t.Fatalf("csv not requested but files saved: %v", j.CSVFiles)
	}
	if m, _ := filepath.Glob(filepath.Join(out, "*")); len(m) != 1 {
		t.Fatalf("output folder: %v", m)
	}

	if n, err := q.Prune(0); err != nil || n != 3 {
		t.Fatalf("prune: %d %v", n, err)
	}
	if m, _ := filepath.Glob(filepath.Join(out, "*")); len(m) != 0 {
		t.Fatalf("pruning left files behind: %v", m)
	}
}

func TestValidCSVName(t *testing.T) {
	for name, want := range map[string]bool{"abc123.csv": true, "immediate-ab12.csv": true, "j_2.csv": true,
		".csv": false, "../x.csv": false, "a/b.csv": false, "a.txt": false, "a b.csv": false, "": false} {
		if ValidCSVName(name) != want {
			t.Errorf("ValidCSVName(%q) != %v", name, want)
		}
	}
}
