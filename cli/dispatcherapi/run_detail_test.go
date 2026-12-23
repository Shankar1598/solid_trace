package dispatcherapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// detailDispatcher answers each read with body, and keeps the paths with
// their queries.
func detailDispatcher(t *testing.T, body []byte) (*dispatcherapi.Client, *[]string) {
	t.Helper()
	asked := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return &dispatcherapi.Client{URL: srv.URL, HTTP: srv.Client(), Tokens: rowsTokens{}, Version: "dev"}, asked
}

// The Rails tests answer with the same Runs, so they cannot have a field
// that the Dispatcher does not give.
func TestGetDetailReadsEachFieldOfTheSharedRuns(t *testing.T) {
	file, err := os.ReadFile("testdata/run-details.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]json.RawMessage
	if err := json.Unmarshal(file, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"task", "environment", "from_before"} {
		fixture, ok := fixtures[name]
		if !ok {
			t.Fatalf("testdata/run-details.json has no Run %s", name)
		}
		client, _ := detailDispatcher(t, fixture)

		got, err := client.GetDetail(context.Background(), "r-1")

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
			t.Errorf("%s: the Run that GetDetail read is\n%s\nwant the Run of testdata/run-details.json\n%s", name, again, fixture)
		}
	}
}

func TestOnlyGetDetailAsksForTheDetail(t *testing.T) {
	client, asked := detailDispatcher(t, []byte(`{"id": "r 1"}`))

	if _, err := client.GetDetail(context.Background(), "r 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Get(context.Background(), "r 1"); err != nil {
		t.Fatal(err)
	}

	if want := []string{"GET /api/v1/runs/r%201?detail=1", "GET /api/v1/runs/r%201"}; !reflect.DeepEqual(*asked, want) {
		t.Errorf("the client sent %q, want %q", *asked, want)
	}
}

func TestGetDetailGivesTheErrorOfTheDispatcher(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error": "no Run r-1 in this Organization"}`))
	}))
	t.Cleanup(srv.Close)
	client := &dispatcherapi.Client{URL: srv.URL, HTTP: srv.Client(), Tokens: rowsTokens{}, Version: "dev"}

	if got, err := client.GetDetail(context.Background(), "r-1"); err == nil {
		t.Errorf("GetDetail gives the Run %+v and no error, want the error of the Dispatcher", got)
	}
}
