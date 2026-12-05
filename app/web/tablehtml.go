package web

import (
	"html"
	"regexp"
	"strings"

	"github.com/mattn/go-runewidth"
)

var (
	tableSepRe    = regexp.MustCompile(`^\+(-+\+)+$`)
	tableFooterRe = regexp.MustCompile(`^\(\d+ rows?(, showing the first \d+)?\)$`)
)

// outputRenderer turns job output lines into SSE fragments. For SQL/MongoDB
// jobs it recognises the boxed text tables written by sqlrun.Table and emits
// them as one HTML table instead of line-by-line text; everything else (and
// anything that does not parse as a complete table) stays plain lines.
// It is not safe for concurrent use.
type outputRenderer struct {
	tables bool
	buf    []string // lines of a table being collected
	seps   int      // separator lines seen in buf
	footer bool     // all three separators seen; waiting for the "(N rows)" line
}

func newOutputRenderer(sqlJob bool) *outputRenderer { return &outputRenderer{tables: sqlJob} }

// Line consumes one output line and returns the fragments to send now (none
// while a table is still being collected).
func (r *outputRenderer) Line(line string) []string {
	line = strings.TrimRight(line, "\r")
	if !r.tables {
		return []string{lineHTML(line)}
	}
	var out []string
	if len(r.buf) == 0 {
		if tableSepRe.MatchString(line) {
			r.buf, r.seps = []string{line}, 1
			return nil
		}
		return []string{lineHTML(line)}
	}
	if r.footer {
		if tableFooterRe.MatchString(line) {
			out = append(out, r.finish(line))
			return out
		}
		out = append(out, r.finish("")) // table without a footer; reprocess line
		return append(out, r.Line(line)...)
	}
	switch {
	case tableSepRe.MatchString(line):
		// Valid shape: sep, header row, sep, rows..., sep.
		if r.seps == 1 && len(r.buf) != 2 { // exactly one header row after the top edge
			out = r.abandon()
			return append(out, r.Line(line)...)
		}
		r.buf = append(r.buf, line)
		if r.seps++; r.seps == 3 {
			r.footer = true
		}
	case strings.HasPrefix(line, "|"):
		r.buf = append(r.buf, line)
	default: // not a table after all
		out = r.abandon()
		return append(out, r.Line(line)...)
	}
	return nil
}

// Flush returns whatever is still buffered; call it when the output ends.
func (r *outputRenderer) Flush() []string {
	if len(r.buf) == 0 {
		return nil
	}
	if r.footer {
		return []string{r.finish("")}
	}
	return r.abandon()
}

func (r *outputRenderer) reset() { r.buf, r.seps, r.footer = nil, 0, false }

func (r *outputRenderer) abandon() []string {
	var out []string
	for _, l := range r.buf {
		out = append(out, lineHTML(l))
	}
	r.reset()
	return out
}

// finish renders the buffered lines (top sep, header, sep, rows..., bottom sep).
func (r *outputRenderer) finish(footer string) string {
	lines := r.buf
	r.reset()
	widths := columnWidths(lines[0])
	// lines[1] is the header, lines[2] the separator below it, the last is the bottom edge.
	var sb strings.Builder
	sb.WriteString(`<div class="out-table"><table class="table table-sm table-striped table-bordered w-auto mb-1"><thead><tr>`)
	for _, c := range splitRow(lines[1], widths) {
		sb.WriteString("<th>" + html.EscapeString(c) + "</th>")
	}
	sb.WriteString("</tr></thead><tbody>")
	for _, l := range lines[3 : len(lines)-1] {
		sb.WriteString("<tr>")
		for _, c := range splitRow(l, widths) {
			if c == "NULL" {
				sb.WriteString(`<td class="text-muted fst-italic">NULL</td>`)
			} else {
				sb.WriteString("<td>" + html.EscapeString(c) + "</td>")
			}
		}
		sb.WriteString("</tr>")
	}
	sb.WriteString("</tbody></table>")
	if footer != "" {
		sb.WriteString(`<div class="text-muted small">` + html.EscapeString(footer) + `</div>`)
	}
	sb.WriteString("</div>")
	return sb.String()
}

// columnWidths reads the display width of each column from a "+----+---+" line.
func columnWidths(sep string) []int {
	var w []int
	for _, seg := range strings.Split(strings.Trim(sep, "+"), "+") {
		w = append(w, len(seg)-2) // one space of padding on each side
	}
	return w
}

// splitRow slices a "| a  | b |" line into cells by the known column widths,
// so a "|" inside a value cannot be mistaken for a column border.
func splitRow(line string, widths []int) []string {
	rs := []rune(line)
	pos := 1 // after the leading "|"
	cells := make([]string, 0, len(widths))
	for _, w := range widths {
		pos++ // padding space
		start, width := pos, 0
		for pos < len(rs) && width < w {
			width += runewidth.RuneWidth(rs[pos])
			pos++
		}
		cells = append(cells, strings.TrimRight(string(rs[start:min(pos, len(rs))]), " "))
		pos += 2 // padding space and the closing "|"
	}
	return cells
}
