package dispatcher

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func copiedValue(t *testing.T, path, pattern string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(pattern).FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s has no match for %s: point this test at where the value is now", path, pattern)
	}
	return string(m[1])
}

func copiedNumber(t *testing.T, path, pattern string) int {
	t.Helper()
	n, err := strconv.Atoi(strings.ReplaceAll(copiedValue(t, path, pattern), "_", ""))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnIssueCommentIsAsLongAsConsoleTakes(t *testing.T) {
	const controller = "../../console/app/controllers/issue_comments_controller.rb"
	if most := copiedNumber(t, controller, `MAX_BODY = ([\d_]+)`); most != maxIssueComment {
		t.Fatalf("IssueCommentsController::MAX_BODY (%s) is %d, but maxIssueComment (factory/dispatcher/issue_runs.go) "+
			"is %d: keep them equal", controller, most, maxIssueComment)
	}
}

func TestABatchOfRunEventsFitsEventStoresBodyLimit(t *testing.T) {
	const handler, limits = "../../event_store/handler/agent_run_events.go", "../../event_store/handler/body.go"
	name := copiedValue(t, handler, `requestBody\(c, (\w+)\)`)
	limit := copiedNumber(t, limits, name+`\s*=\s*(\d+) << 20`) << 20
	if maxBatchBytes >= limit {
		t.Fatalf("maxBatchBytes (factory/dispatcher/events.go) is %d, but the run events route (%s) takes at most "+
			"%s = %d bytes (%s): keep the batch below it", maxBatchBytes, handler, name, limit, limits)
	}
}

func TestTheDispatcherAcceptsTheCLIVersionsThatEventStoreAccepts(t *testing.T) {
	const agent = "../../event_store/handler/agent.go"
	if n := copiedNumber(t, agent, `const SupportedMinorVersions = (\d+)`); n != SupportedMinorVersions {
		t.Fatalf("EventStore's SupportedMinorVersions (%s) is %d, but the Dispatcher's (factory/dispatcher/version.go) "+
			"is %d: keep them equal", agent, n, SupportedMinorVersions)
	}
}

func TestEventStoresRunsListKnowsTheReasonOfARunThatNeedsAPerson(t *testing.T) {
	const runs = "../../event_store/storage/runs.go"
	want := copiedValue(t, runs, `reasonNeedsAPerson\s*=\s*"([^"]+)"`)
	_, reason, _, _ := outcome(&dispatcherapi.Report{Outcome: dispatcherapi.OutcomeNeedsAPerson, Question: "Which?",
		Summary: "Stuck."}, dispatcherapi.ExecutionEnd{Reason: dispatcherapi.EndReported})
	if reason != want {
		t.Fatalf("the Dispatcher (outcome in factory/dispatcher/runner.go) gives the reason %q, but EventStore's "+
			"reasonNeedsAPerson (%s) is %q: keep them equal", reason, runs, want)
	}
}

func TestTheLargestReportFitsTheBodyThatTheDispatcherReads(t *testing.T) {
	largest := dispatcherapi.MaxChecksJSON + dispatcherapi.MaxArtifacts*dispatcherapi.MaxArtifactPath + 2*maxReportText
	if largest >= maxBody {
		t.Fatalf("a report can have %d bytes of checks (MaxChecksJSON, cli/dispatcherapi), artifact paths and text, "+
			"but the Dispatcher reads at most maxBody = %d (factory/dispatcher/dispatcher.go)", largest, maxBody)
	}
}

func TestTheOwnTokenCheckLeavesConsolesIntrospectionLimitToPeople(t *testing.T) {
	const controller = "../../console/app/controllers/oauth/introspections_controller.rb"
	limit := copiedNumber(t, controller, `rate_limit to: (\d+), within: 1\.minute`)
	if own := int(time.Minute / ownKeepFor); own*10 > limit {
		t.Fatalf("ownKeepFor (factory/dispatcher/tokens.go) lets the Dispatcher check its own token %d times a minute, "+
			"more than a tenth of Console's introspection limit of %d a minute (%s)", own, limit, controller)
	}
}
