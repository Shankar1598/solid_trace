package forge_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/solidtrace/factory/forge"
	"github.com/solidtrace/factory/internal/fakeforge"
)

const githubRepository = "github.com/team/app"

func newGitHub(t *testing.T) (*fakeforge.Forge, *forge.GitHub) {
	t.Helper()
	f := fakeforge.New(t)
	f.AddRepo(fakeRepo, map[string]string{"README.md": "hello\n"})
	return f, &forge.GitHub{APIURL: f.GitHubAPIURL(), GitURL: f.GitURL(), Token: f.Token}
}

func githubClone(t *testing.T, g *forge.GitHub) string {
	t.Helper()
	url, err := g.CloneURL(githubRepository)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := g.CredentialConfig(tokenFile(t, g.Token))
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(t.TempDir(), "checkout")
	mustGit(t, "", forge.GitArgs(settings), "clone", "-q", url, work)
	return work
}

func TestTheGitHubCredentialHelperGivesGitTheTokenForGitHubOnly(t *testing.T) {
	f, g := newGitHub(t)
	if g.GitUser() != "x-access-token" {
		t.Errorf("the git user is %q, want x-access-token", g.GitUser())
	}
	url, err := g.CloneURL(githubRepository)
	if err != nil || url != f.CloneURL(fakeRepo) {
		t.Fatalf("the clone URL is %q, %v; want %s", url, err, f.CloneURL(fakeRepo))
	}
	if url, _ := (&forge.GitHub{}).CloneURL(githubRepository); url != "https://github.com/team/app.git" {
		t.Errorf("the default clone URL is %s", url)
	}
	settings, err := g.CredentialConfig(tokenFile(t, f.Token))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(url, f.Token) || strings.Contains(strings.Join(forge.GitArgs(settings), " "), f.Token) {
		t.Fatalf("the token is in the URL %q or in the git settings %v", url, settings)
	}
	work := githubClone(t, g)
	if body, _ := os.ReadFile(filepath.Join(work, "README.md")); string(body) != "hello\n" {
		t.Fatalf("README.md in the clone = %q", body)
	}

	cmd := exec.Command("git", append(forge.GitArgs(settings), "credential", "fill")...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=/bin/false")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=example.com\npath=other/app.git\n\n")
	if out, _ := cmd.CombinedOutput(); strings.Contains(string(out), f.Token) {
		t.Fatalf("git gave the token to example.com:\n%s", out)
	}
}

func TestARepositoryOutsideGitHubIsRefused(t *testing.T) {
	_, g := newGitHub(t)
	for _, r := range []string{"bitbucket.org/team/app", "github.com/team", "github.com/team/app/more", ""} {
		if _, err := g.CloneURL(r); err == nil {
			t.Errorf("CloneURL(%q) worked; want an error", r)
		}
		if _, err := g.OpenPR(context.Background(), r, forge.NewPR{Source: "agent/r1", Title: "T"}); err == nil {
			t.Errorf("OpenPR(%q) worked; want an error", r)
		}
	}
}

func TestOpenUpdateAndReadAGitHubPR(t *testing.T) {
	f, g := newGitHub(t)
	ctx := context.Background()
	f.Push(fakeRepo, "agent/r1", map[string]string{"fix.txt": "x\n"}, "Fix")

	opened, err := g.OpenPR(ctx, githubRepository, forge.NewPR{Source: "agent/r1", Destination: "main",
		Title: "Fix the bug", Description: "The agent's text"})
	if err != nil {
		t.Fatal(err)
	}
	if opened.ID != 1 || opened.State != forge.PROpen || opened.Source != "agent/r1" || opened.Destination != "main" ||
		opened.Title != "Fix the bug" || opened.Description != "The agent's text" ||
		opened.Link != f.URL()+"/team/app/pull/1" {
		t.Fatalf("the opened PR = %+v", opened)
	}

	updated, err := g.UpdatePR(ctx, githubRepository, opened.ID, forge.PRText{Description: "The agent's text\n\nChecks: passed"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Title != "Fix the bug" || updated.Description != "The agent's text\n\nChecks: passed" {
		t.Fatalf("after an update of the description only: %+v; want the old title", updated)
	}
	if _, err := g.UpdatePR(ctx, githubRepository, opened.ID, forge.PRText{Title: "Fix the bug in fix.txt"}); err != nil {
		t.Fatal(err)
	}
	if p := f.PRs(fakeRepo)[0]; p.Title != "Fix the bug in fix.txt" || p.Description != "The agent's text\n\nChecks: passed" {
		t.Fatalf("on the forge after an update of the title only: %+v", p)
	}
	if p, err := g.PR(ctx, githubRepository, 1); err != nil || p.Title != "Fix the bug in fix.txt" || p.Source != "agent/r1" {
		t.Fatalf("PR 1: %+v %v", p, err)
	}

	f.Git(fakeRepo, "branch", "develop", "main")
	f.Git(fakeRepo, "symbolic-ref", "HEAD", "refs/heads/develop")
	f.Push(fakeRepo, "agent/r2", map[string]string{"b.txt": "b\n"}, "B")
	if second, err := g.OpenPR(ctx, githubRepository, forge.NewPR{Source: "agent/r2", Title: "B"}); err != nil ||
		second.Destination != "develop" || second.Description != "" {
		t.Fatalf("a PR with no destination and no description: %+v %v; want the default branch develop", second, err)
	}
}

func TestTheGitHubPRStateMapsToTheFactorysState(t *testing.T) {
	f, g := newGitHub(t)
	ctx := context.Background()
	for _, branch := range []string{"agent/r1", "agent/r2", "agent/r3"} {
		f.Push(fakeRepo, branch, map[string]string{"work.txt": branch}, "Work")
		if _, err := g.OpenPR(ctx, githubRepository, forge.NewPR{Source: branch, Destination: "main", Title: branch}); err != nil {
			t.Fatal(err)
		}
	}
	f.SetState(fakeRepo, 2, "MERGED")
	f.SetState(fakeRepo, 3, "DECLINED")
	for id, want := range map[int]forge.PRState{1: forge.PROpen, 2: forge.PRMerged, 3: forge.PRDeclined} {
		if p, err := g.PR(ctx, githubRepository, id); err != nil || p.State != want {
			t.Errorf("PR %d: %+v %v; want %s", id, p, err, want)
		}
	}
}

func TestAGitHubSaveToTheWorkInProgressRefAndItsDelete(t *testing.T) {
	f, g := newGitHub(t)
	ctx := context.Background()
	work := githubClone(t, g)
	commit := commitWork(t, work)

	ref, err := g.SaveWIP(ctx, work, githubRepository, "r1", commit)
	if err != nil {
		t.Fatal(err)
	}
	if ref != "refs/agent-wip/r1" {
		t.Errorf("the saved ref is %s", ref)
	}
	if sha, ok := f.Ref(fakeRepo, ref); !ok || sha != commit {
		t.Fatalf("%s on the remote = %q %v; want %s", ref, sha, ok, commit)
	}
	if pushes := f.Pushes(); len(pushes) != 1 || pushes[0].User != fakeforge.FactoryAuthor {
		t.Errorf("the pushes = %+v; want one with the token", pushes)
	}
	f.Git(fakeRepo, "update-ref", "refs/agent-wip/r1-kept", commit)

	if err := g.DeleteWIP(ctx, githubRepository, "r1"); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"refs/agent-wip/r1", "refs/agent-wip/r1-kept"} {
		if _, ok := f.Ref(fakeRepo, r); ok {
			t.Errorf("%s is still there after the delete", r)
		}
	}
	if err := g.DeleteWIP(ctx, githubRepository, "r1"); err != nil {
		t.Errorf("a delete of absent refs (GitHub's 422): %v", err)
	}
	f.FailNext(http.StatusNotFound, "Not Found")
	if err := g.DeleteWIP(ctx, githubRepository, "r1"); err == nil || !strings.Contains(err.Error(), "404") ||
		!strings.Contains(err.Error(), "that the connection's token can see it") {
		t.Errorf("a delete that GitHub answers with 404 (the token cannot see the repository): %v; want the error", err)
	}
	f.FailNext(http.StatusForbidden, "Resource not accessible by personal access token")
	if err := g.DeleteWIP(ctx, githubRepository, "r1"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("a delete that GitHub refuses with 403: %v; want the error", err)
	}
}

func TestAGitHubWorkInProgressRefThatGitHubKeepsIsAnError(t *testing.T) {
	for _, message := range []string{"Validation Failed", "Cannot delete this protected branch"} {
		t.Run(message, func(t *testing.T) {
			f, g := newGitHub(t)
			ctx := context.Background()
			work := githubClone(t, g)
			commit := commitWork(t, work)
			if _, err := g.SaveWIP(ctx, work, githubRepository, "r1", commit); err != nil {
				t.Fatal(err)
			}
			f.FailNext(http.StatusUnprocessableEntity, message)
			err := g.DeleteWIP(ctx, githubRepository, "r1")
			if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), message) {
				t.Errorf("a delete that GitHub refuses with 422 %q: %v; want the error", message, err)
			}
			if _, ok := f.Ref(fakeRepo, "refs/agent-wip/r1"); !ok {
				t.Fatal("refs/agent-wip/r1 is not there; the fake did not refuse the delete")
			}
		})
	}
}

func TestTheGitHubWorkInProgressRefCanBeABranch(t *testing.T) {
	f, g := newGitHub(t)
	ctx := context.Background()
	g.WIPRefs = forge.WIPInBranches
	work := githubClone(t, g)
	commit := commitWork(t, work)
	if ref, err := g.SaveWIP(ctx, work, githubRepository, "r1", commit); err != nil || ref != "refs/heads/agent-wip/r1" {
		t.Fatalf("the save: %q %v", ref, err)
	}
	if sha, ok := f.Ref(fakeRepo, "refs/heads/agent-wip/r1"); !ok || sha != commit {
		t.Fatalf("refs/heads/agent-wip/r1 = %q %v; want %s", sha, ok, commit)
	}
	if err := g.DeleteWIP(ctx, githubRepository, "r1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Ref(fakeRepo, "refs/heads/agent-wip/r1"); ok {
		t.Fatal("refs/heads/agent-wip/r1 is still there after the delete")
	}
}

func TestAGitHubSaveWithAWrongTokenGivesTheTokenHint(t *testing.T) {
	_, g := newGitHub(t)
	work := githubClone(t, g)
	commit := commitWork(t, work)
	g.Token = "not-the-token"
	_, err := g.SaveWIP(context.Background(), work, githubRepository, "r1", commit)
	if err == nil {
		t.Fatal("a save with a wrong token worked")
	}
	if !strings.Contains(err.Error(), "refs/agent-wip/r1") || !strings.Contains(err.Error(), githubRepository) ||
		!strings.Contains(err.Error(), "solidtrace connections set") || strings.Contains(err.Error(), "not-the-token") {
		t.Errorf("the reason %q must name the ref and the repository and give the token hint, with no token", err)
	}
}

func TestAGitHubPushThatGitHubRefusesGivesTheGitHubHint(t *testing.T) {
	cases := []struct {
		name   string
		refuse func(f *fakeforge.Forge)
		want   string
	}{
		{"a token that lacks a permission", func(f *fakeforge.Forge) { f.ForbidGit(fakeRepo) },
			"Contents (read and write), Pull requests (read and write) and Metadata (read)"},
		{"a change to a workflow", func(f *fakeforge.Forge) {
			f.RefusePushes(fakeRepo, "refusing to allow a Personal Access Token to create or update workflow "+
				"`.github/workflows/ci.yml` without `workflows` permission")
		}, "an Admin gives the connection's token Workflows (read and write) too"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, g := newGitHub(t)
			work := githubClone(t, g)
			commit := commitWork(t, work)
			c.refuse(f)
			_, err := g.SaveWIP(context.Background(), work, githubRepository, "r1", commit)
			var fe *forge.Error
			if !errors.As(err, &fe) || fe.Forge != "GitHub" || !strings.Contains(fe.Hint, c.want) {
				t.Errorf("the save's error %v; want the GitHub hint %q", err, c.want)
			}
		})
	}
}

func TestAGitHubDefaultBranchFileThatCannotBeReadGivesAClearReason(t *testing.T) {
	cases := []struct {
		name, at string
		status   int
	}{
		{"the repository read is forbidden", "", http.StatusForbidden},
		{"the default branch read fails", "/git/ref/", http.StatusInternalServerError},
		{"the file read is forbidden", "/contents/", http.StatusForbidden},
		{"the file read fails", "/contents/", http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, g := newGitHub(t)
			f.Push(fakeRepo, "main", map[string]string{".solidtrace/factory.toml": "root\n"}, "A factory file")
			f.FailNextOnPathContaining(c.at, c.status, "GitHub cannot answer now")
			path, _, err := g.DefaultBranchFile(context.Background(), githubRepository, ".solidtrace/factory.toml")
			var fe *forge.Error
			if !errors.As(err, &fe) || fe.Status != c.status || !strings.Contains(err.Error(), "read the factory file") {
				t.Errorf("got %q and the error %v; want the HTTP %d error, not \"no file\"", path, err, c.status)
			}
		})
	}
}

func TestAGitHubFactoryPathThatIsNotAFileGivesAClearReason(t *testing.T) {
	f, g := newGitHub(t)
	f.AddRepo("team/lib", map[string]string{"lib.txt": "lib\n"})
	f.AddSubmodule(fakeRepo, "main", ".solidtrace/factory.toml", f.CloneURL("team/lib"), "team/lib")
	path, _, err := g.DefaultBranchFile(context.Background(), githubRepository, ".solidtrace/factory.toml")
	if err == nil || !strings.Contains(err.Error(), ".solidtrace/factory.toml is not a file") {
		t.Errorf("a submodule at the factory file's path: %q, %v; want the error", path, err)
	}
}

func TestTheGitHubDefaultBranchAndItsFile(t *testing.T) {
	ctx := context.Background()
	f, g := newGitHub(t)
	main := f.Push(fakeRepo, "main", map[string]string{"apps/shop/.solidtrace/factory.toml": "folder\n",
		".solidtrace/factory.toml": "root\n"}, "Two factory files")
	f.Push(fakeRepo, "feature", map[string]string{"apps/admin/.solidtrace/factory.toml": "branch\n"}, "A change on a branch")

	cases := []struct {
		name  string
		paths []string
		want  string
		body  string
	}{
		{"the folder's file wins", []string{"apps/shop/.solidtrace/factory.toml", ".solidtrace/factory.toml"},
			"apps/shop/.solidtrace/factory.toml", "folder\n"},
		{"the root's file when the folder has none", []string{"apps/admin/.solidtrace/factory.toml", ".solidtrace/factory.toml"},
			".solidtrace/factory.toml", "root\n"},
		{"none", []string{"apps/admin/.solidtrace/factory.toml", "no/such/file.toml"}, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, body, err := g.DefaultBranchFile(ctx, githubRepository, c.paths...)
			if err != nil {
				t.Fatal(err)
			}
			if path != c.want || string(body) != c.body {
				t.Errorf("got %q %q, want %q %q", path, body, c.want, c.body)
			}
		})
	}
	for _, request := range f.GitHubRequests() {
		if strings.Contains(request, "/contents/") && !strings.HasSuffix(request, "?ref="+main) {
			t.Errorf("the read %s is not at the default branch's commit %s", request, main)
		}
	}

	if branch, err := g.DefaultBranch(ctx, githubRepository); err != nil || branch != "main" {
		t.Errorf("the default branch is %q, %v; want main", branch, err)
	}
	f.Git(fakeRepo, "symbolic-ref", "HEAD", "refs/heads/feature")
	if branch, err := g.DefaultBranch(ctx, githubRepository); err != nil || branch != "feature" {
		t.Errorf("after the default branch changed, it is %q, %v; want feature", branch, err)
	}
	if path, body, err := g.DefaultBranchFile(ctx, githubRepository, "apps/admin/.solidtrace/factory.toml"); err != nil ||
		string(body) != "branch\n" {
		t.Errorf("after the default branch changed: %q %q %v", path, body, err)
	}
}

func TestAnEmptyGitHubRepositoryHasNoDefaultBranchAndNoFile(t *testing.T) {
	ctx := context.Background()
	f, g := newGitHub(t)
	f.AddEmptyRepo("team/empty")
	const empty = "github.com/team/empty"
	if branch, err := g.DefaultBranch(ctx, empty); err != nil || branch != "" {
		t.Errorf("the default branch of an empty repository is %q, %v; want \"\"", branch, err)
	}
	if path, body, err := g.DefaultBranchFile(ctx, empty, ".solidtrace/factory.toml"); err != nil || path != "" || body != nil {
		t.Errorf("the file of an empty repository: %q %q %v", path, body, err)
	}
}

func TestTheGitHubRepositoryIsPrivateOrPublic(t *testing.T) {
	f, g := newGitHub(t)
	ctx := context.Background()
	if private, err := g.Private(ctx, githubRepository); err != nil || !private {
		t.Errorf("Private: %v %v; want true", private, err)
	}
	f.SetPublic(fakeRepo, true)
	if private, err := g.Private(ctx, githubRepository); err != nil || private {
		t.Errorf("Private of a public repository: %v %v; want false", private, err)
	}
}

func TestGitHubPRCommentsNeedGitHubWebhooks(t *testing.T) {
	_, g := newGitHub(t)
	ctx := context.Background()
	_, read := g.PRComments(ctx, githubRepository, 1)
	_, post := g.PostPRComment(ctx, githubRepository, 1, forge.NewComment{Text: "Thanks"})
	for _, err := range []error{read, post} {
		var fe *forge.Error
		if !errors.As(err, &fe) || !strings.Contains(err.Error(), "GitHub webhooks") {
			t.Errorf("the error %v must be a *forge.Error that names GitHub webhooks", err)
		}
	}
}

func TestAGitHubAPIErrorGivesAClearReason(t *testing.T) {
	ctx := context.Background()
	readPR := func(g *forge.GitHub) error { _, err := g.PR(ctx, githubRepository, 1); return err }
	cases := []struct {
		name  string
		setup func(f *fakeforge.Forge, g *forge.GitHub)
		call  func(g *forge.GitHub) error
		want  []string
	}{
		{"a token that is not valid", func(f *fakeforge.Forge, g *forge.GitHub) { g.Token = "not-the-token" }, readPR,
			[]string{"read the PR", githubRepository, "401", "Bad credentials", "solidtrace connections set"}},
		{"an absent branch", nil,
			func(g *forge.GitHub) error {
				_, err := g.OpenPR(ctx, githubRepository, forge.NewPR{Source: "agent/absent", Destination: "main", Title: "T"})
				return err
			},
			[]string{"open the PR", "422", "Validation Failed; head: invalid"}},
		{"an absent repository", nil,
			func(g *forge.GitHub) error { _, err := g.PR(ctx, "github.com/team/other", 1); return err },
			[]string{"github.com/team/other", "404", "Not Found", "that the connection's token can see it"}},
		{"a permission that the token lacks", func(f *fakeforge.Forge, g *forge.GitHub) {
			f.FailNext(http.StatusForbidden, "Resource not accessible by personal access token")
		}, readPR, []string{"403", "Resource not accessible", "Pull requests (read and write)"}},
		{"the rate limit", func(f *fakeforge.Forge, g *forge.GitHub) { f.RateLimitNext() }, readPR,
			[]string{"403", "rate limit exceeded", "GitHub limits the rate of requests"}},
		{"the secondary rate limit", func(f *fakeforge.Forge, g *forge.GitHub) { f.SecondaryRateLimitNext() }, readPR,
			[]string{"403", "secondary rate limit", "GitHub limits the rate of requests"}},
		{"the secondary rate limit with no Retry-After", func(f *fakeforge.Forge, g *forge.GitHub) {
			f.FailNext(http.StatusForbidden, "You have exceeded a secondary rate limit. Please wait a few minutes before you try again.")
		}, readPR, []string{"403", "secondary rate limit", "GitHub limits the rate of requests"}},
		{"GitHub is down", func(f *fakeforge.Forge, g *forge.GitHub) {
			f.FailNext(http.StatusServiceUnavailable, "Service unavailable")
		}, readPR, []string{"503", "Service unavailable", "try again"}},
		{"no answer", func(f *fakeforge.Forge, g *forge.GitHub) { g.APIURL = "http://127.0.0.1:1" }, readPR,
			[]string{"read the PR", "GitHub did not answer"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, g := newGitHub(t)
			if c.setup != nil {
				c.setup(f, g)
			}
			err := c.call(g)
			var fe *forge.Error
			if !errors.As(err, &fe) {
				t.Fatalf("the error %v is not a *forge.Error", err)
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("the reason %q does not have %q", err, w)
				}
			}
		})
	}
}

func TestAGitHubReasonNeverHoldsTheTokenThatAnAnswerEchoes(t *testing.T) {
	f, g := newGitHub(t)
	f.FailNext(http.StatusBadRequest, "the token "+f.Token+" is not valid here")
	_, err := g.PR(context.Background(), githubRepository, 1)
	if err == nil || strings.Contains(err.Error(), f.Token) || !strings.Contains(err.Error(), "[token]") {
		t.Errorf("the reason %v must show [token] in place of the token", err)
	}
	g.HTTP = &http.Client{Transport: errorTransport{errors.New("proxy refused Bearer " + f.Token)}}
	_, err = g.PR(context.Background(), githubRepository, 1)
	if err == nil || strings.Contains(err.Error(), f.Token) || !strings.Contains(err.Error(), "[token]") {
		t.Errorf("the network reason %v must show [token] in place of the token", err)
	}
}
