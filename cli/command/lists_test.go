package command_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// listCLI runs `solidtrace <noun> list` against a Dispatcher that answers
// the GET of path with the JSON of answer.
func listCLI(t *testing.T, noun, path string, answer any) (int, string, string) {
	t.Helper()
	return dispatcherCLI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet || r.URL.Path != dispatcherapi.Path+path {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(dispatcherapi.Problem{Error: "no " + r.URL.Path})
			return
		}
		json.NewEncoder(w).Encode(answer)
	}, noun, "list")
}

var ann = dispatcherapi.Person{ID: "u1", Name: "Ann"}

func TestTheListsAreTOONTablesWithTheirHelpLines(t *testing.T) {
	for _, c := range []struct {
		noun, path string
		answer     any
		want       string
	}{
		{"projects", "/projects", dispatcherapi.ProjectList{Projects: []dispatcherapi.FactorySettings{
			{Project: "shop", Repository: "bitbucket.org/acme/shop"},
			{Project: "old", Repository: "bitbucket.org/acme/old", Folder: "apps/web", BaseBranch: "release",
				Connection: "forge", Orphaned: true},
		}}, "projects[2]{project,repository,folder,base_branch,connection}:\n" +
			"  shop,bitbucket.org/acme/shop,/,default,none\n" +
			"  old (orphaned),bitbucket.org/acme/old,apps/web,release,forge\n" +
			"help[2]:\n" +
			"  Run `solidtrace projects get <project>` to show the Factory settings of one Project\n" +
			"  Run `solidtrace start --project <project> <prompt>` to start a Run\n"},
		{"connections", "/connections", dispatcherapi.Connections{Connections: []dispatcherapi.Connection{
			{Name: "forge", Kind: "bitbucket", UpdatedAt: created, UpdatedBy: ann},
			{Name: "linear", Kind: "linear", UpdatedAt: created, UpdatedBy: ann, WebhookURL: "https://d.example.com/w/linear"},
			{Name: "jira", Kind: "jira", UpdatedAt: created, UpdatedBy: ann, WebhookURL: "https://d.example.com/w/jira",
				WebhookSecret: true, LastWebhookAt: &created},
		}}, "connections[3]{name,kind,saved,by,last_webhook,webhook_url}:\n" +
			"  forge,bitbucket,\"2026-12-04 09:30 UTC\",Ann,none,none\n" +
			"  linear,linear,\"2026-12-04 09:30 UTC\",Ann,never,\"https://d.example.com/w/linear (no secret)\"\n" +
			"  jira,jira,\"2026-12-04 09:30 UTC\",Ann,\"2026-12-04 09:30 UTC\",\"https://d.example.com/w/jira\"\n"},
		{"senders", "/senders", dispatcherapi.Senders{Senders: []dispatcherapi.Sender{
			{ID: "sd1", Name: "CI", Projects: []string{"shop", "cart"}, WebhookURL: "https://d.example.com/w/sd1",
				CreatedAt: created, CreatedBy: ann, LastDeliveryAt: &created},
			{ID: "sd2", Name: "Deploy bot", CreatedAt: created, CreatedBy: ann},
		}}, "senders[2]{id,name,projects,made,by,last_delivery,webhook_url}:\n" +
			"  sd1,CI,shop cart,\"2026-12-04 09:30 UTC\",Ann,\"2026-12-04 09:30 UTC\",\"https://d.example.com/w/sd1\"\n" +
			"  sd2,Deploy bot,each,\"2026-12-04 09:30 UTC\",Ann,never,none\n"},
		{"schedules", "/schedules", dispatcherapi.Schedules{Schedules: []dispatcherapi.Schedule{
			{ID: "s1", Project: "shop", Name: "Nightly build", Cron: "0 2 * * *", TimeZone: "UTC", NextAt: &created,
				LastRun: &dispatcherapi.ScheduleRun{ID: "r7", State: dispatcherapi.StateDone, FiredAt: created}},
			{ID: "s2", Project: "cart", Name: "Weekly check", Cron: "0 9 * * 1", TimeZone: "Europe/Berlin", Paused: true},
		}}, "schedules[2]{id,project,name,cron,next,last_run}:\n" +
			"  s1,shop,Nightly build,0 2 * * * (UTC),\"2026-12-04 09:30 UTC\",r7 (done)\n" +
			"  s2,cart,Weekly check,0 9 * * 1 (Europe/Berlin),paused,none\n" +
			"help[1]:\n  Run `solidtrace schedules get <id>` to show one schedule, with its prompt\n"},
	} {
		code, out, stderr := listCLI(t, c.noun, c.path, c.answer)
		if code != 0 || out != c.want || stderr != "" {
			t.Errorf("%s list: exit %d\nstdout:\n%s\nwant:\n%s\nstderr: %s", c.noun, code, out, c.want, stderr)
		}
	}
}

func TestAnEmptyListSaysSo(t *testing.T) {
	for _, c := range []struct {
		noun, path string
		answer     any
		want       string
	}{
		{"projects", "/projects", dispatcherapi.ProjectList{}, "No Project has Factory settings.\n"},
		{"connections", "/connections", dispatcherapi.Connections{}, "No connections.\n"},
		{"senders", "/senders", dispatcherapi.Senders{}, "No senders.\n"},
		{"schedules", "/schedules", dispatcherapi.Schedules{}, "No schedules.\n"},
	} {
		code, out, stderr := listCLI(t, c.noun, c.path, c.answer)
		if code != 0 || out != c.want || stderr != "" {
			t.Errorf("%s list: exit %d\nstdout: %q, want %q\nstderr: %s", c.noun, code, out, c.want, stderr)
		}
	}
}
