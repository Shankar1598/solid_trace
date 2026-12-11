package wrapper_test

import (
	"slices"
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
