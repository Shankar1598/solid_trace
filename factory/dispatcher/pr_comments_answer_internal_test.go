package dispatcher

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/forge"
	"github.com/solidtrace/factory/internal/fakeforge"
)

// The answer of a Closed Run never goes to the Run, also when Bitbucket
// makes the answer but its reply to the post is lost (the step fails, and
// the next try posts a second answer), and also when the answer's author
// is a person (an API token). A Run refused as closed takes messages again
// when its dispatched Execution starts after the merge.
func TestTheAnswerOfAClosedRunNeverGoesToTheRun(t *testing.T) {
	for _, apiToken := range []bool{true, false} {
		name := "access token"
		if apiToken {
			name = "API token"
		}
		t.Run(name, func(t *testing.T) {
			d, f := forgeWorld(t, "")
			target, _ := url.Parse(f.APIURL())
			var lose atomic.Bool
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if lose.Load() && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments") {
					// Bitbucket makes the comment, then the answer is lost.
					rec := httptest.NewRecorder()
					httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host}).ServeHTTP(rec, r)
					io.Copy(io.Discard, rec.Result().Body)
					w.WriteHeader(http.StatusGatewayTimeout)
					w.Write([]byte(`{"type":"error","error":{"message":"gateway timeout"}}`))
					return
				}
				httputil.NewSingleHostReverseProxy(&url.URL{Scheme: target.Scheme, Host: target.Host}).ServeHTTP(w, r)
			}))
			t.Cleanup(proxy.Close)
			d.config.BitbucketAPIURL = proxy.URL + "/2.0"

			at := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
			d.log, d.now = slog.New(slog.DiscardHandler), func() time.Time { return at }
			dana := person{id: "1", email: "dana@example.com"}
			c := connection{kind: "bitbucket", token: f.Token}
			if apiToken {
				f.AddAPIToken("dana@example.com", "ATATT-dana-token", "Dana")
				c = connection{kind: "bitbucket", token: "ATATT-dana-token", email: "dana@example.com"}
			}
			if _, err := d.store.saveConnection("7", "bitbucket", c, dana, at); err != nil {
				t.Fatal(err)
			}
			var connID string
			if err := d.store.db.QueryRow(`SELECT id FROM connections WHERE organization_id = '7' AND name = 'bitbucket'`).Scan(&connID); err != nil {
				t.Fatal(err)
			}
			if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
				Repository: "bitbucket.org/example/shop", Connection: "bitbucket"}, connID, nil, dana, at); err != nil {
				t.Fatal(err)
			}
			fg, err := d.connectedForge("7", "bitbucket.org/example/shop", "bitbucket")
			if err != nil {
				t.Fatal(err)
			}
			f.Push("example/shop", "agent/r1", map[string]string{"fix.txt": "x\n"}, "Fix")
			pr, err := fg.OpenPR(context.Background(), "bitbucket.org/example/shop", forge.NewPR{Source: "agent/r1", Title: "Fix"})
			if err != nil {
				t.Fatal(err)
			}
			insertStartedRun(t, d.store, "r1", dispatcherapi.RunTask, at)
			// The Run's next Execution is dispatched (it waits for a VM)
			// when the PR is merged: the Run is not closed yet, and takes
			// no message, so a trigger comment gets the answer.
			if _, err := d.store.db.Exec(`UPDATE runs SET pr_id = ?, pr_outcome = 'merged' WHERE id = 'r1'`, pr.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := d.store.db.Exec(`INSERT INTO executions (id, run_id, state, dispatched_at) VALUES ('e1', 'r1', ?, ?)`,
				dispatcherapi.ExecutionDispatched, at.UnixMicro()); err != nil {
				t.Fatal(err)
			}
			k := bitbucketWebhooks{d}
			source := WebhookSource{ID: connID, Name: "bitbucket", Kind: "bitbucket", organizationID: "7"}
			entity := "example/shop#" + strconv.Itoa(pr.ID)

			f.PersonComments("example/shop", pr.ID, fakeforge.Comment{Author: "Ravi", Body: "/agent one more fix"})
			lose.Store(true)
			if _, err := k.prComments(context.Background(), source, entity); err == nil {
				t.Fatal("the step with a lost reply did not fail")
			}
			lose.Store(false)
			if _, err := k.prComments(context.Background(), source, entity); err != nil {
				t.Fatal(err)
			}
			if n := len(f.Comments("example/shop", pr.ID)); n != 3 {
				t.Fatalf("the PR has %d comments, want the trigger and two answers", n)
			}

			// The Execution starts: the running Execution takes messages.
			if _, err := d.store.db.Exec(`UPDATE executions SET state = ?, started_at = ? WHERE id = 'e1'`,
				dispatcherapi.ExecutionRunning, at.UnixMicro()); err != nil {
				t.Fatal(err)
			}
			if _, err := d.store.db.Exec(`UPDATE runs SET state = ? WHERE id = 'r1'`, dispatcherapi.StateRunning); err != nil {
				t.Fatal(err)
			}
			f.PersonComments("example/shop", pr.ID, fakeforge.Comment{Author: "Asha", Body: "/agent also fix the docs"})
			if _, err := k.prComments(context.Background(), source, entity); err != nil {
				t.Fatal(err)
			}
			var text string
			if err := d.store.db.QueryRow(`SELECT text FROM messages WHERE run_id = 'r1'`).Scan(&text); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(text, "is closed") || !strings.Contains(text, "also fix the docs") {
				t.Errorf("the message to the Run:\n%s\nwant the trigger and no answer comment of the factory", text)
			}
		})
	}
}
