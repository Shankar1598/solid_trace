package wrapper

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// stampedCheckThenReport runs one check (stamped) and then the agent's
// report through the socket, against a fake Dispatcher that refuses a
// report whose checks have head_commit when refuseStamp is true (as the
// Dispatcher of c5a3275e does, with DisallowUnknownFields). It gives the
// answer of the report call on the socket, the Dispatcher's calls to the
// report route, and the bodies that it accepted.
func stampedCheckThenReport(t *testing.T, refuseStamp bool) (int, []byte, [][]byte, [][]byte) {
	t.Helper()
	var mu sync.Mutex
	var accepted [][]byte
	e, d := executionWithScript(t, &startingBoundary{fakeBoundary{emptyAfter: 1}}, func(verb string, body []byte) (int, any) {
		if verb != "report" {
			return http.StatusOK, struct{}{}
		}
		if refuseStamp && bytes.Contains(body, []byte(`"head_commit"`)) {
			return http.StatusBadRequest, dispatcherapi.Problem{Error: "the body must be a JSON object with outcome, summary and question"}
		}
		mu.Lock()
		accepted = append(accepted, body)
		mu.Unlock()
		return http.StatusOK, struct{}{}
	})
	e.workDir, _ = gitWorkDir(t)
	e.uploads = &uploads{projectDir: t.TempDir()}
	if err := e.uploads.prepare(runUser{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.uploads.close)
	post := onSocket(t, e)

	status, answer := post("/check", `{"command":"true"}`)
	checkOf(t, "/check", status, answer)

	status, answer = post("/report", `{"outcome":"done","summary":"Fixed"}`)
	mu.Lock()
	defer mu.Unlock()
	return status, answer, d.got("report"), accepted
}

func TestAReportAfterAStampedCheckGoesAgainWithoutTheStampWhenAnOlderDispatcherRefusesIt(t *testing.T) {
	status, answer, calls, accepted := stampedCheckThenReport(t, true)

	if status != http.StatusOK {
		t.Errorf("the agent's report after a stamped check: %d %s, want 200 (an older Dispatcher must not stop the report)",
			status, answer)
	}
	if len(accepted) == 0 {
		t.Fatalf("the Dispatcher recorded no report; it got %d report calls, want one that it accepts", len(calls))
	}
	var report dispatcherapi.Report
	if err := json.Unmarshal(accepted[len(accepted)-1], &report); err != nil {
		t.Fatalf("the last report body that the Dispatcher accepted, %s: %v", accepted[len(accepted)-1], err)
	}
	if len(report.Checks) != 1 || report.Checks[0].Command != "true" || !report.Checks[0].Passed {
		t.Errorf("the accepted report has the checks %+v, want the one check \"true\", passed", report.Checks)
	}
	for _, c := range report.Checks {
		if c.HeadCommit != "" || c.Clean {
			t.Errorf("the accepted report has the stamp %q, %v on a check, want none", c.HeadCommit, c.Clean)
		}
	}
}

func TestAReportAfterAStampedCheckCarriesTheStampInOneCallWhenTheDispatcherAcceptsIt(t *testing.T) {
	status, answer, calls, _ := stampedCheckThenReport(t, false)

	if status != http.StatusOK {
		t.Errorf("the agent's report after a stamped check: %d %s, want 200", status, answer)
	}
	if len(calls) != 1 {
		t.Fatalf("the Dispatcher got %d report calls, want 1", len(calls))
	}
	var report dispatcherapi.Report
	if err := json.Unmarshal(calls[0], &report); err != nil {
		t.Fatalf("the report body %s: %v", calls[0], err)
	}
	if len(report.Checks) != 1 || report.Checks[0].HeadCommit == "" || !strings.Contains(string(calls[0]), `"head_commit"`) {
		t.Errorf("the first report body has the checks %+v, want one check with its head_commit", report.Checks)
	}
}
