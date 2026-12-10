package dispatcher

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
	"github.com/solidtrace/factory/internal/fakeforge"
)

func reviewer(name string) forge.Account {
	return forge.Account{ID: "557058:" + name, UUID: "{" + name + "}", Name: name, Kind: forge.AccountPerson}
}

// A review larger than a message: the message keeps the limit, and the
// comments that do not fit are not in it (the next trigger gives them).
func TestAMessageOfALargeReviewKeepsTheLimitAndSaysWhatDidNotFit(t *testing.T) {
	// 30 KiB each: the trigger and one comment fit in 64 KiB.
	big := strings.Repeat("x", 30<<10)
	comments := []forge.Comment{{ID: 1, Author: reviewer("Asha"), Text: "/agent " + big}}
	for id := 2; id <= 6; id++ {
		comments = append(comments, forge.Comment{ID: id, Author: reviewer("Ravi"), Text: big, File: "a.go", Line: id})
	}
	r := readReview(comments, "/agent")
	text, in := r.message(r.triggers[0], r.others)
	if len(text) > dispatcherapi.MaxMessage {
		t.Fatalf("the message has %d bytes, more than %d", len(text), dispatcherapi.MaxMessage)
	}
	var ids []int
	for _, c := range in {
		ids = append(ids, c.ID)
	}
	if len(ids) != 1 || ids[0] != 2 {
		t.Fatalf("the comments in the message: %v; want comment 2 only", ids)
	}
	if !strings.Contains(text, "4 more comments did not fit") {
		t.Errorf("the message does not say that 4 comments did not fit:\n%.300s", text[len(text)-300:])
	}
}

// A reply in a thread whose first comment is resolved is resolved; a
// reply whose parent is not in the list keeps its own thread.
func TestTheThreadOfAReplyIsItsFirstComment(t *testing.T) {
	comments := []forge.Comment{
		{ID: 1, Author: reviewer("Ravi"), Text: "Rename", File: "a.go", Line: 3, Resolved: true},
		{ID: 2, Author: reviewer("Asha"), Text: "Agreed", Parent: 1},
		{ID: 3, Author: reviewer("Asha"), Text: "More", Parent: 2},
		{ID: 5, Author: reviewer("Asha"), Text: "Orphan", Parent: 4},
		{ID: 6, Author: reviewer("Asha"), Text: "/agent go"},
	}
	r := readReview(comments, "/agent")
	if r.thread[3] != 1 || r.thread[5] != 5 {
		t.Errorf("threads: %v; want 3 in thread 1, and 5 in its own", r.thread)
	}
	if len(r.others) != 1 || r.others[0].ID != 5 || len(r.triggers) != 1 || r.triggers[0].ID != 6 {
		t.Errorf("others %+v, triggers %+v; want only 5 and the trigger 6", r.others, r.triggers)
	}
}

// With an API token connection, the factory's answer on the PR of a
// Closed Run is by a person. The Run reads the answer when the factory
// posts it, so the answer is never in a later message of the Run.
func TestTheAnswerCommentOfAClosedRunIsNeverInAMessageOfTheRun(t *testing.T) {
	d, f := forgeWorld(t, "")
	at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	d.log, d.now = slog.New(slog.DiscardHandler), func() time.Time { return at }
	f.AddAPIToken("dana@example.com", "ATATT-dana-token", "Dana")
	if _, err := d.store.saveConnection("7", "bitbucket", connection{kind: "bitbucket", token: "ATATT-dana-token",
		email: "dana@example.com"}, person{id: "1", email: "dana@example.com"}, at); err != nil {
		t.Fatal(err)
	}
	fg, err := d.projectForge("7", "bitbucket")
	if err != nil {
		t.Fatal(err)
	}
	const repository = "bitbucket.org/example/shop"
	f.Push("example/shop", "agent/r1", map[string]string{"fix.txt": "x\n"}, "Fix")
	pr, err := fg.OpenPR(context.Background(), repository, forge.NewPR{Source: "agent/r1", Title: "Fix"})
	if err != nil {
		t.Fatal(err)
	}
	insertStartedRun(t, d.store, "r1", dispatcherapi.RunTask, at)
	comments := func() []forge.Comment {
		t.Helper()
		got, err := fg.PRComments(context.Background(), repository, pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	f.PersonComments("example/shop", pr.ID, fakeforge.Comment{Author: "Dana", Body: "/agent one more fix"})
	trigger := comments()[0]
	if err := d.store.skipPRComments("r1", []forge.Comment{trigger}, at); err != nil {
		t.Fatal(err)
	}
	if err := d.answerClosed(context.Background(), fg, repository, pr.ID, "r1",
		acceptedComments{trigger: trigger}, nil); err != nil {
		t.Fatal(err)
	}
	all := comments()
	if len(all) != 2 || all[1].Author.Name != "Dana" || !all[1].Author.Person() || all[1].Parent != trigger.ID {
		t.Fatalf("the comments: %+v; want Dana's trigger and the answer by Dana as a reply", all)
	}

	f.PersonComments("example/shop", pr.ID, fakeforge.Comment{Author: "Dana", Body: "/agent go on"})
	got, err := d.store.acceptPRComments(closingRun{id: "r1", organizationID: "7"}, readReview(comments(), "/agent"),
		map[string]any{}, at)
	if err != nil || got.refused != nil {
		t.Fatalf("the later message: %+v %v, want it accepted", got, err)
	}
	var text string
	if err := d.store.db.QueryRow(`SELECT text FROM messages WHERE run_id = 'r1'`).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "/agent go on") || strings.Contains(text, "is closed") || got.sent != 0 {
		t.Errorf("the later message has %d other comments:\n%s\nwant no answer comment in it", got.sent, text)
	}
}
