package sqlrun

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// CSVOutput saves every result set of a SQL/MongoDB job as a CSV file. Unlike
// the on-screen table it is not limited to MaxRows or cut at 80 characters.
// Each result set gets its own file: <prefix>.csv, <prefix>_2.csv, ... They
// are written as .part files and renamed on Close(true), so a half-written
// file is never visible (and failed jobs leave nothing behind).
type CSVOutput struct {
	dir, prefix string

	// BeforeFile, if set, runs for each finished result set before its file is
	// created in the output folder. The data is complete in File.Path (a .part
	// file the hook may inspect or rewrite). An error discards the file and
	// fails the job. emit writes to the job's output.
	BeforeFile func(f CSVFile, emit func(string)) error
	// AfterFile, if set, runs once the file exists in the output folder (Path is
	// then its final location). Its error is reported by the caller through
	// emit and does not discard the file.
	AfterFile func(f CSVFile, emit func(string))

	mu    sync.Mutex
	files []string // final names of completed result sets
	cur   *os.File
	w     *csv.Writer
	rows  int
	err   error
}

// CSVFile describes a finished result set that is about to be created in the
// output folder.
type CSVFile struct {
	Name string // final name inside the output folder
	Path string // before: the data as written so far (.part, hidden); after: the file in the output folder
	Rows int
}

// NewCSVOutput prepares output into dir (created if missing).
func NewCSVOutput(dir, prefix string) *CSVOutput { return &CSVOutput{dir: dir, prefix: prefix} }

type csvKey struct{}

// WithCSV returns a context that makes Run save its result sets to c.
func WithCSV(ctx context.Context, c *CSVOutput) context.Context {
	return context.WithValue(ctx, csvKey{}, c)
}

func csvFrom(ctx context.Context) *CSVOutput {
	c, _ := ctx.Value(csvKey{}).(*CSVOutput)
	return c
}

func (c *CSVOutput) name(n int) string {
	if n == 1 {
		return c.prefix + ".csv"
	}
	return fmt.Sprintf("%s_%d.csv", c.prefix, n)
}

func (c *CSVOutput) begin(cols []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	if c.err = os.MkdirAll(c.dir, 0o755); c.err != nil {
		return
	}
	c.cur, c.err = os.OpenFile(filepath.Join(c.dir, c.name(len(c.files)+1)+".part"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if c.err != nil {
		return
	}
	c.w, c.rows = csv.NewWriter(c.cur), 0
	c.err = c.w.Write(safeCells(cols))
}

func (c *CSVOutput) row(r []*string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil || c.w == nil {
		return
	}
	cells := make([]string, len(r))
	for i, v := range r {
		if v != nil { // NULL is an empty field
			cells[i] = *v
		}
	}
	c.err = c.w.Write(safeCells(cells))
	c.rows++
}

// end finishes the current result set and returns its file name and row count.
func (c *CSVOutput) end(emit func(string)) (name string, rows int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cur == nil {
		return "", 0, c.err
	}
	c.w.Flush()
	if c.err == nil {
		c.err = c.w.Error()
	}
	if cerr := c.cur.Close(); c.err == nil {
		c.err = cerr
	}
	part := c.cur.Name()
	c.cur, c.w = nil, nil
	if c.err != nil {
		os.Remove(part)
		return "", 0, c.err
	}
	name = c.name(len(c.files) + 1)
	if c.BeforeFile != nil {
		if err := c.BeforeFile(CSVFile{Name: name, Path: part, Rows: c.rows}, emit); err != nil {
			os.Remove(part)
			c.err = err
			return "", 0, c.err
		}
	}
	if c.err = os.Rename(part, filepath.Join(c.dir, name)); c.err != nil {
		return "", 0, c.err
	}
	c.files = append(c.files, name)
	if c.AfterFile != nil {
		c.AfterFile(CSVFile{Name: name, Path: filepath.Join(c.dir, name), Rows: c.rows}, emit)
	}
	return name, c.rows, nil
}

// Close finishes the job's output. With keep false (the job failed) every file
// written so far is deleted. It returns the files that remain.
func (c *CSVOutput) Close(keep bool) []string {
	if c.cur != nil { // a result set was interrupted mid-way
		c.cur.Close()
		os.Remove(c.cur.Name())
		c.cur, c.w = nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !keep {
		for _, f := range c.files {
			os.Remove(filepath.Join(c.dir, f))
		}
		c.files = nil
	}
	return append([]string(nil), c.files...)
}

// safeCells defuses spreadsheet formula injection: a text cell starting with
// = + - @ (or a tab/CR) is prefixed with an apostrophe so Excel and friends
// show it instead of evaluating it. Plain numbers such as -5 are left alone.
func safeCells(cells []string) []string {
	out := make([]string, len(cells))
	for i, s := range cells {
		out[i] = s
		if s == "" {
			continue
		}
		switch s[0] {
		case '=', '@', '\t', '\r':
			out[i] = "'" + s
		case '+', '-':
			if _, err := strconv.ParseFloat(s, 64); err != nil {
				out[i] = "'" + s
			}
		}
	}
	return out
}

// csvBegin/csvRow/csvEnd are no-ops unless the context carries a CSVOutput.
func csvBegin(ctx context.Context, cols []string) {
	if c := csvFrom(ctx); c != nil {
		c.begin(cols)
	}
}

func csvRow(ctx context.Context, r []*string) {
	if c := csvFrom(ctx); c != nil {
		c.row(r)
	}
}

// csvEnd closes the result set and reports where it went on the job's output.
func csvEnd(ctx context.Context, emit func(string)) error {
	c := csvFrom(ctx)
	if c == nil {
		return nil
	}
	name, rows, err := c.end(emit)
	if err != nil {
		return fmt.Errorf("saving CSV: %w", err)
	}
	if name != "" {
		noun := "rows"
		if rows == 1 {
			noun = "row"
		}
		emit(fmt.Sprintf("CSV saved: %s (%d %s)", name, rows, noun))
	}
	return nil
}

func csvEnabled(ctx context.Context) bool { return csvFrom(ctx) != nil }
