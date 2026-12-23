package forge_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/factory/forge"
	"github.com/solidtrace/factory/internal/fakeforge"
)

// outcomeForge is one forge with a clock that the test moves.
type outcomeForge struct {
	forge.Forge
	fake       *fakeforge.Forge
	repository string
	now        atomic.Pointer[time.Time]
}

func (w *outcomeForge) clock() time.Time { return *w.now.Load() }

func (w *outcomeForge) advance(d time.Duration) {
	next := w.clock().Add(d)
	w.now.Store(&next)
}

// open opens a PR of the branch, which must have a commit.
func (w *outcomeForge) open(t *testing.T, branch, base string) int {
	t.Helper()
	pr, err := w.OpenPR(context.Background(), w.repository, forge.NewPR{Source: branch, Destination: base, Title: "Fix"})
	if err != nil {
		t.Fatal(err)
	}
	return pr.ID
}

func (w *outcomeForge) facts(t *testing.T, id int) forge.PRFacts {
	t.Helper()
	facts, err := w.PRFacts(context.Background(), w.repository, id)
	if err != nil {
		t.Fatal(err)
	}
	return facts
}

func (w *outcomeForge) prCommits(t *testing.T, id int) ([]forge.Commit, bool) {
	t.Helper()
	commits, complete, err := w.PRCommits(context.Background(), w.repository, id)
	if err != nil {
		t.Fatal(err)
	}
	return commits, complete
}

func (w *outcomeForge) after(t *testing.T, branch, merge string, since time.Time) []forge.Commit {
	t.Helper()
	commits, err := w.CommitsAfter(context.Background(), w.repository, branch, merge, since)
	if err != nil {
		t.Fatal(err)
	}
	return commits
}

func eachForge(t *testing.T, test func(t *testing.T, w *outcomeForge)) {
	for _, name := range []string{"Bitbucket", "GitHub"} {
		t.Run(name, func(t *testing.T) {
			w := &outcomeForge{fake: fakeforge.New(t)}
			start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
			w.now.Store(&start)
			w.fake.Now = w.clock
			w.fake.AddRepo(fakeRepo, nil)
			w.fake.AddCommits(fakeRepo, "main", fakeforge.Commit{Message: "Before the PR"})
			w.repository, w.Forge = repository, &forge.Bitbucket{APIURL: w.fake.APIURL(), Token: w.fake.Token}
			if name == "GitHub" {
				w.repository, w.Forge = githubRepository, &forge.GitHub{APIURL: w.fake.GitHubAPIURL(), Token: w.fake.Token}
			}
			w.advance(time.Hour)
			test(t, w)
		})
	}
}

func isAt(got *time.Time, want time.Time) bool { return got != nil && got.Equal(want) }

func hashesOf(commits []forge.Commit) []string {
	var hashes []string
	for _, c := range commits {
		hashes = append(hashes, c.Hash)
	}
	return hashes
}

func numbered(n int) []fakeforge.Commit {
	commits := make([]fakeforge.Commit, n)
	for i := range commits {
		commits[i].Message = fmt.Sprintf("Commit %d", i)
	}
	return commits
}

func TestTheFactsOfAMergedPRHaveItsTimesItsWholeMergeCommitAndItsBase(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		w.fake.AddCommits(fakeRepo, "release/2", fakeforge.Commit{Message: "Start the release"})
		w.fake.AddCommits(fakeRepo, "agent/r1", fakeforge.Commit{Message: "Fix"})
		opened := w.clock()
		id := w.open(t, "agent/r1", "release/2")

		if got := w.facts(t, id); !isAt(got.Opened, opened) || got.Decided != nil || got.Base != "release/2" {
			t.Errorf("the facts of the open PR are %+v, want opened at %s, not decided, and the base release/2", got, opened)
		}

		w.advance(26 * time.Hour)
		merged := w.clock()
		merge := w.fake.Merge(fakeRepo, id)
		w.advance(time.Hour)
		w.fake.PersonComments(fakeRepo, id, fakeforge.Comment{Author: "Asha", Body: "Thanks"})

		got := w.facts(t, id)
		if !isAt(got.Opened, opened) || !isAt(got.Decided, merged) {
			t.Errorf("the PR is opened at %v and decided at %v, want %s and %s", got.Opened, got.Decided, opened, merged)
		}
		if got.MergeCommit != merge || got.Base != "release/2" {
			t.Errorf("the merge commit is %q on %q, want the whole hash %s on release/2", got.MergeCommit, got.Base, merge)
		}
	})
}

func TestADeclinedPRIsDecidedAtItsDeclineAndNotAtALaterComment(t *testing.T) {
	for _, state := range []string{"DECLINED", "SUPERSEDED"} {
		t.Run(state, func(t *testing.T) {
			eachForge(t, func(t *testing.T, w *outcomeForge) {
				w.fake.AddCommits(fakeRepo, "agent/r1", fakeforge.Commit{Message: "Fix"})
				id := w.open(t, "agent/r1", "main")
				w.fake.PersonComments(fakeRepo, id, fakeforge.Comment{Author: "Asha", Body: "No"})
				w.advance(3 * time.Hour)
				declined := w.clock()
				w.fake.SetState(fakeRepo, id, state)
				for range 130 {
					w.advance(time.Minute)
					w.fake.PersonComments(fakeRepo, id, fakeforge.Comment{Author: "Asha", Body: "One more thing"})
				}

				if got := w.facts(t, id); !isAt(got.Decided, declined) || got.MergeCommit != "" {
					t.Errorf("the facts are %+v, want decided at %s and no merge commit", got, declined)
				}
			})
		})
	}
}

// The forge gives an answer with none of the values.
func TestAFactThatTheForgeDoesNotGiveIsUnknownAndNoError(t *testing.T) {
	for name, state := range map[string]string{"Bitbucket": "MERGED", "Bitbucket, declined": "DECLINED", "GitHub": "closed"} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.URL.Path, "/activity") {
					fmt.Fprint(w, `{"values": [{"approval": {"date": "2026-12-01T09:00:00Z"}}, {"something": "else"}]}`)
					return
				}
				fmt.Fprintf(w, `{"id": 4, "number": 4, "state": %q, "merge_commit": null, "merge_commit_sha": null}`, state)
			}))
			t.Cleanup(api.Close)
			f, repo := forge.Forge(&forge.Bitbucket{APIURL: api.URL}), repository
			if name == "GitHub" {
				f, repo = &forge.GitHub{APIURL: api.URL}, githubRepository
			}

			got, err := f.PRFacts(context.Background(), repo, 4)

			if err != nil || got.Opened != nil || got.Decided != nil || got.MergeCommit != "" {
				t.Errorf("the facts are %+v (%v), want no value and no error", got, err)
			}
			if calls.Load() == 0 {
				t.Error("the forge got no request")
			}
		})
	}
}

func TestThePRCommitsAreOldestFirstWithTheirAuthorsAndWithoutTheMergeCommit(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		want := w.fake.AddCommits(fakeRepo, "agent/r1", fakeforge.Commit{Email: fakeforge.FactoryEmail, Message: "Fix\n\nThe tax was wrong."})
		id := w.open(t, "agent/r1", "main")
		w.advance(time.Hour)
		w.fake.AddCommits(fakeRepo, "main", fakeforge.Commit{Message: "Other work on main"})
		w.advance(time.Hour)
		updated := w.clock()
		want = append(want, w.fake.AddCommits(fakeRepo, "agent/r1",
			fakeforge.Commit{Email: "asha@example.com", Message: "Update the branch", Merge: "main", Authored: updated.Add(-time.Minute)},
			fakeforge.Commit{Email: "deps@example.com", Message: "Bump a dependency", Bot: true})...)

		check := func(when string) {
			t.Helper()
			got, complete := w.prCommits(t, id)
			if !slices.Equal(hashesOf(got), want) || !complete {
				t.Fatalf("%s, the commits are %+v (complete %v), want %v and complete", when, got, complete, want)
			}
			if got[0].AuthorEmail != fakeforge.FactoryEmail || got[1].AuthorEmail != "asha@example.com" || got[2].AuthorEmail != "deps@example.com" {
				t.Errorf("%s, the authors are %q, %q and %q", when, got[0].AuthorEmail, got[1].AuthorEmail, got[2].AuthorEmail)
			}
			if got[0].Bot || got[1].Bot || !got[2].Bot {
				t.Errorf("%s, bot is %v, %v and %v, want it only for the last commit", when, got[0].Bot, got[1].Bot, got[2].Bot)
			}
			if !strings.HasPrefix(got[0].Message, "Fix\n\nThe tax was wrong.") || !got[1].At.Equal(updated) {
				t.Errorf("%s, the first message is %q and the second commit is at %s, want the whole message and the commit time %s",
					when, got[0].Message, got[1].At, updated)
			}
		}
		check("while the PR is open")
		w.advance(time.Hour)
		w.fake.Merge(fakeRepo, id)
		check("after the merge")
	})
}

func TestThePRCommitsComeFromEachPage(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		want := w.fake.AddCommits(fakeRepo, "agent/r1", numbered(230)...)
		id := w.open(t, "agent/r1", "main")
		w.fake.Merge(fakeRepo, id)

		if got, complete := w.prCommits(t, id); !slices.Equal(hashesOf(got), want) || !complete {
			t.Errorf("got %d commits (complete %v), want the %d commits, oldest first, and complete", len(got), complete, len(want))
		}
	})
}

func TestGitHubGivesAtMost250CommitsOfAPR(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		w.fake.AddCommits(fakeRepo, "agent/r1", numbered(250)...)
		w.fake.AddCommits(fakeRepo, "agent/r2", numbered(251)...)
		full, more := w.open(t, "agent/r1", "main"), w.open(t, "agent/r2", "main")

		if got, complete := w.prCommits(t, full); len(got) != 250 || !complete {
			t.Errorf("a PR of 250 commits gives %d (complete %v), want 250 and complete", len(got), complete)
		}
		got, complete := w.prCommits(t, more)
		if cut := w.repository == githubRepository; complete == cut || (!cut && len(got) != 251) {
			t.Errorf("a PR of 251 commits gives %d (complete %v), want complete %v", len(got), complete, !cut)
		}
	})
}

func TestTheCommitsAfterAMergeAreTheNewOnesOfTheBranch(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		w.fake.AddCommits(fakeRepo, "agent/r1", fakeforge.Commit{Message: "Fix"})
		before, _ := w.fake.Ref(fakeRepo, "refs/heads/agent/r1")
		id := w.open(t, "agent/r1", "main")
		w.advance(time.Hour)
		since := w.clock()
		merge := w.fake.Merge(fakeRepo, id)
		w.advance(time.Hour)
		w.fake.AddCommits(fakeRepo, "other", fakeforge.Commit{Message: "On another branch"})
		at := w.clock()
		message := "Revert \"Fix\"\n\nThis reverts commit " + merge + "."
		want := w.fake.AddCommits(fakeRepo, "main", fakeforge.Commit{Email: "asha@example.com", Message: message, Authored: at.Add(-time.Hour)})
		w.advance(time.Hour)
		want = append(want, w.fake.AddCommits(fakeRepo, "main", numbered(229)...)...)

		got := w.after(t, "main", merge, since)

		byHash := map[string]forge.Commit{}
		for _, c := range got {
			byHash[c.Hash] = c
		}
		for _, hash := range want {
			if _, ok := byHash[hash]; !ok {
				t.Fatalf("of the %d commits after the merge, %s is not in the answer of %d", len(want), hash, len(got))
			}
		}
		if revert := byHash[want[0]]; strings.TrimSpace(revert.Message) != message || !revert.At.Equal(at) || revert.AuthorEmail != "asha@example.com" {
			t.Errorf("the revert is %+v, want its whole message and its commit time %s", revert, at)
		}
		if _, ok := byHash[before]; ok || len(got) > len(want)+1 {
			t.Errorf("the answer has %d commits, want the %d after the merge", len(got), len(want))
		}
	})
}

func TestTheCommitsAfterAMergeOnABranchThatIsNotThereAreAnError(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		merge, _ := w.fake.Ref(fakeRepo, "refs/heads/main")
		if got, err := w.CommitsAfter(context.Background(), w.repository, "gone", merge, w.clock()); err == nil {
			t.Errorf("the branch gone gives %v and no error", got)
		}
	})
}

// A page has at most 100 commits.
func TestMoreThan20PagesOfCommitsAreAnError(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		merge, _ := w.fake.Ref(fakeRepo, "refs/heads/main")
		w.fake.AddCommits(fakeRepo, "main", numbered(2001)...)
		before := w.fake.APICalls()

		got, err := w.CommitsAfter(context.Background(), w.repository, "main", merge, w.clock())

		var fe *forge.Error
		if !errors.As(err, &fe) {
			t.Errorf("2001 commits give %d commits and the error %v, want a forge error", len(got), err)
		}
		if calls := w.fake.APICalls() - before; calls > 21 {
			t.Errorf("the forge got %d requests, want at most 20 pages", calls)
		}
	})
}

func TestAnErrorOfTheForgeIsAnErrorOfEachOutcomeRead(t *testing.T) {
	eachForge(t, func(t *testing.T, w *outcomeForge) {
		w.fake.AddCommits(fakeRepo, "agent/r1", fakeforge.Commit{Message: "Fix"})
		id := w.open(t, "agent/r1", "main")
		w.fake.FailAll(http.StatusServiceUnavailable, "The forge is down")
		_, factsErr := w.PRFacts(context.Background(), w.repository, id)
		_, _, commitsErr := w.PRCommits(context.Background(), w.repository, id)
		_, afterErr := w.CommitsAfter(context.Background(), w.repository, "main", strings.Repeat("a", 40), w.clock())
		for name, err := range map[string]error{"PRFacts": factsErr, "PRCommits": commitsErr, "CommitsAfter": afterErr} {
			var fe *forge.Error
			if !errors.As(err, &fe) || fe.Status != http.StatusServiceUnavailable {
				t.Errorf("%s: %v, want the 503 of the forge", name, err)
			}
		}
	})
}

func TestANextPageOfCommitsOutsideTheAPIIsRefused(t *testing.T) {
	var other atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { other.Add(1) }))
	t.Cleanup(elsewhere.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"state": "DECLINED", "values": [], "next": %q}`, elsewhere.URL+r.URL.Path+"?page=2")
	}))
	t.Cleanup(api.Close)
	b := &forge.Bitbucket{APIURL: api.URL + "/2.0", Token: "the-token"}
	ctx := context.Background()

	_, _, commitsErr := b.PRCommits(ctx, repository, 1)
	_, afterErr := b.CommitsAfter(ctx, repository, "main", strings.Repeat("a", 40), time.Now())
	_, _ = b.PRFacts(ctx, repository, 1)

	if commitsErr == nil || afterErr == nil {
		t.Errorf("a next page on another host: PRCommits %v, CommitsAfter %v; want errors", commitsErr, afterErr)
	}
	if other.Load() != 0 {
		t.Errorf("the other host got %d requests", other.Load())
	}
}
