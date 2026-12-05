package web

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/log"
	"nexussds.com/jobrunr/app/backend"
)

// humanSize formats a byte count (1536 -> "1.5 KB").
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTP"[exp])
}

func totalSize(files []backend.OutputFile) int64 {
	var t int64
	for _, f := range files {
		t += f.Size
	}
	return t
}

func filesPage(c *fiber.Ctx) error {
	files, err := backend.ListOutputFiles()
	if err != nil {
		log.Errorf("files: %v", err)
		return fiber.NewError(fiber.StatusInternalServerError, "could not read the output folder")
	}
	return render(c, FilesPage(files))
}

func fileDownload(c *fiber.Ctx) error { return backend.SendOutputFile(c, c.Params("name")) }

func fileDelete(c *fiber.Ctx) error {
	if err := backend.DeleteOutputFile(c.Params("name")); err != nil {
		if errors.Is(err, backend.ErrOutputFile) {
			return flashError(c, fiber.StatusNotFound, "file not found")
		}
		log.Errorf("files: delete: %v", err)
		return flashError(c, fiber.StatusInternalServerError, "could not delete the file")
	}
	return c.Status(fiber.StatusOK).Send(nil) // empty body: htmx removes the row
}

func fileCount(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

// jsEscape makes s safe inside a single-quoted JavaScript string in an
// attribute (Alpine evaluates x-show as JS).
func jsEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`, "<", `\x3c`, ">", `\x3e`, "&", `\x26`).Replace(s)
}
