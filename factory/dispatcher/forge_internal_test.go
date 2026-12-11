package dispatcher

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/factory/forge"
	"github.com/solidtrace/factory/internal/fakeforge"
)

func forgeWorld(t *testing.T, wipRefs string) (*Dispatcher, *fakeforge.Forge) {
	t.Helper()
	f := fakeforge.New(t)
	f.AddRepo("example/shop", nil)
	d := &Dispatcher{
		config: Config{BitbucketAPIURL: f.APIURL(), BitbucketGitURL: f.GitURL(), WIPRefs: wipRefs},
		store:  testStore(t, filepath.Join(t.TempDir(), "d.sqlite3")),
	}
	return d, f
}

func TestAProjectsForgeUsesItsConnectionsToken(t *testing.T) {
	d, f := forgeWorld(t, "")
	dana := person{id: "1", email: "dana@example.com"}
	if _, err := d.store.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: f.Token}, dana, time.Now()); err != nil {
		t.Fatal(err)
	}
	f.Push("example/shop", "agent/r1", map[string]string{"fix.txt": "x\n"}, "Fix")

	fg, err := d.connectedForge("7", "bitbucket.org/example/shop", "bitbucket")
	if err != nil {
		t.Fatal(err)
	}
	pr, err := fg.OpenPR(context.Background(), "bitbucket.org/example/shop", forge.NewPR{Source: "agent/r1", Title: "Fix"})
	if err != nil || pr.State != forge.PROpen {
		t.Fatalf("open with the connection's token: %+v %v", pr, err)
	}
	if ref, _ := fg.WIPRef("r1"); ref != "refs/agent-wip/r1" {
		t.Errorf("the default WIP ref is %s", ref)
	}

	if _, err := d.store.saveConnection("7", "gitlab", connection{kind: "gitlab", token: f.Token}, dana, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ org, name, want string }{
		{"7", "gitlab", `of the kind "gitlab", which this Dispatcher does not know`},
		{"7", "", "name no forge connection"},
		{"7", "other", "no forge connection other"},
		{"8", "bitbucket", "no forge connection bitbucket"},
	} {
		if _, err := d.connectedForge(c.org, "bitbucket.org/example/shop", c.name); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("connectedForge(%q, %q): %v; want %q", c.org, c.name, err, c.want)
		}
	}
}

func TestTheOperatorSettingMovesTheWorkInProgressRefs(t *testing.T) {
	d, f := forgeWorld(t, forge.WIPInBranches)
	for _, c := range []struct{ kind, repository string }{
		{"bitbucket", "bitbucket.org/example/shop"},
		{"github", "github.com/example/shop"},
	} {
		if _, err := d.store.saveConnection("7", c.kind, connection{kind: c.kind, token: f.Token}, person{id: "1"}, time.Now()); err != nil {
			t.Fatal(err)
		}
		fg, err := d.connectedForge("7", c.repository, c.kind)
		if err != nil {
			t.Fatal(err)
		}
		if ref, _ := fg.WIPRef("r1"); ref != "refs/heads/agent-wip/r1" {
			t.Errorf("the WIP ref of a %s connection with the setting is %s", c.kind, ref)
		}
	}
}

func TestTheRepositorysHostChoosesItsForge(t *testing.T) {
	d, f := forgeWorld(t, "")
	fg, err := d.forgeOf("7", "bitbucket.org/example/shop", "")
	if err != nil {
		t.Fatal(err)
	}
	if url, err := fg.CloneURL("bitbucket.org/example/shop"); err != nil || url != f.CloneURL("example/shop") {
		t.Errorf("the clone URL is %q, %v; want the Bitbucket one %q", url, err, f.CloneURL("example/shop"))
	}
	if user := fg.GitUser(); user != forge.BitbucketTokenUser {
		t.Errorf("the git user with no connection is %q", user)
	}
	gh, err := d.forgeOf("7", "github.com/example/shop", "")
	if err != nil {
		t.Fatal(err)
	}
	if url, err := gh.CloneURL("github.com/example/shop"); err != nil || url != "https://github.com/example/shop.git" {
		t.Errorf("the GitHub clone URL is %q, %v", url, err)
	}
	if user := gh.GitUser(); user != forge.GitHubTokenUser {
		t.Errorf("the GitHub git user is %q", user)
	}
	if _, err := d.forgeOf("7", "gitlab.com/example/shop", ""); err == nil || !strings.Contains(err.Error(), "(bitbucket.org, github.com)") {
		t.Errorf("a repository on an unknown host: %v; want the known hosts", err)
	}
}
