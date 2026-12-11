package backend

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"io"
	"nexussds.com/jobrunr/app/backend/toolmanager"
	"nexussds.com/jobrunr/app/queue"
	"nexussds.com/jobrunr/app/sqlrun"
	"os"
	"strings"
)

// SetupRoutes configures all API routes for the application
func SetupRoutes(app *fiber.App) {
	api := app.Group("/api")
	api.Get("/available_tools", availableToolsHandler)
	api.Get("/selected_tool/:tool", selectedToolHandler)

	api.Get("/tool_files", listToolFilesHandler)
	api.Post("/tool_files", createToolFileHandler)
	api.Get("/tool_files/:name", getToolFileHandler)
	api.Put("/tool_files/:name", updateToolFileHandler)
	api.Delete("/tool_files/:name", deleteToolFileHandler)
	api.Get("/global_hooks", getGlobalHooksHandler)
	api.Put("/global_hooks", putGlobalHooksHandler)

	jobQueue = openQueue()
	toolmanager.ConnectionDriverLookup = storedConnectionDriver
	api.Post("/jobs", enqueueJobHandler)
	api.Get("/jobs", listJobsHandler)
	api.Get("/jobs/:id", getJobHandler)
	api.Get("/jobs/:id/output", getJobOutputHandler)
	api.Get("/jobs/:id/csv", getJobCSVHandler)
	api.Get("/settings", listSettingsHandler)
	api.Put("/settings/:key", putSettingHandler)
	api.Delete("/settings/:key", deleteSettingHandler)
	api.Get("/editors", listEditorsHandler)
	api.Post("/editors/launch", LaunchEditorHandler)
	api.Put("/editors/:id", putEditorHandler)
	api.Delete("/editors/:id", deleteEditorHandler)
	api.Put("/editor_settings", putEditorSettingsHandler)
	api.Get("/connections", listConnectionsHandler)
	api.Put("/connections/:name", putConnectionHandler)
	api.Delete("/connections/:name", deleteConnectionHandler)
}

func selectedToolHandler(ctx *fiber.Ctx) error {
	tool := ctx.Params("tool")
	tool = strings.ToUpper(tool)
	tool = strings.TrimSpace(tool)
	tools := toolmanager.GetTools()
	if _, exists := tools[tool]; exists {
		return ctx.JSON(tools[tool])
	} else {
		return ctx.JSON(fiber.Map{
			"msg": "Tool not found",
		})
	}
}

func availableToolsHandler(ctx *fiber.Ctx) error {
	return ctx.JSON(toolmanager.GetToolDecodes())
}

// StreamCommand runs a rendered tool and passes every output line to emit.
// It reports false (after emitting an "Error: ..." line) if the command could
// not be started, timed out or exited with an error.
func StreamCommand(rendered toolmanager.Rendered, emit func(line string)) bool {
	ok, _ := StreamCommandCSV(rendered, emit)
	return ok
}

// StreamCommandCSV is StreamCommand that also returns the CSV files saved for
// a SQL/MongoDB tool with csv enabled (names in the output folder, kept only
// when the run succeeded). Immediate runs have no job, so the files are named
// immediate-<random>.csv.
func StreamCommandCSV(rendered toolmanager.Rendered, emit func(line string)) (bool, []string) {
	if len(rendered.Before) == 0 && len(rendered.After) == 0 && len(rendered.BeforeFile) == 0 && len(rendered.AfterFile) == 0 {
		return streamMain(rendered, emit, "")
	}
	// Event scripts: an immediate run has no job, so it gets a made-up job id.
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	ev := queue.HookEvent{Name: "before", ToolName: rendered.ToolName, JobID: "immediate-" + hex.EncodeToString(b)}
	ok, files := false, []string(nil)
	if err := queue.RunHookSteps(rendered.Before, ev, rendered.Timeout, emit); err != nil {
		emit("Error: " + err.Error())
	} else {
		ok, files = streamMain(rendered, emit, ev.JobID)
	}
	ev.Name, ev.JobStatus = "after", queue.StatusFailed
	if ok {
		ev.JobStatus = queue.StatusComplete
	}
	_ = queue.RunHookSteps(rendered.After, ev, rendered.Timeout, emit) // reports its own errors
	return ok, files
}

func streamMain(rendered toolmanager.Rendered, emit func(line string), jobID string) (bool, []string) {
	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	var csvOut *sqlrun.CSVOutput
	if rendered.CSV && rendered.Shell == queue.ShellSQL && jobQueue.OutputDir() != "" {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		prefix := "immediate-" + hex.EncodeToString(b)
		csvOut = sqlrun.NewCSVOutput(jobQueue.OutputDir(), prefix)
		if jobID == "" {
			jobID = prefix
		}
		csvOut.BeforeFile = queue.BeforeFileFunc(rendered.BeforeFile, rendered.ToolName, jobID, rendered.Timeout)
		csvOut.AfterFile = queue.AfterFileFunc(rendered.AfterFile, rendered.ToolName, jobID, rendered.Timeout)
		ctx = sqlrun.WithCSV(ctx, csvOut)
	}
	ok := streamCommand(ctx, cancel, rendered, emit)
	if csvOut != nil {
		return ok, csvOut.Close(ok)
	}
	return ok, nil
}

func streamCommand(ctx context.Context, cancel context.CancelFunc, rendered toolmanager.Rendered, emit func(line string)) bool {
	if rendered.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, rendered.Timeout)
	}
	defer cancel()

	fail := func(err error) bool {
		log.Errorf("Command failed: %v", err)
		emit("Error: " + err.Error())
		return false
	}
	if err, inProcess := queue.ExecInProcess(ctx, rendered.Shell, rendered.Command, rendered.Env, emit); inProcess {
		if err != nil {
			if ctx.Err() == context.DeadlineExceeded {
				err = fmt.Errorf("timed out after %s and was stopped", rendered.Timeout)
			}
			return fail(err)
		}
		return true
	}
	cmd, err := queue.NewCmd(ctx, rendered.Command, rendered.Shell, rendered.Env)
	if err != nil {
		return fail(err)
	}
	// One pipe for both streams keeps stdout and stderr (e.g. psql results and
	// NOTICE/ERROR messages) in the order the program wrote them.
	pr, pw, err := os.Pipe()
	if err != nil {
		return fail(err)
	}
	defer pr.Close()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		return fail(err)
	}
	pw.Close() // the child holds its own copy; we only read
	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		emit(scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		emit("Error: output stopped: " + err.Error())
		_, _ = io.Copy(io.Discard, pr) // keep draining so the child cannot block on a full pipe
	}
	waitErr := cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		return fail(fmt.Errorf("timed out after %s and was stopped", rendered.Timeout))
	}
	if waitErr != nil {
		return fail(waitErr)
	}
	return true
}
