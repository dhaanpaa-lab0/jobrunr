package backend

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/auth"
	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/config"
	"nexussds.com/jobrunr/app/persistence"
	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
)

var jobQueue *queue.Queue

func openQueue() *queue.Queue {
	dbPath := filepath.Join(persistence.SpecialFolders["data"], "jobrunr.db")
	workers := config.Workers()
	log.Infof("job queue: %d worker(s)", workers)
	q, err := queue.Open(dbPath, workers)
	if err != nil {
		log.Fatalf("failed to open job queue database %s: %v", dbPath, err)
	}
	if dir, err := filepath.Abs(persistence.SpecialFolders["output"]); err == nil {
		q.SetOutputDir(dir)
	} else {
		log.Errorf("csv output folder: %v", err)
	}
	retention := config.RetentionPeriod()
	if retention > 0 {
		log.Infof("job history: pruning finished jobs older than %s", retention)
		q.StartPruning(retention, time.Hour)
	} else {
		log.Info("job history: pruning disabled")
	}
	return q
}

// RenderCommand fills a tool's command template from the args and global
// settings, and builds its event scripts.
func RenderCommand(tool *toolmanager.Tool, args map[string]any) (toolmanager.Rendered, error) {
	settings, err := jobQueue.ListSettings()
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	globals := make(map[string]string, len(settings))
	for _, s := range settings {
		globals[s.Key] = s.Value
	}
	rendered, err := renderMain(tool, args, globals)
	if err != nil {
		return rendered, err
	}
	global, err := toolmanager.ReadGlobalHooks()
	if err != nil {
		return toolmanager.Rendered{}, fmt.Errorf("global hooks: %w", err)
	}
	var embeddedEnv []string
	if tool.UsesEmbeddedScripts() || global.Embedded() {
		if embeddedEnv, err = embeddedConnEnv(); err != nil {
			return toolmanager.Rendered{}, err
		}
		// JavaScript tools may use the stored SQLite and DuckDB connections.
		if tool.IsJS() {
			rendered.Env = append(rendered.Env, embeddedEnv...)
		}
	}
	toolBefore, toolAfter, err := tool.RenderHooks(args, globals, embeddedEnv)
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	globalBefore, globalAfter, err := global.Render(args, globals, embeddedEnv)
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	toolBF, err := tool.RenderBeforeFile(args, globals, embeddedEnv)
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	globalBF, err := global.RenderBeforeFile(args, globals, embeddedEnv)
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	for _, h := range []*queue.Hook{globalBF, toolBF} {
		if h != nil {
			rendered.BeforeFile = append(rendered.BeforeFile, *h)
		}
	}
	toolAF, err := tool.RenderAfterFile(args, globals, embeddedEnv)
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	globalAF, err := global.RenderAfterFile(args, globals, embeddedEnv)
	if err != nil {
		return toolmanager.Rendered{}, err
	}
	for _, h := range []*queue.Hook{toolAF, globalAF} {
		if h != nil {
			rendered.AfterFile = append(rendered.AfterFile, *h)
		}
	}
	// Global before, tool before ... tool after, global after.
	for _, h := range []*queue.Hook{globalBefore, toolBefore} {
		if h != nil {
			rendered.Before = append(rendered.Before, *h)
		}
	}
	for _, h := range []*queue.Hook{toolAfter, globalAfter} {
		if h != nil {
			rendered.After = append(rendered.After, *h)
		}
	}
	return rendered, nil
}

// resolveConnection turns a stored connection name into the job environment
// entries that carry it (see sqlrun.Conn.Env).
func resolveConnection(name string) ([]string, error) {
	c, err := jobQueue.GetConnection(name)
	if err != nil {
		return nil, err
	}
	return sqlrun.Conn{Driver: c.Driver, Host: c.Host, Port: c.Port, Database: c.Database, User: c.User,
		Password: c.Password, SSLMode: c.SSLMode, AuthSource: c.AuthSource, OSAuth: c.OSAuth}.Env(), nil
}

func renderMain(tool *toolmanager.Tool, args map[string]any, globals map[string]string) (toolmanager.Rendered, error) {
	if tool.IsSQL() {
		return tool.RenderSQL(args, globals, resolveConnection)
	}
	if tool.IsMongosh() {
		return tool.RenderMongosh(args, globals, resolveConnection)
	}
	return tool.Render(args, globals)
}

// storedConnectionDriver tells toolmanager the driver of a stored connection,
// so a mongosh tool naming a non-MongoDB connection is refused when saved.
func storedConnectionDriver(name string) (string, bool) {
	c, err := jobQueue.GetConnection(name)
	if err != nil {
		return "", false
	}
	d, _ := sqlrun.NormalizeDriver(c.Driver)
	return d, true
}

// embeddedConnEnv is the job Env entry listing the stored SQLite and DuckDB
// connections that JavaScript scripts may use.
func embeddedConnEnv() ([]string, error) {
	conns, err := jobQueue.ListConnections()
	if err != nil {
		return nil, err
	}
	embedded := map[string]sqlrun.EmbeddedConn{}
	for _, c := range conns {
		if d, _ := sqlrun.NormalizeDriver(c.Driver); sqlrun.IsEmbedded(d) {
			embedded[c.Name] = sqlrun.EmbeddedConn{Driver: d, Database: c.Database}
		}
	}
	entry, err := sqlrun.EncodeEmbedded(embedded)
	if err != nil {
		return nil, err
	}
	return []string{entry}, nil
}

type enqueueRequest struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
	// Optional scheduling: RunAt is an RFC 3339 timestamp; DelayHours and
	// DelayMinutes run the job that long from now. Use one or the other.
	RunAt string `json:"run_at"`
	// ToolPassword is the tool's submission password (or send it in the
	// X-Tool-Password header) for tools configured to require one.
	ToolPassword string `json:"tool_password"`
	DelayHours   int    `json:"delay_hours"`
	DelayMinutes int    `json:"delay_minutes"`
}

// pastGrace tolerates clock skew / a datetime picker that only has minute resolution.
const pastGrace = time.Minute

// ResolveRunAt turns the scheduling inputs into a start time. runAt (RFC 3339)
// and a delay are mutually exclusive; no inputs means "now" (zero time).
func ResolveRunAt(runAt string, delayHours, delayMinutes int) (time.Time, error) {
	runAt = strings.TrimSpace(runAt)
	hasDelay := delayHours != 0 || delayMinutes != 0
	switch {
	case runAt != "" && hasDelay:
		return time.Time{}, errors.New("use either a run time or a delay, not both")
	case hasDelay:
		if delayHours < 0 || delayMinutes < 0 {
			return time.Time{}, errors.New("delay cannot be negative")
		}
		return time.Now().Add(time.Duration(delayHours)*time.Hour + time.Duration(delayMinutes)*time.Minute), nil
	case runAt != "":
		t, err := time.Parse(time.RFC3339, runAt)
		if err != nil {
			return time.Time{}, errors.New("run time must be an RFC 3339 timestamp, e.g. 2026-12-25T09:30:00Z")
		}
		if t.Before(time.Now().Add(-pastGrace)) {
			return time.Time{}, errors.New("run time is in the past")
		}
		return t, nil
	}
	return time.Time{}, nil
}

// Errors returned by EnqueueTool; anything else is an internal failure.
var (
	ErrToolNotFound = errors.New("tool not found")
	ErrBadCommand   = errors.New("cannot build command")
	// ErrSubmitDenied: the tool has a submission password and it was missing or wrong.
	ErrSubmitDenied = toolmanager.ErrSubmitPassword
	// ErrAuthRequired: the caller sent no credentials and the tool has no
	// submission password that could stand in for them.
	ErrAuthRequired = errors.New("authentication required")
)

// SubmitOptions fills the credential-related options from the request's principal.
func SubmitOptions(p *auth.Principal, opt EnqueueOptions) EnqueueOptions {
	opt.SubmittedBy = p.SubmittedBy()
	opt.SkipSubmitPassword = p.BypassesToolPassword()
	opt.RequireSubmitPassword = p != nil && p.Via == "anonymous"
	return opt
}

// EnqueueOptions are the optional extras for EnqueueTool.
type EnqueueOptions struct {
	RunAt time.Time // zero = as soon as possible

	// SubmitPassword is the tool's submission password, if the tool has one.
	SubmitPassword string

	// SubmittedBy is recorded on the job (see queue.Job.SubmittedBy).
	SubmittedBy string
	// SkipSubmitPassword lets an authenticated operator submit a protected
	// tool without its password.
	SkipSubmitPassword bool
	// RequireSubmitPassword is for callers with no credentials of their own:
	// the tool must have a submission password and it must match.
	RequireSubmitPassword bool
}

// EnqueueTool renders a tool's command from args and the global settings and
// puts it on the job queue. It wraps ErrToolNotFound or ErrBadCommand for
// problems the caller can fix. A zero RunAt runs the job as soon as possible;
// a future one holds it as "scheduled" until then.
func EnqueueTool(toolName string, args map[string]any, opt EnqueueOptions) (*queue.Job, error) {
	tool := toolmanager.GetTool(toolName)
	if tool == nil {
		return nil, ErrToolNotFound
	}
	if opt.RequireSubmitPassword && !tool.SubmitProtected() {
		return nil, ErrAuthRequired
	}
	if !opt.SkipSubmitPassword {
		if err := tool.CheckSubmitPassword(opt.SubmitPassword); err != nil {
			return nil, err
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	rendered, err := RenderCommand(tool, args)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCommand, err)
	}
	return jobQueue.Enqueue(strings.ToUpper(strings.TrimSpace(toolName)),
		queue.Spec{Command: rendered.Command, Shell: rendered.Shell, Env: rendered.Env, Before: rendered.Before, After: rendered.After, BeforeFile: rendered.BeforeFile, AfterFile: rendered.AfterFile, Timeout: rendered.Timeout, RunAt: opt.RunAt, CSV: rendered.CSV, SubmittedBy: opt.SubmittedBy}, args)
}

// ToolPasswordHeader carries a protected tool's submission password.
const ToolPasswordHeader = "X-Tool-Password"

// toolPassword prefers the header over the body field.
func toolPassword(ctx *fiber.Ctx, body string) string {
	if h := ctx.Get(ToolPasswordHeader); h != "" {
		return h
	}
	return body
}

// POST /api/jobs {"tool": "...", "args": {...}} -> {"job_id": "a1b2c3d"}
func enqueueJobHandler(ctx *fiber.Ctx) error {
	var req enqueueRequest
	if err := ctx.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	runAt, err := ResolveRunAt(req.RunAt, req.DelayHours, req.DelayMinutes)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	}
	job, err := EnqueueTool(req.Tool, req.Args, SubmitOptions(auth.PrincipalOf(ctx), EnqueueOptions{RunAt: runAt, SubmitPassword: toolPassword(ctx, req.ToolPassword)}))
	switch {
	case errors.Is(err, ErrAuthRequired):
		ctx.Set(fiber.HeaderWWWAuthenticate, `Bearer realm="jobrunr"`)
		return fiber.NewError(fiber.StatusUnauthorized, "authentication required: send a bearer token, an operator password (HTTP Basic), or the tool's submission password in the "+ToolPasswordHeader+" header")
	case errors.Is(err, ErrToolNotFound):
		return fiber.NewError(fiber.StatusNotFound, "tool not found")
	case errors.Is(err, ErrSubmitDenied):
		ctx.Set(fiber.HeaderWWWAuthenticate, `X-Tool-Password realm="tool"`)
		return fiber.NewError(fiber.StatusUnauthorized, "this tool requires its submission password: send it in the "+ToolPasswordHeader+" header or the tool_password field")
	case errors.Is(err, ErrBadCommand):
		return fiber.NewError(fiber.StatusBadRequest, strings.TrimPrefix(err.Error(), ErrBadCommand.Error()+": "))
	case err != nil:
		log.Errorf("enqueue failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not queue job")
	}
	return ctx.Status(fiber.StatusAccepted).JSON(fiber.Map{"job_id": job.ID, "status": job.Status, "run_at": job.RunAt})
}

// GET /api/jobs?limit=100 -> newest-first list of jobs (default 100, max 1000)
func listJobsHandler(ctx *fiber.Ctx) error {
	limit := ctx.QueryInt("limit", 100)
	if limit < 1 || limit > 1000 {
		limit = 100
	}
	jobs, err := jobQueue.List(limit)
	if err != nil {
		log.Errorf("list jobs failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not list jobs")
	}
	return ctx.JSON(jobs)
}

func getJobHandler(ctx *fiber.Ctx) error {
	job, err := jobQueue.Get(ctx.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "job not found")
	}
	return ctx.JSON(job.Public())
}

// GET /api/jobs/:id/csv?result=1 downloads a finished SQL/MongoDB job's result
// set as CSV. Jobs whose tool has csv enabled list their files in "csv_files";
// a script with several result sets has one file each (result=2, 3, ...).
func getJobCSVHandler(ctx *fiber.Ctx) error {
	job, err := jobQueue.Get(ctx.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "job not found")
	}
	if !job.CSV {
		return fiber.NewError(fiber.StatusNotFound, "this job does not produce CSV (enable csv on its SQL/MongoDB tool)")
	}
	if !job.Done() {
		return fiber.NewError(fiber.StatusConflict, "job has not finished yet")
	}
	if len(job.CSVFiles) == 0 {
		return fiber.NewError(fiber.StatusNotFound, "job produced no CSV output (it failed or returned no result set)")
	}
	n := ctx.QueryInt("result", 1)
	if n < 1 || n > len(job.CSVFiles) {
		return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("result must be between 1 and %d", len(job.CSVFiles)))
	}
	return SendCSV(ctx, job.CSVFiles[n-1])
}

// SendCSV serves a saved CSV file from the output folder as a download.
func SendCSV(ctx *fiber.Ctx, name string) error {
	if !queue.ValidCSVName(name) {
		return fiber.NewError(fiber.StatusNotFound, "file not found")
	}
	return SendOutputFile(ctx, name)
}

// GET /api/jobs/:id/output -> {"job_id","status","lines":[...]} (stored output so far)
func getJobOutputHandler(ctx *fiber.Ctx) error {
	job, err := jobQueue.Get(ctx.Params("id"))
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "job not found")
	}
	lines, _, err := jobQueue.Lines(job.ID, 0)
	if err != nil {
		log.Errorf("read output failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not read job output")
	}
	if lines == nil {
		lines = []string{}
	}
	return ctx.JSON(fiber.Map{"job_id": job.ID, "status": job.Status, "done": job.Done(), "lines": lines})
}

// GET /api/settings -> [{"key":"...","value":"..."}] sorted by key
func listSettingsHandler(ctx *fiber.Ctx) error {
	settings, err := jobQueue.ListSettings()
	if err != nil {
		log.Errorf("list settings failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not list settings")
	}
	return ctx.JSON(settings)
}

// PUT /api/settings/:key {"value":"..."} creates or updates a setting
func putSettingHandler(ctx *fiber.Ctx) error {
	var body struct {
		Value string `json:"value"`
	}
	if err := ctx.BodyParser(&body); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	key := ctx.Params("key")
	if err := jobQueue.SetSetting(key, body.Value); err != nil {
		if errors.Is(err, queue.ErrInvalidKey) || errors.Is(err, queue.ErrValueTooLong) {
			return fiber.NewError(fiber.StatusBadRequest, err.Error())
		}
		log.Errorf("save setting failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not save setting")
	}
	return ctx.JSON(queue.Setting{Key: key, Value: body.Value})
}

// DELETE /api/settings/:key
func deleteSettingHandler(ctx *fiber.Ctx) error {
	if err := jobQueue.DeleteSetting(ctx.Params("key")); err != nil {
		log.Errorf("delete setting failed: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not delete setting")
	}
	return ctx.SendStatus(fiber.StatusNoContent)
}

// Queue returns the job queue opened by SetupRoutes (nil before that).
func Queue() *queue.Queue { return jobQueue }
