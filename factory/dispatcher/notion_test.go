package dispatcher_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/factorytest"
	"github.com/solidtrace/factory/internal/fakenotion"
)

var (
	rosaN    = fakenotion.User{ID: "u0000000-0000-4000-8000-00000000r05a", Name: "Rosa"}
	statuses = []string{"Backlog", "Ready for agent", "Agent working", "In review", "Waiting on you"}
)

func notionEnv(t *testing.T, webhookSecret string) (*factorytest.Env, string, string) {
	t.Helper()
	env := factorytest.New(t)
	db := fakenotion.NewID()
	env.Notion.Database(db, statuses, "Project")
	env.Notion.AddUser(rosaN)
	path := env.NotionConnection("notion", webhookSecret, db)
	env.Project("shop")
	mustSaveRoutes(t, env, "shop", route("notion", "shop"))
	settle()
	return env, db, path
}

func TestANotionPageSetToTheReadyStatusStartsARunThroughTheWebhook(t *testing.T) {
	env, db, path := notionEnv(t, secret)
	page := fakenotion.NewID()
	env.Notion.Put(db, fakenotion.Page{ID: page, Title: "Fix the cart total", Status: "Backlog",
		Select: map[string]string{"Project": "shop"}, Blocks: []fakenotion.Block{
			{Type: "paragraph", Text: "The total skips the discount."},
			{Type: "bulleted_list_item", Text: "Check the coupon code", Children: []fakenotion.Block{
				{Type: "paragraph", Text: "and the gift card"}}},
		}}, rosaN)
	if a := env.NotionWebhook(path, secret, fakenotion.PageEvent(fakenotion.NewID(), "page.created", page)); a.Status != http.StatusOK {
		t.Fatalf("the webhook: %d %s", a.Status, a.Body)
	}
	settle()
	if list := runs(t, env); len(list) != 0 {
		t.Fatalf("a page in Backlog started %d Runs", len(list))
	}

	env.Notion.SetStatus(page, "Ready for agent", rosaN)
	if a := env.NotionWebhook(path, secret, fakenotion.PageEvent(fakenotion.NewID(), "page.properties_updated", page)); a.Status != http.StatusOK {
		t.Fatalf("the webhook: %d %s", a.Status, a.Body)
	}
	run := waitForRuns(t, env, 1)[0]
	if run.Project != "shop" || run.Link != fakenotion.PageURL(page) {
		t.Errorf("the Run is in %s with the link %q, want shop and the page's URL", run.Project, run.Link)
	}
	want := "Fix the cart total\n\nThe total skips the discount.\n- Check the coupon code\n  and the gift card"
	if run.Prompt != want {
		t.Errorf("the Run's prompt is %q, want %q", run.Prompt, want)
	}
	if want := (dispatcherapi.Person{Kind: dispatcherapi.ActorTracker, ID: rosaN.ID, Name: "Rosa"}); run.StartedBy != want {
		t.Errorf("the Run was started by %+v, want %+v", run.StartedBy, want)
	}
	if !strings.Contains(env.Logs(), "a ready ticket started a Run") {
		t.Errorf("no log of the start:\n%s", env.Logs())
	}
}

func readyPage(env *factorytest.Env, db, title string) string {
	page := fakenotion.NewID()
	env.Notion.Put(db, fakenotion.Page{ID: page, Title: title, Status: "Ready for agent",
		Select: map[string]string{"Project": "shop"}}, rosaN)
	return page
}

func TestWithNoWebhookTheDispatcherPollsNotionEvery30Seconds(t *testing.T) {
	env, db, _ := notionEnv(t, "")
	page := readyPage(env, db, "Fix the cart total")

	env.Clock.Advance(dispatcher.NotionPoll - time.Second)
	settle()
	if list := runs(t, env); len(list) != 0 {
		t.Fatalf("%d Runs before the poll", len(list))
	}
	env.Clock.Advance(time.Second)
	run := waitForRuns(t, env, 1)[0]
	if run.Link != fakenotion.PageURL(page) {
		t.Errorf("the Run's link is %q, want the page's URL", run.Link)
	}
	if n := warnings(env, "no webhook announced"); n != 0 {
		t.Errorf("the poll of a connection with no webhook secret wrote %d warnings", n)
	}
}

func TestAfterTheFirstVerifiedWebhookTheBackstopIsEvery5Minutes(t *testing.T) {
	env, db, path := notionEnv(t, secret)
	other := fakenotion.NewID()
	env.Notion.Put(db, fakenotion.Page{ID: other, Title: "Other", Status: "Backlog"}, rosaN)
	if a := env.NotionWebhook(path, secret, fakenotion.PageEvent(fakenotion.NewID(), "page.created", other)); a.Status != http.StatusOK {
		t.Fatalf("the webhook: %d %s", a.Status, a.Body)
	}
	env.Clock.Advance(dispatcher.NotionPoll)
	settle()

	readyPage(env, db, "Fix the cart total")
	env.Clock.Advance(dispatcher.NotionPoll + time.Second)
	settle()
	if list := runs(t, env); len(list) != 0 {
		t.Fatalf("a poll 30 s after a verified webhook started %d Runs, want none until 5 minutes", len(list))
	}
	env.Clock.Advance(dispatcher.NotionBackstop - dispatcher.NotionPoll - 2*time.Second)
	settle()
	if list := runs(t, env); len(list) != 0 {
		t.Fatalf("%d Runs before the 5-minute backstop", len(list))
	}
	env.Clock.Advance(2 * time.Second)
	waitForRuns(t, env, 1)
	env.WaitForWarning("no webhook announced")
}

func notionCalls(env *factorytest.Env, prefix string) int {
	n := 0
	for _, call := range env.Notion.Calls() {
		if strings.HasPrefix(call, prefix) {
			n++
		}
	}
	return n
}

func waitForNotionCalls(t *testing.T, env *factorytest.Env, prefix string, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for notionCalls(env, prefix) < n {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls %s after 10 s, want %d", notionCalls(env, prefix), prefix, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTheDispatcherReadsANotionPagesContentOnlyForTheRunThatItStarts(t *testing.T) {
	env, db, path := notionEnv(t, secret)
	later := fakenotion.NewID()
	env.Notion.Put(db, fakenotion.Page{ID: later, Title: "Some day", Status: "Backlog",
		Select: map[string]string{"Project": "shop"}, Blocks: []fakenotion.Block{{Type: "paragraph", Text: "Not now"}}}, rosaN)
	env.NotionWebhook(path, secret, fakenotion.PageEvent(fakenotion.NewID(), "page.content_updated", later))
	waitForNotionCalls(t, env, "GET /v1/pages/"+later, 1)
	settle()
	if n := notionCalls(env, "GET /v1/blocks/") + notionCalls(env, "GET /v1/users/"); n != 0 {
		t.Errorf("a webhook for a page in Backlog read %d lists of blocks or users, want none", n)
	}

	page := readyPage(env, db, "Fix the cart total")
	query := "POST /v1/databases/" + db + "/query"
	polls := notionCalls(env, query)
	env.Clock.Advance(dispatcher.NotionPoll)
	waitForRuns(t, env, 1)
	if n := notionCalls(env, "GET /v1/blocks/"+page); n != 1 {
		t.Errorf("the start of the Run read the page's content %d times, want 1", n)
	}
	blocks := notionCalls(env, "GET /v1/blocks/")
	polls = notionCalls(env, query)
	env.Clock.Advance(dispatcher.NotionBackstop)
	waitForNotionCalls(t, env, query, polls+1)
	settle()
	if n := notionCalls(env, "GET /v1/blocks/"); n != blocks {
		t.Errorf("a poll read %d lists of blocks of a page whose edit has a Run, want none", n-blocks)
	}
}

func TestANotionPageWhoseContentNotionDoesNotGiveDoesNotStopTheOtherReadyPages(t *testing.T) {
	env, db, _ := notionEnv(t, "")
	first := readyPage(env, db, "Fix the cart total")
	second := readyPage(env, db, "Fix the coupon")
	env.Notion.FailNext("GET /v1/blocks/"+second, http.StatusInternalServerError, 1)
	env.Clock.Advance(dispatcher.NotionPoll)
	if run := waitForRuns(t, env, 1)[0]; run.Link != fakenotion.PageURL(first) {
		t.Errorf("the Run's link is %q, want the page whose content Notion gave", run.Link)
	}
	env.Clock.Advance(dispatcher.NotionPoll)
	waitForRuns(t, env, 2)
}
