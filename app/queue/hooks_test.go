package queue

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func finished(t *testing.T, q *Queue, id string) *Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		j, err := q.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Done() {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", id)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func output(t *testing.T, q *Queue, id string) string {
	t.Helper()
	lines, _, err := q.Lines(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func TestHooksSeeEventVariables(t *testing.T) {
	t.Setenv("JOBRUNR_HOOK_ENV", "envval")
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	g := map[string]string{"SITE": "hq"}
	a := map[string]string{"who": "ann"}
	for _, tc := range []struct {
		lang, before, after string
	}{
		{HookBash, `echo "$event $tool_name $job_id $GLOBAL_SITE $who $JOBRUNR_HOOK_ENV"`, `echo "$event $tool_name $job_id $job_status [$job_status]"`},
		{HookJS, `console.log(event, tool_name, job_id, global.SITE, args.who, env("JOBRUNR_HOOK_ENV"), job_status)`, `console.log(event, tool_name, job_id, job_status)`},
	} {
		j, err := q.Enqueue("MYTOOL", Spec{Command: "echo main", Before: []Hook{{Lang: tc.lang, Script: tc.before, Global: g, Args: a}}, After: []Hook{{Lang: tc.lang, Script: tc.after, Global: g, Args: a}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := finished(t, q, j.ID); got.Status != StatusComplete {
			t.Fatalf("%s: status %s: %s", tc.lang, got.Status, output(t, q, j.ID))
		}
		out := output(t, q, j.ID)
		sep := " "
		join := func(p ...string) string { return strings.Join(p, sep) }
		wantBefore := "[before] " + join("before", "MYTOOL", j.ID, "hq", "ann", "envval")
		wantAfter := "[after] " + join("after", "MYTOOL", j.ID, "complete")
		if tc.lang == HookBash {
			wantAfter += " [complete]"
		} else {
			wantBefore += sep // job_status is empty before the job
		}
		want := wantBefore + "\nmain\n" + wantAfter
		if out != want {
			t.Errorf("%s:\n got %q\nwant %q", tc.lang, out, want)
		}
	}
}

func TestBeforeFailureSkipsJobAfterSeesFailed(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	j, _ := q.Enqueue("T", Spec{Command: "echo main", Before: []Hook{{Lang: HookJS, Script: `throw new Error("nope")`}}, After: []Hook{{Lang: HookBash, Script: `echo "status=$job_status"`}}}, nil)
	got := finished(t, q, j.ID)
	out := output(t, q, j.ID)
	if got.Status != StatusFailed || strings.Contains(out, "main") || !strings.Contains(out, "before script failed") || !strings.Contains(out, "[after] status=failed") {
		t.Fatalf("status %s:\n%s", got.Status, out)
	}
}

func TestAfterFailureKeepsStatusAndSeesFailedJob(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	ok, _ := q.Enqueue("T", Spec{Command: "echo main", After: []Hook{{Lang: HookJS, Script: `throw new Error("boom")`}}}, nil)
	if got := finished(t, q, ok.ID); got.Status != StatusComplete || !strings.Contains(output(t, q, ok.ID), "after script failed") {
		t.Fatalf("status %s:\n%s", got.Status, output(t, q, ok.ID))
	}
	failed, _ := q.Enqueue("T", Spec{Command: "exit 3", Shell: "sh", After: []Hook{{Lang: HookJS, Script: `console.log(job_status)`}}}, nil)
	if got := finished(t, q, failed.ID); got.Status != StatusFailed || !strings.Contains(output(t, q, failed.ID), "[after] failed") {
		t.Fatalf("status %s:\n%s", got.Status, output(t, q, failed.ID))
	}
}

func TestLegacyLuaIsRejected(t *testing.T) {
	err := RunHook(context.Background(), Hook{Lang: "lua", Script: "print(1)"}, HookEvent{Name: "before"}, func(string) {})
	if !errors.Is(err, ErrLuaRemoved) {
		t.Fatalf("hook: %v", err)
	}
	err, ok := ExecInProcess(context.Background(), "@lua", "print(1)", nil, func(string) {})
	if !ok || !errors.Is(err, ErrLuaRemoved) {
		t.Fatalf("job: %v %v", err, ok)
	}
}

func TestPublicHidesHooks(t *testing.T) {
	j := Job{Before: []Hook{{Script: "x", Global: map[string]string{"SECRET": "s"}}}, After: []Hook{{}}}.Public()
	if j.Before != nil || j.After != nil {
		t.Fatal("hooks must not reach API clients")
	}
}

func TestSeveralHooksRunInOrderWithLabels(t *testing.T) {
	q, err := Open(filepath.Join(t.TempDir(), "q.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	j, _ := q.Enqueue("T", Spec{Command: "echo main",
		Before: []Hook{{Label: "global before", Lang: HookBash, Script: "echo g"}, {Lang: HookBash, Script: "echo t"}},
		After:  []Hook{{Lang: HookBash, Script: "exit 1"}, {Label: "global after", Lang: HookBash, Script: "echo $job_status"}}}, nil)
	got := finished(t, q, j.ID)
	want := "[global before] g\n[before] t\nmain\nError: after script failed: exit status 1\n[global after] complete"
	if out := output(t, q, j.ID); got.Status != StatusComplete || out != want {
		t.Fatalf("status %s\n got %q\nwant %q", got.Status, out, want)
	}
	// A failing global before script stops the rest and fails the job.
	j, _ = q.Enqueue("T", Spec{Command: "echo main", Before: []Hook{{Label: "global before", Lang: HookBash, Script: "exit 2"}, {Lang: HookBash, Script: "echo t"}}}, nil)
	got = finished(t, q, j.ID)
	if out := output(t, q, j.ID); got.Status != StatusFailed || out != "Error: global before script failed: exit status 2" {
		t.Fatalf("status %s: %q", got.Status, out)
	}
}
