package storage

import (
	"context"
	"testing"
	"time"

	"github.com/solidtrace/event_store/models"
)

func runEvent(kind, state, prURL, prOutcome string) models.Log {
	return models.Log{Attributes: models.Attributes{
		String: map[string]string{"run.id": "r1", "event.kind": kind, "run.state": state, "run.pr.url": prURL, "run.pr.outcome": prOutcome},
		Number: map[string]float64{"run.seq": 1},
	}}
}

// A Run is Active while an Execution is queued or live, while it waits on a
// person or an account limit, or while its PR is open; Closed after a
// closed event or a PR outcome.
func TestRunSummaryOfActiveAndClosed(t *testing.T) {
	cases := []struct {
		name                        string
		kind, state, prURL, outcome string
		active, closed              bool
	}{
		{"queued", "queued", "queued", "", "", true, false},
		{"running", "execution_started", "running", "", "", true, false},
		{"waiting on a person", "waiting", "waiting_on_person", "", "", true, false},
		{"waiting on an account limit", "waiting", "waiting_on_account_limit", "", "", true, false},
		{"taken over", "taken_over", "taken_over", "", "", true, false},
		{"done with an open PR", "pr_opened", "done", "https://forge.example/pr/1", "", true, false},
		{"done with no PR", "execution_finished", "done", "", "", false, false},
		{"failed", "execution_finished", "failed", "", "", false, false},
		{"stopped", "stopped", "stopped", "", "", false, false},
		{"PR merged", "pr_outcome", "done", "https://forge.example/pr/1", "merged", false, true},
		{"PR declined", "pr_outcome", "done", "https://forge.example/pr/1", "declined", false, true},
		{"closed event", "closed", "running", "", "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := RunSummaryOf(runEvent(c.kind, c.state, c.prURL, c.outcome))
			if r.Active != c.active || r.Closed != c.closed {
				t.Fatalf("Expected Active=%v Closed=%v, got Active=%v Closed=%v", c.active, c.closed, r.Active, r.Closed)
			}
		})
	}
}

// A dev environment's event gives its kind, machine kind and VM. An event
// with no run.kind, from before the dev environments, is a task Run's.
func TestRunSummaryOfGivesTheKindOfTheRun(t *testing.T) {
	ev := runEvent("take_over", "taken_over", "", "")
	ev.Attributes.String["run.kind"] = "environment"
	ev.Attributes.String["run.machine_kind"] = "dev-us-east1"
	ev.Attributes.String["run.vm"] = "env-r1"
	if r := RunSummaryOf(ev); r.RunKind != "environment" || r.MachineKind != "dev-us-east1" || r.VM != "env-r1" {
		t.Errorf("the dev environment: kind %q, machine kind %q, VM %q", r.RunKind, r.MachineKind, r.VM)
	}
	if r := RunSummaryOf(runEvent("queued", "queued", "", "")); r.RunKind != "task" || r.MachineKind != "" || r.VM != "" {
		t.Errorf("an event with no run.kind: kind %q, machine kind %q, VM %q", r.RunKind, r.MachineKind, r.VM)
	}
}

// With no Run that waits for a report, there is no read: this
// ClickHouseLogs has no connection to read from.
func TestAddWaitingReportsReadsNothingWhenNoRunWaits(t *testing.T) {
	runs := []RunSummary{
		{ID: "r1", State: "running"},
		{ID: "r2", State: "waiting_on_person", Reason: "interrupted"},
		{ID: "r3", State: "waiting_on_person", Reason: "needs a person", Closed: true},
	}
	if err := (&ClickHouseLogs{}).AddWaitingReports(context.Background(), 7, runs, time.Now()); err != nil {
		t.Fatal(err)
	}
}
