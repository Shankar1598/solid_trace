package capture_test

import (
	"testing"

	"github.com/solidtrace/cli/capture"
)

func TestNormaliseGivesNoNameForALocalPathOrAPartThatLeadsAway(t *testing.T) {
	for _, remote := range []string{
		"/srv/git/acme/shop.git",
		"../acme/shop",
		"file:///srv/acme/shop.git",
		"https://bitbucket.org/acme",
		"https://bitbucket.org/acme/../other/shop",
		"https://bitbucket.org/acme/./shop",
		"https://bitbucket.org/~acme/shop",
		"https://bitbucket.org//shop",
		"git@bitbucket.org:~/shop.git",
	} {
		if got, ok := capture.Normalise(remote); ok {
			t.Errorf("Normalise(%q) = %q, want no name", remote, got)
		}
	}
}

func TestAWorkspaceEntryMatchesOnlyTheRepositoriesOfThatWorkspace(t *testing.T) {
	if !capture.Matches("bitbucket.org/acme/*", "bitbucket.org/acme/shop") {
		t.Error("the workspace entry does not match its own repository")
	}
	if capture.Matches("bitbucket.org/acme/*", "bitbucket.org/acme-tools/shop") {
		t.Error("the workspace entry matches the repository of another workspace")
	}
}
