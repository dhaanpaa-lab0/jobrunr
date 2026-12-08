// Package sqlrun runs PostgreSQL-compatible SQL scripts and renders query
// results as pretty text tables.
package sqlrun

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
)

const (
	// MaxRows is the most rows printed per result set; the rest are counted.
	MaxRows = 1000
	// maxCellWidth truncates very wide values so one column cannot swamp the table.
	maxCellWidth = 80
	nullText     = "NULL"
)

// Table renders a result set psql-style inside a box:
//
//	+----+-------+
//	| id | name  |
//	+----+-------+
//	| 1  | alice |
//	+----+-------+
//	(1 row)
//
// A nil cell is shown as NULL. Rows beyond MaxRows are omitted and reported in
// the footer. Numeric-looking columns are not special-cased; every value is
// the text PostgreSQL returned.
func Table(columns []string, rows [][]*string, total int) []string {
	if len(columns) == 0 {
		return nil
	}
	shown := rows
	if len(shown) > MaxRows {
		shown = shown[:MaxRows]
	}
	cells := make([][]string, len(shown))
	widths := make([]int, len(columns))
	for i, c := range columns {
		widths[i] = runewidth.StringWidth(clean(c))
	}
	for r, row := range shown {
		cells[r] = make([]string, len(columns))
		for c := range columns {
			text := nullText
			if c < len(row) && row[c] != nil {
				text = clean(*row[c])
			}
			cells[r][c] = text
			if w := runewidth.StringWidth(text); w > widths[c] {
				widths[c] = w
			}
		}
	}

	var sep strings.Builder
	sep.WriteString("+")
	for _, w := range widths {
		sep.WriteString(strings.Repeat("-", w+2) + "+")
	}
	line := func(vals []string) string {
		var sb strings.Builder
		sb.WriteString("|")
		for i, v := range vals {
			sb.WriteString(" " + runewidth.FillRight(v, widths[i]) + " |")
		}
		return sb.String()
	}

	header := make([]string, len(columns))
	for i, c := range columns {
		header[i] = clean(c)
	}
	out := []string{sep.String(), line(header), sep.String()}
	for _, row := range cells {
		out = append(out, line(row))
	}
	out = append(out, sep.String())

	switch {
	case total > len(shown):
		out = append(out, fmt.Sprintf("(%d rows, showing the first %d)", total, len(shown)))
	case total == 1:
		out = append(out, "(1 row)")
	default:
		out = append(out, fmt.Sprintf("(%d rows)", total))
	}
	return out
}

// clean makes a value safe for a single table line: control characters become
// visible or are dropped, and over-long values are truncated.
func clean(s string) string {
	s = strings.NewReplacer("\r\n", "↵", "\n", "↵", "\r", "↵", "\t", " ").Replace(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if runewidth.StringWidth(s) > maxCellWidth {
		s = runewidth.Truncate(s, maxCellWidth, "…")
	}
	return s
}
