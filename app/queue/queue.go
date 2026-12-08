// Package queue implements a persistent, single-worker job queue on BoltDB.
package queue

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2/log"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
	"nexussds.com/jobrunr/app/jsrun"
	"nexussds.com/jobrunr/app/luarun"
	"nexussds.com/jobrunr/app/sqlrun"
)

const (
	StatusScheduled = "scheduled" // waiting for its RunAt time
	StatusPending   = "pending"
	StatusRunning   = "running"
	StatusComplete  = "complete"
	StatusFailed    = "failed"

	jobIDLength = 7
	base36      = "0123456789abcdefghijklmnopqrstuvwxyz"
)

var (
	bucketJobs      = []byte("jobs")      // id -> Job JSON
	bucketPending   = []byte("pending")   // seq -> id (FIFO)
	bucketOutput    = []byte("output")    // id -> nested bucket (seq -> line)
	bucketSettings  = []byte("settings")  // key -> value (global settings)
	bucketScheduled = []byte("scheduled") // runAt unix nanos (8 bytes) + id -> id
	bucketAuth      = []byte("auth")      // authentication config and sessions (see auth.go)

	ErrNotFound = errors.New("job not found")
)

type Job struct {
	ID             string         `json:"id"`
	Tool           string         `json:"tool"`
	Command        string         `json:"command"` // command line, or script text when Shell is set
	Shell          string         `json:"shell,omitempty"`
	TimeoutSeconds int            `json:"timeout_seconds,omitempty"`
	Env            []string       `json:"env,omitempty"` // never sent to API clients; see Public()
	Args           map[string]any `json:"args"`
	Status         string         `json:"status"`
	Created        time.Time      `json:"created"`
	Before         []Hook         `json:"before_hooks,omitempty"`      // event scripts run before the job; never sent to API clients
	After          []Hook         `json:"after_hooks,omitempty"`       // event scripts run after the job; never sent to API clients
	AfterFile      []Hook         `json:"after_file_hooks,omitempty"`  // event scripts run after each CSV file is created; never sent to API clients
	BeforeFile     []Hook         `json:"before_file_hooks,omitempty"` // event scripts run before each CSV file is created; never sent to API clients
	CSV            bool           `json:"csv,omitempty"`               // save SQL/MongoDB results as CSV
	CSVFiles       []string       `json:"csv_files,omitempty"`         // saved files (names inside the output folder)
	SubmittedBy    string         `json:"submitted_by,omitempty"`      // who queued the job (user name, or a credential label)
	RunAt          *time.Time     `json:"run_at,omitempty"`            // when a scheduled job becomes eligible to run
	Started        *time.Time     `json:"started,omitempty"`
	Finished       *time.Time     `json:"finished,omitempty"`
}

// Public returns a copy that is safe to send to API clients (no environment).
func (j Job) Public() Job {
	j.Env, j.Before, j.After, j.BeforeFile, j.AfterFile = nil, nil, nil, nil, nil
	return j
}

// MaxPasswordLen is bcrypt's input limit; longer passwords would be silently truncated.
const MaxPasswordLen = 72

// MinPasswordLen is the shortest accepted password.
const MinPasswordLen = 6

// HashPassword returns the bcrypt hash of a password (used for tool submission passwords).
func HashPassword(pw string) (string, error) {
	if len(pw) < MinPasswordLen {
		return "", fmt.Errorf("password must be at least %d characters", MinPasswordLen)
	}
	if len(pw) > MaxPasswordLen {
		return "", fmt.Errorf("password must be at most %d bytes", MaxPasswordLen)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

// Spec describes what a job runs.
type Spec struct {
	Command string
	Shell   string
	Env     []string
	Timeout time.Duration // 0 = no limit
	CSV     bool          // SQL/MongoDB jobs: also save results as CSV files in the output folder
	Before  []Hook        // event scripts run before the job, in order (a failure fails the job)
	After   []Hook        // event scripts run after the job, in order, with its status
	// BeforeFile scripts run, in order, before each CSV file is created in the
	// output folder; a failure discards the file and fails the job.
	BeforeFile []Hook
	// AfterFile scripts run, in order, after each CSV file is created; a failure
	// is reported in the output but leaves the file and the job's status alone.
	AfterFile []Hook
	RunAt     time.Time // zero (or not in the future) = run as soon as a worker is free

	SubmittedBy string // recorded on the job as submitted_by
}

// NewCmd builds the process for a spec: a script runs as `shell -c script`,
// a plain command is split on whitespace and executed directly.
func NewCmd(ctx context.Context, command, shell string, env []string) (*exec.Cmd, error) {
	var cmd *exec.Cmd
	if shell != "" {
		cmd = exec.CommandContext(ctx, shell, "-c", command)
	} else {
		parts := strings.Fields(command)
		if len(parts) == 0 {
			return nil, errors.New("empty command")
		}
		cmd = exec.CommandContext(ctx, parts[0], parts[1:]...)
	}
	configureProcess(cmd)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	return cmd, nil
}

// ShellSQL marks a job whose Command is a PostgreSQL script rather than a
// process: it runs in-process (see ExecSQL) against the connection carried in Env.
const ShellSQL = "@sql"

// ExecSQL runs a SQL script against the connection exported in env (see
// sqlrun.Conn.Env), emitting result tables and messages line by line.
func ExecSQL(ctx context.Context, script string, env []string, emit func(string)) error {
	conn, ok := sqlrun.ConnFromEnv(env)
	if !ok {
		return errors.New("no database connection for this SQL job")
	}
	return sqlrun.Run(ctx, conn, script, emit)
}

// ShellLua marks a job whose Command is a Lua script run in-process (see
// luarun); its parameters and globals travel in Env (luarun.EncodeInput).
const ShellLua = "@lua"

// ExecLua runs a Lua script, emitting its output line by line.
func ExecLua(ctx context.Context, script string, env []string, emit func(string)) error {
	in, err := luarun.DecodeInput(env)
	if err != nil {
		return err
	}
	in.Env = env
	return luarun.Run(ctx, script, in, emit)
}

// ShellJS marks a job whose Command is a JavaScript run in-process (see
// jsrun); its parameters and globals travel in Env (jsrun.EncodeInput).
const ShellJS = "@js"

// ExecJS runs a JavaScript, emitting its output line by line.
func ExecJS(ctx context.Context, script string, env []string, emit func(string)) error {
	in, err := jsrun.DecodeInput(env)
	if err != nil {
		return err
	}
	in.Env = env
	return jsrun.Run(ctx, script, in, emit)
}

// ExecInProcess runs jobs that are not processes (SQL, Lua, JavaScript). ok is false when
// shell names neither.
func ExecInProcess(ctx context.Context, shell, script string, env []string, emit func(string)) (err error, ok bool) {
	switch shell {
	case ShellSQL:
		return ExecSQL(ctx, script, env, emit), true
	case ShellLua:
		return ExecLua(ctx, script, env, emit), true
	case ShellJS:
		return ExecJS(ctx, script, env, emit), true
	}
	return nil, false
}

func (j *Job) Done() bool { return j.Status == StatusComplete || j.Status == StatusFailed }

type Queue struct {
	db        *bolt.DB
	wake      chan struct{}
	mu        sync.Mutex
	stop      chan struct{}
	stopOnce  sync.Once
	secretKey []byte       // encrypts connection passwords at rest
	keyMu     sync.RWMutex // guards secretKey (Rekey replaces it)
	keySource string       // KeySourceEnv or KeySourceFile
	keyPath   string
	outputDir string        // where CSV results are written ("" = CSV disabled)
	notify    chan struct{} // closed and replaced whenever a job changes or emits output
}

// Open opens (or creates) the database, fails jobs interrupted by a previous
// shutdown and starts the given number of workers (minimum 1).
func Open(path string, workers int) (*Queue, error) {
	if workers < 1 {
		workers = 1
	}
	key, keySource, keyPath, err := loadSecretKey(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	db, err := bolt.Open(filepath.Clean(path), 0o600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	q := &Queue{db: db, secretKey: key, keySource: keySource, keyPath: keyPath, wake: make(chan struct{}, 1024), notify: make(chan struct{}), stop: make(chan struct{})}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bucketJobs, bucketPending, bucketOutput, bucketSettings, bucketConnections, bucketScheduled, bucketAuth} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	if err := q.encryptStoredConnections(); err != nil {
		db.Close()
		return nil, err
	}
	if err := q.recover(); err != nil {
		db.Close()
		return nil, err
	}
	go q.scheduler()
	for i := 0; i < workers; i++ {
		go q.worker()
		q.wake <- struct{}{} // each worker drains anything left over from before
	}
	return q, nil
}

// SetOutputDir sets the folder CSV results are written to. Jobs that ask for
// CSV while it is unset just run without it. Pruning a job deletes its files.
func (q *Queue) SetOutputDir(dir string) {
	q.mu.Lock()
	q.outputDir = dir
	q.mu.Unlock()
}

// OutputDir returns the folder set by SetOutputDir.
func (q *Queue) OutputDir() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.outputDir
}

func (q *Queue) Close() error {
	q.stopOnce.Do(func() { close(q.stop) })
	return q.db.Close()
}

// Prune deletes finished jobs (and their stored output) that completed more
// than maxAge ago. Pending and running jobs are never removed. It returns the
// number of jobs deleted.
func (q *Queue) Prune(maxAge time.Duration) (int, error) {
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	err := q.db.Update(func(tx *bolt.Tx) error {
		jobs := tx.Bucket(bucketJobs)
		output := tx.Bucket(bucketOutput)
		var expired [][]byte
		err := jobs.ForEach(func(k, v []byte) error {
			var j Job
			if err := json.Unmarshal(v, &j); err != nil {
				return nil
			}
			if j.Done() && j.Finished != nil && j.Finished.Before(cutoff) {
				expired = append(expired, append([]byte(nil), k...))
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, id := range expired {
			var j Job
			if raw := jobs.Get(id); raw != nil && json.Unmarshal(raw, &j) == nil {
				q.removeCSV(j.CSVFiles)
			}
			if err := jobs.Delete(id); err != nil {
				return err
			}
			if output.Bucket(id) != nil {
				if err := output.DeleteBucket(id); err != nil {
					return err
				}
			}
			removed++
		}
		return nil
	})
	q.sweepImmediateCSV(cutoff)
	if removed > 0 {
		q.broadcast()
	}
	return removed, err
}

// sweepImmediateCSV deletes CSV files from Execute Immediate runs (they have no
// job record to prune them with) once they are older than cutoff.
func (q *Queue) sweepImmediateCSV(cutoff time.Time) {
	dir := q.OutputDir()
	if dir == "" {
		return
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "immediate-*.csv"))
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.ModTime().Before(cutoff) {
			os.Remove(m)
		}
	}
}

// removeCSV deletes saved CSV files; names are validated so a tampered record
// cannot reach outside the output folder.
func (q *Queue) removeCSV(files []string) {
	dir := q.OutputDir()
	if dir == "" {
		return
	}
	for _, f := range files {
		if ValidCSVName(f) {
			os.Remove(filepath.Join(dir, f))
		}
	}
}

// ValidCSVName reports whether name is a plain CSV file name (no path parts).
func ValidCSVName(name string) bool {
	if !strings.HasSuffix(name, ".csv") || len(name) > 100 || len(name) == len(".csv") {
		return false
	}
	for _, r := range strings.TrimSuffix(name, ".csv") {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// StartPruning prunes immediately and then every interval until the queue is
// closed. A non-positive maxAge disables pruning.
func (q *Queue) StartPruning(maxAge, interval time.Duration) {
	if maxAge <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if n, err := q.Prune(maxAge); err != nil {
				log.Errorf("queue: prune failed: %v", err)
			} else if n > 0 {
				log.Infof("queue: pruned %d job(s) older than %s", n, maxAge)
			}
			select {
			case <-ticker.C:
			case <-q.stop:
				return
			}
		}
	}()
}

// recover marks jobs that were running at shutdown as failed (their output is
// incomplete and re-running a command could have side effects).
func (q *Queue) recover() error {
	return q.db.Update(func(tx *bolt.Tx) error {
		jobs := tx.Bucket(bucketJobs)
		return jobs.ForEach(func(k, v []byte) error {
			var j Job
			if err := json.Unmarshal(v, &j); err != nil || j.Status != StatusRunning {
				return nil
			}
			now := time.Now()
			j.Status, j.Finished = StatusFailed, &now
			data, _ := json.Marshal(j)
			appendLine(tx, j.ID, "Error: server restarted while job was running")
			return jobs.Put(k, data)
		})
	})
}

func newID() (string, error) {
	var sb strings.Builder
	max := big.NewInt(int64(len(base36)))
	for range jobIDLength {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		sb.WriteByte(base36[n.Int64()])
	}
	return sb.String(), nil
}

// NormalizeID lower-cases and trims user-entered job numbers.
func NormalizeID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// Enqueue stores a job and returns its 7-character base36 id.
func (q *Queue) Enqueue(tool string, spec Spec, args map[string]any) (*Job, error) {
	var job *Job
	err := q.db.Update(func(tx *bolt.Tx) error {
		jobs := tx.Bucket(bucketJobs)
		var id string
		for attempt := 0; ; attempt++ {
			if attempt > 20 {
				return errors.New("could not allocate a unique job id")
			}
			candidate, err := newID()
			if err != nil {
				return err
			}
			if jobs.Get([]byte(candidate)) == nil {
				id = candidate
				break
			}
		}
		job = &Job{ID: id, Tool: tool, Command: spec.Command, Shell: spec.Shell, Env: spec.Env, Before: spec.Before, After: spec.After, BeforeFile: spec.BeforeFile, AfterFile: spec.AfterFile, CSV: spec.CSV, TimeoutSeconds: int(spec.Timeout / time.Second), Args: args, Status: StatusPending, Created: time.Now(), SubmittedBy: spec.SubmittedBy}
		delayed := spec.RunAt.After(job.Created)
		if delayed {
			runAt := spec.RunAt
			job.Status, job.RunAt = StatusScheduled, &runAt
		}
		data, err := json.Marshal(job)
		if err != nil {
			return err
		}
		if err := jobs.Put([]byte(id), data); err != nil {
			return err
		}
		if delayed {
			return tx.Bucket(bucketScheduled).Put(scheduleKey(spec.RunAt, id), []byte(id))
		}
		pending := tx.Bucket(bucketPending)
		seq, _ := pending.NextSequence()
		return pending.Put(itob(seq), []byte(id))
	})
	if err != nil {
		return nil, err
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
	q.broadcast()
	return job, nil
}

func scheduleKey(t time.Time, id string) []byte {
	return append(itob(uint64(t.UnixNano())), id...)
}

// releaseDue moves scheduled jobs whose time has come onto the pending queue.
// It returns how many were released and when the next one is due (zero if none).
func (q *Queue) releaseDue() (released int, next time.Time) {
	now := time.Now()
	q.db.Update(func(tx *bolt.Tx) error {
		sched, jobs, pending := tx.Bucket(bucketScheduled), tx.Bucket(bucketJobs), tx.Bucket(bucketPending)
		c := sched.Cursor()
		for k, v := c.First(); k != nil; k, v = c.First() {
			at := time.Unix(0, int64(binary.BigEndian.Uint64(k[:8])))
			if at.After(now) {
				next = at
				return nil
			}
			id := append([]byte(nil), v...)
			if err := c.Delete(); err != nil {
				return err
			}
			var j Job
			if raw := jobs.Get(id); raw == nil || json.Unmarshal(raw, &j) != nil || j.Status != StatusScheduled {
				continue
			}
			j.Status = StatusPending
			data, _ := json.Marshal(j)
			if err := jobs.Put(id, data); err != nil {
				return err
			}
			seq, _ := pending.NextSequence()
			if err := pending.Put(itob(seq), id); err != nil {
				return err
			}
			released++
		}
		return nil
	})
	return
}

// scheduler releases scheduled jobs when they come due; it also covers jobs
// persisted before a restart. Polls at least once a second so newly scheduled
// jobs with earlier times are never missed for long.
func (q *Queue) scheduler() {
	for {
		if n, _ := q.releaseDue(); n > 0 {
			q.broadcast()
			for range n {
				select {
				case q.wake <- struct{}{}:
				default:
				}
			}
		}
		select {
		case <-time.After(time.Second):
		case <-q.stop:
			return
		}
	}
}

func (q *Queue) Get(id string) (*Job, error) {
	var job Job
	err := q.db.View(func(tx *bolt.Tx) error {
		v := tx.Bucket(bucketJobs).Get([]byte(NormalizeID(id)))
		if v == nil {
			return ErrNotFound
		}
		return json.Unmarshal(v, &job)
	})
	if err != nil {
		return nil, err
	}
	return &job, nil
}

// List returns up to limit jobs, newest first.
func (q *Queue) List(limit int) ([]Job, error) {
	jobs := []Job{}
	err := q.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketJobs).ForEach(func(_, v []byte) error {
			var j Job
			if err := json.Unmarshal(v, &j); err != nil {
				return nil // skip unreadable records
			}
			jobs = append(jobs, j.Public())
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(jobs, func(a, b int) bool { return jobs[a].Created.After(jobs[b].Created) })
	if limit > 0 && len(jobs) > limit {
		jobs = jobs[:limit]
	}
	return jobs, nil
}

// Lines returns stored output lines with sequence number greater than after.
func (q *Queue) Lines(id string, after uint64) (lines []string, last uint64, err error) {
	last = after
	err = q.db.View(func(tx *bolt.Tx) error {
		ob := tx.Bucket(bucketOutput).Bucket([]byte(id))
		if ob == nil {
			return nil
		}
		c := ob.Cursor()
		for k, v := c.Seek(itob(after + 1)); k != nil; k, v = c.Next() {
			lines = append(lines, string(v))
			last = binary.BigEndian.Uint64(k)
		}
		return nil
	})
	return
}

// Changed returns a channel that is closed the next time any job changes.
func (q *Queue) Changed() <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.notify
}

func (q *Queue) broadcast() {
	q.mu.Lock()
	close(q.notify)
	q.notify = make(chan struct{})
	q.mu.Unlock()
}

func itob(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

func appendLine(tx *bolt.Tx, id, line string) error {
	ob, err := tx.Bucket(bucketOutput).CreateBucketIfNotExists([]byte(id))
	if err != nil {
		return err
	}
	seq, _ := ob.NextSequence()
	return ob.Put(itob(seq), []byte(line))
}

func (q *Queue) addLine(id, line string) {
	if err := q.db.Update(func(tx *bolt.Tx) error { return appendLine(tx, id, line) }); err != nil {
		log.Errorf("queue: failed to store output for %s: %v", id, err)
	}
	q.broadcast()
}

func (q *Queue) update(id string, fn func(*Job)) {
	err := q.db.Update(func(tx *bolt.Tx) error {
		jobs := tx.Bucket(bucketJobs)
		var j Job
		if err := json.Unmarshal(jobs.Get([]byte(id)), &j); err != nil {
			return err
		}
		fn(&j)
		data, err := json.Marshal(j)
		if err != nil {
			return err
		}
		return jobs.Put([]byte(id), data)
	})
	if err != nil {
		log.Errorf("queue: failed to update job %s: %v", id, err)
	}
	q.broadcast()
}

// next pops the oldest pending job id, or "" if the queue is empty.
func (q *Queue) next() string {
	var id string
	q.db.Update(func(tx *bolt.Tx) error {
		c := tx.Bucket(bucketPending).Cursor()
		k, v := c.First()
		if k == nil {
			return nil
		}
		id = string(v)
		return c.Delete()
	})
	return id
}

func (q *Queue) worker() {
	for range q.wake {
		for id := q.next(); id != ""; id = q.next() {
			q.run(id)
		}
	}
}

func (q *Queue) run(id string) {
	job, err := q.Get(id)
	if err != nil {
		log.Errorf("queue: %v", err)
		return
	}
	now := time.Now()
	q.update(id, func(j *Job) { j.Status, j.Started = StatusRunning, &now })

	timeout := time.Duration(job.TimeoutSeconds) * time.Second
	hookEvent := func(name, status string) HookEvent {
		return HookEvent{Name: name, ToolName: job.Tool, JobID: id, JobStatus: status}
	}
	finish := func(status string) {
		// The after script sees the final status; its own failure is reported but
		// does not change the job's result. It runs before the status flips so
		// its output is complete by the time the job shows as finished.
		// RunHookSteps reports each failure in the output itself.
		_ = RunHookSteps(job.After, hookEvent("after", status), timeout, func(l string) { q.addLine(id, l) })
		end := time.Now()
		q.update(id, func(j *Job) { j.Status, j.Finished = status, &end })
	}

	if err := RunHookSteps(job.Before, hookEvent("before", ""), timeout, func(l string) { q.addLine(id, l) }); err != nil {
		q.addLine(id, "Error: "+err.Error())
		finish(StatusFailed)
		return
	}

	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	if job.TimeoutSeconds > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(job.TimeoutSeconds)*time.Second)
	}
	defer cancel()
	var csvOut *sqlrun.CSVOutput
	if job.CSV && job.Shell == ShellSQL && q.OutputDir() != "" {
		csvOut = sqlrun.NewCSVOutput(q.OutputDir(), job.ID)
		csvOut.BeforeFile = BeforeFileFunc(job.BeforeFile, job.Tool, id, timeout)
		csvOut.AfterFile = AfterFileFunc(job.AfterFile, job.Tool, id, timeout)
		ctx = sqlrun.WithCSV(ctx, csvOut)
	}
	// saveCSV keeps the files of a successful job (recorded on the job) and
	// deletes the partial output of a failed one.
	saveCSV := func(ok bool) {
		if csvOut == nil {
			return
		}
		if files := csvOut.Close(ok); len(files) > 0 {
			q.update(id, func(j *Job) { j.CSVFiles = files })
		}
	}
	if err, inProcess := ExecInProcess(ctx, job.Shell, job.Command, job.Env, func(line string) { q.addLine(id, line) }); inProcess {
		// CSV files are recorded before the status flips, so anyone who sees
		// the job finished also sees its files.
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			saveCSV(false)
			q.addLine(id, fmt.Sprintf("Error: timed out after %s and was stopped", time.Duration(job.TimeoutSeconds)*time.Second))
			finish(StatusFailed)
		case err != nil:
			saveCSV(false)
			q.addLine(id, "Error: "+err.Error())
			finish(StatusFailed)
		default:
			saveCSV(true)
			finish(StatusComplete)
		}
		return
	}
	cmd, err := NewCmd(ctx, job.Command, job.Shell, job.Env)
	if err != nil {
		q.addLine(id, "Error: "+err.Error())
		finish(StatusFailed)
		return
	}
	// Merge stderr into stdout through one pipe so ordering is preserved and
	// there is a single reader.
	pr, pw := ioPipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		q.addLine(id, "Error: "+err.Error())
		finish(StatusFailed)
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanLines(pr, func(line string) { q.addLine(id, line) })
	}()
	waitErr := cmd.Wait()
	pw.Close() // lets the reader hit EOF once the child's output is drained
	<-done
	pr.Close()
	if ctx.Err() == context.DeadlineExceeded {
		q.addLine(id, fmt.Sprintf("Error: timed out after %s and was stopped", time.Duration(job.TimeoutSeconds)*time.Second))
		finish(StatusFailed)
		return
	}
	if waitErr != nil {
		q.addLine(id, fmt.Sprintf("Error: %v", waitErr))
		finish(StatusFailed)
		return
	}
	finish(StatusComplete)
}
