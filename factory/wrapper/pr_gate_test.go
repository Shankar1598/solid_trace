package wrapper_test

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// gateRecordStep writes DIR/record.json: a Review record at the head commit
// with one finding, whose events are the argument.
func gateRecordStep(dir, outcome, events string) string {
	return shell(fmt.Sprintf(`mkdir -p %[1]s && cat > %[1]s/record.json <<RECORD
{"version": 2, "head": "$(git rev-parse HEAD)", "reviews": [{"run": 1, "skipped": null}],
 "findings": [{"id": "1.F1", "title": "No cap", "outcome": %[2]q, "events": [%[3]s]}]}
RECORD`, dir, outcome, events))
}

func TestPRGateRefusesARunWithOneUndecidedFindingAndOpensThePRAfterTheDecision(t *testing.T) {
	env, ana := newEnv(t)
	if r := env.Admin().CLI("projects", "set", "shop", "--dispatcher", env.URL(), "--pr-gate", "enforce"); r.Code != 0 {
		t.Fatalf("projects set --pr-gate enforce: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	out := t.TempDir()
	record := filepath.Join(out, "record")
	pr := `solidtrace pr --title "Fix the cart" --description "Fixed" --record ` + record
	env.Runner.Agent(takeTask, initLine(t), commitStep,
		recorded(out, "check", "solidtrace check 'test -f cart.txt'"),
		gateRecordStep(record, "open", ""),
		recorded(out, "refused", pr),
		gateRecordStep(record, "disputed", `{"type": "triage", "decision": "dispute"}`),
		recorded(out, "opened", pr),
		reportStep("--outcome", "done", "--summary", "Fixed the cart test"),
		reply, result, waitForEnd)

	id := start(t, env, ana, "Fix the flaky cart test")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	refused := readRecorded(t, out, "refused")
	for _, want := range []string{"the PR gate of the Project shop refused this call, so no PR opened.",
		"- undecided: ", "1.F1 (No cap)", "Repair: ", "solidtrace review block", "exit 1"} {
		if !strings.Contains(refused, want) {
			t.Errorf("the refused pr's output has no %q:\n%s", want, refused)
		}
	}
	if n := strings.Count(refused, "Repair: "); n != 1 {
		t.Errorf("the refusal has %d items, want only undecided:\n%s", n, refused)
	}
	prs := env.Forge.PRs("example/shop")
	if opened := readRecorded(t, out, "opened"); len(prs) != 1 || !strings.Contains(opened, prs[0].Link) ||
		!strings.Contains(opened, "exit 0") {
		t.Fatalf("the forge has the PRs %+v, want one from the second call:\n%s", prs, opened)
	}

	a := ana.API("GET", "/api/v1/runs/"+id, nil)
	if a.Status != http.StatusOK {
		t.Fatalf("get the Run: %d %s", a.Status, a.Body)
	}
	var run struct {
		WouldRefuse []struct {
			Refused bool `json:"refused"`
			Refuses bool `json:"refuses"`
		} `json:"would_refuse"`
	}
	a.JSON(t, &run)
	if rows := run.WouldRefuse; len(rows) != 2 || !rows[0].Refused || rows[1].Refused || rows[1].Refuses {
		t.Errorf("the rows are %+v, want one that the gate refused, then one with nothing missing", rows)
	}
}
