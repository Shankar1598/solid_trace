package wrapper_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/factorytest"
)

func TestATaskRunOnAGitHubRepositorySavesItsWorkOpensItsPRAndClosesWhenThePRMerges(t *testing.T) {
	env := factorytest.New(t, factorytest.Executions)
	env.GitHubProject("shop")
	ana := env.Member("Ana")
	env.Config.CheckpointInterval = 5 * time.Minute
	env.Restart()
	step, stepDone := shellStep(t, "echo one > work.txt")
	wait, open := gate(t)
	out := t.TempDir()
	env.Runner.Agent(takeTask, initLine(t), step, wait, commitStep,
		recorded(out, "pr", `solidtrace pr --title "Fix the cart"`),
		reportStep("--outcome", "done", "--summary", "Fixed the cart"), reply, result, waitForEnd)
	id := start(t, env, ana, "Fix the cart")
	stepDone()

	env.Clock.Advance(5 * time.Minute)
	wip := "refs/agent-wip/" + id
	saved := wipRefOf(t, env, wip, "")
	if body, _ := env.Forge.File("example/shop", saved, "work.txt"); body != "one\n" {
		t.Errorf("work.txt in the save %s: %q", wip, body)
	}
	open()
	waitFor(t, env, ana, id, dispatcherapi.StateDone)
	prs := env.Forge.PRs("example/shop")
	if len(prs) != 1 || prs[0].Title != "Fix the cart" {
		t.Fatalf("the PRs on the forge: %+v\npr: %s", prs, readRecorded(t, out, "pr"))
	}
	if !slices.Contains(env.Forge.GitHubRequests(), "POST /github/repos/example/shop/pulls") {
		t.Errorf("the PR did not open with the GitHub API: %v", env.Forge.GitHubRequests())
	}

	env.Forge.SetState("example/shop", prs[0].ID, "MERGED")
	env.Clock.Advance(prCheckEvery)
	env.CheckClosedRuns()
	closedEvent(t, env, id, dispatcherapi.StateDone, "merged", "pr_merged")
	if _, ok := env.Forge.Ref("example/shop", wip); ok {
		t.Errorf("the WIP ref %s of the Closed Run is not deleted", wip)
	}
	if !slices.Contains(env.Forge.GitHubRequests(), "DELETE /github/repos/example/shop/git/"+wip) {
		t.Errorf("the WIP ref was not deleted with the GitHub API: %v", env.Forge.GitHubRequests())
	}
}

func TestAPRThatChangesAWorkflowWithNoWorkflowsPermissionTellsTheAgentWhy(t *testing.T) {
	env := factorytest.New(t, factorytest.Executions)
	env.GitHubProject("shop")
	ana := env.Member("Ana")
	env.Restart()
	env.Forge.RefusePushes("example/shop", "refusing to allow a Personal Access Token to create or update workflow "+
		".github/workflows/ci.yml without workflows permission")
	out := t.TempDir()
	env.Runner.Agent(takeTask, initLine(t), commitStep,
		recorded(out, "pr", `solidtrace pr --title "Bump Go in CI"`),
		reportStep("--outcome", "done", "--summary", "Bumped Go in CI"), reply, result, waitForEnd)
	id := start(t, env, ana, "Bump Go in CI")
	waitFor(t, env, ana, id, dispatcherapi.StateDone)

	pr := readRecorded(t, out, "pr")
	if !strings.Contains(pr, "Workflows permission") || strings.Contains(pr, "pull, merge and try again") {
		t.Errorf("the agent's pr output does not name the Workflows permission:\n%s", pr)
	}
}

func TestTheDispatcherTriesAgainToDeleteAGitHubWIPRefThatGitHubKept(t *testing.T) {
	env := factorytest.New(t, factorytest.Executions)
	env.GitHubProject("shop")
	ana := env.Member("Ana")
	env.Restart()
	id, pr := runWithPR(t, env, ana)
	wip := addWIPRef(t, env, id)
	env.Forge.SetState("example/shop", pr.ID, "MERGED")
	env.Forge.FailNextOnPathContaining("/git/"+wip, http.StatusUnprocessableEntity, "Validation Failed")

	env.Clock.Advance(prCheckEvery)
	env.CheckClosedRuns()
	closedEvent(t, env, id, dispatcherapi.StateDone, "merged", "pr_merged")
	if _, ok := env.Forge.Ref("example/shop", wip); !ok {
		t.Fatalf("GitHub refused the delete, but the WIP ref is gone")
	}

	env.Clock.Advance(prCheckEvery)
	env.CheckClosedRuns()
	if _, ok := env.Forge.Ref("example/shop", wip); ok {
		t.Errorf("the WIP ref %s that GitHub kept is not deleted at the next check", wip)
	}
}
