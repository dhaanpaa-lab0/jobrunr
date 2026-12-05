package web

import (
	"strings"
	"testing"

	"nexussds.com/jobrunr/app/sqlrun"
)

func feed(r *outputRenderer, lines []string) string {
	var out []string
	for _, l := range lines {
		out = append(out, r.Line(l)...)
	}
	out = append(out, r.Flush()...)
	return strings.Join(out, "")
}

func TestTableRenderedAsHTML(t *testing.T) {
	a, b, c := "1", "x | <y>", "日本"
	lines := append([]string{"before"}, sqlrun.Table([]string{"id", "name"}, [][]*string{{&a, &b}, {&a, nil}, {&a, &c}}, 3)...)
	lines = append(lines, "after")
	got := feed(newOutputRenderer(true), lines)
	for _, want := range []string{
		`<div class="out-line">before</div>`, `<th>id</th><th>name</th>`, `<td>x | &lt;y&gt;</td>`,
		`<td class="text-muted fst-italic">NULL</td>`, `<td>日本</td>`, `(3 rows)`, `<div class="out-line">after</div>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "+---") {
		t.Errorf("text table leaked through:\n%s", got)
	}
}

func TestTableEmptyResultAndNonSQL(t *testing.T) {
	lines := sqlrun.Table([]string{"id"}, nil, 0)
	if got := feed(newOutputRenderer(true), lines); !strings.Contains(got, "<th>id</th>") || !strings.Contains(got, "(0 rows)") {
		t.Errorf("empty result:\n%s", got)
	}
	if got := feed(newOutputRenderer(false), lines); strings.Contains(got, "<table") {
		t.Errorf("non-SQL output must stay text:\n%s", got)
	}
}

func TestIncompleteTableFallsBackToText(t *testing.T) {
	got := feed(newOutputRenderer(true), []string{"+----+", "| id |", "ERROR: boom"})
	if strings.Contains(got, "<table") || !strings.Contains(got, "ERROR: boom") || !strings.Contains(got, "| id |") {
		t.Errorf("got\n%s", got)
	}
}
