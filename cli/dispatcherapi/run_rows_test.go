package dispatcherapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

type rowsTokens struct{}

func (rowsTokens) Token(context.Context) (string, error)             { return "stk_ana", nil }
func (rowsTokens) Refreshed(context.Context, string) (string, error) { return "stk_ana", nil }

// rowsDispatcher answers GET /runs with body, and keeps the queries.
func rowsDispatcher(t *testing.T, body []byte) (*dispatcherapi.Client, *[]url.Values) {
	t.Helper()
	queries := &[]url.Values{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/runs" {
			t.Errorf("the client sent %s %s, want GET /api/v1/runs", r.Method, r.URL.Path)
		}
		*queries = append(*queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return &dispatcherapi.Client{URL: srv.URL, HTTP: srv.Client(), Tokens: rowsTokens{}, Version: "dev"}, queries
}

// The Rails tests and the e2e fake Dispatcher answer with the same file, so
// they cannot have a field that the Dispatcher does not give.
func TestListRowsReadsEachFieldOfTheSharedRunRows(t *testing.T) {
	fixture, err := os.ReadFile("testdata/run-rows.json")
	if err != nil {
		t.Fatal(err)
	}
	client, _ := rowsDispatcher(t, fixture)

	got, err := client.ListRows(context.Background(), dispatcherapi.RunFilter{Limit: 100})

	if err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotJSON, want any
	if err := json.Unmarshal(again, &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(fixture, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, want) {
		t.Errorf("the rows that ListRows read are\n%s\nwant the rows of testdata/run-rows.json\n%s", again, fixture)
	}
}

func TestListRowsSendsEachFieldOfTheFilter(t *testing.T) {
	client, queries := rowsDispatcher(t, []byte(`{"runs": [], "more": true}`))
	from := time.Date(2026, 11, 22, 14, 0, 0, 0, time.FixedZone("", 2*3600))
	to := time.Date(2026, 12, 22, 12, 0, 0, 500_000_000, time.UTC)

	got, err := client.ListRows(context.Background(), dispatcherapi.RunFilter{From: from, To: to, Project: "shop",
		State: dispatcherapi.StateDone, Active: true, Limit: 25})

	if err != nil {
		t.Fatal(err)
	}
	if !got.More {
		t.Error("ListRows says that there are no more Runs, want more")
	}
	if len(*queries) != 1 {
		t.Fatalf("ListRows sent %d requests, want 1", len(*queries))
	}
	query := (*queries)[0]
	for name, want := range map[string]string{"project": "shop", "state": "done", "active": "1", "limit": "25"} {
		if query.Get(name) != want {
			t.Errorf("%s is %q, want %q", name, query.Get(name), want)
		}
	}
	for name, want := range map[string]time.Time{"from": from, "to": to} {
		if at, err := time.Parse(time.RFC3339, query.Get(name)); err != nil || !at.Equal(want) {
			t.Errorf("%s is %q, want the time %s", name, query.Get(name), want)
		}
	}
}

func TestListRowsWithNoFilterAsksForTheRowsAndSendsNoEmptyValue(t *testing.T) {
	client, queries := rowsDispatcher(t, []byte(`{"runs": [], "more": false}`))

	if _, err := client.ListRows(context.Background(), dispatcherapi.RunFilter{}); err != nil {
		t.Fatal(err)
	}

	if len(*queries) != 1 {
		t.Fatalf("ListRows sent %d requests, want 1", len(*queries))
	}
	query := (*queries)[0]
	if query.Get("limit") == "" {
		t.Errorf("the query is %v: with no parameter the Dispatcher gives full Runs and not the rows, want a limit", query)
	}
	for _, name := range []string{"from", "to", "project", "state", "active"} {
		if query.Has(name) {
			t.Errorf("the query has %s=%q, want no %s", name, query.Get(name), name)
		}
	}
}
