package backend

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
)

// OutputFile is one file in the server's output folder.
type OutputFile struct {
	Name     string
	Size     int64
	Modified time.Time
}

// ErrOutputFile means the name is invalid or the file does not exist.
var ErrOutputFile = errors.New("file not found")

// validOutputName accepts a plain file name only: no path parts, no hidden
// files, and not a .part file that a running job is still writing.
func validOutputName(name string) bool {
	return name != "" && len(name) <= 255 && !strings.HasPrefix(name, ".") &&
		!strings.HasSuffix(name, ".part") && !strings.ContainsAny(name, `/\`+"\x00") &&
		filepath.Base(name) == name
}

// outputPath resolves name to a regular file in the output folder. Symlinks
// are refused so the manager can never be pointed outside the folder.
func outputPath(name string) (string, os.FileInfo, error) {
	dir := jobQueue.OutputDir()
	if dir == "" || !validOutputName(name) {
		return "", nil, ErrOutputFile
	}
	p := filepath.Join(dir, name)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", nil, ErrOutputFile
	}
	return p, fi, nil
}

// ListOutputFiles returns the regular files in the output folder, newest first.
func ListOutputFiles() ([]OutputFile, error) {
	dir := jobQueue.OutputDir()
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	files := []OutputFile{}
	for _, e := range entries {
		if !validOutputName(e.Name()) {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() {
			files = append(files, OutputFile{Name: e.Name(), Size: fi.Size(), Modified: fi.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].Modified.Equal(files[j].Modified) {
			return files[i].Modified.After(files[j].Modified)
		}
		return files[i].Name < files[j].Name
	})
	return files, nil
}

// DeleteOutputFile removes one file from the output folder.
func DeleteOutputFile(name string) error {
	p, _, err := outputPath(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// SendOutputFile serves a file from the output folder as a download.
func SendOutputFile(ctx *fiber.Ctx, name string) error {
	p, _, err := outputPath(name)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, "file not found (it may have been deleted or pruned)")
	}
	// Always an attachment (never rendered in the browser), whatever the type.
	ctx.Set("X-Content-Type-Options", "nosniff")
	ctx.Attachment(name)
	if strings.HasSuffix(strings.ToLower(name), ".csv") {
		ctx.Set(fiber.HeaderContentType, "text/csv; charset=utf-8")
	}
	return ctx.SendFile(p)
}
