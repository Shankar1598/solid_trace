package wrapper

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	prReviewFacts = `{"head_commit":"0123456789abcdef0123456789abcdef01234567","runs":2,"undecided":[{"id":"1.F1","title":"No cap"}]}`
	prReviewBody  = `{"title":"Fix the cart","description":"Fixed","review":` + prReviewFacts + `}`
)

// prCalls are the pr calls that the Dispatcher got, with each key of them.
func prCalls(t *testing.T, d *scriptedDispatcher) []map[string]any {
	t.Helper()
	var calls []map[string]any
	for _, b := range d.got("pr") {
		var call map[string]any
		if err := json.Unmarshal(b, &call); err != nil {
			t.Fatalf("the pr call %s: %v", b, err)
		}
		calls = append(calls, call)
	}
	return calls
}

func TestAPRCallWithReviewFactsGoesAgainWithLessOnlyAfterA400(t *testing.T) {
	const noField = "the body must be a JSON object with title and description"
	refuse := func(status int, message string, fields ...string) func(body []byte) (int, any) {
		return func(body []byte) (int, any) {
			for _, f := range fields {
				if bytes.Contains(body, []byte(`"`+f+`"`)) {
					return status, dispatcherapi.Problem{Error: message}
				}
			}
			return http.StatusOK, openedPR
		}
	}
	for _, c := range []struct {
		name        string
		answer      func(body []byte) (int, any)
		wantCalls   int // of the three: with review and head_commit, with head_commit, with none
		wantStatus  int
		wantMessage string
	}{
		{name: "a Dispatcher that knows the two fields", answer: refuse(0, ""), wantCalls: 1, wantStatus: http.StatusOK},
		{name: "an older Dispatcher that knows head_commit", answer: refuse(http.StatusBadRequest, noField, "review"),
			wantCalls: 2, wantStatus: http.StatusOK},
		{name: "an older Dispatcher that knows neither", answer: refuse(http.StatusBadRequest, noField, "review", "head_commit"),
			wantCalls: 3, wantStatus: http.StatusOK},
		{name: "a 400 for the title", answer: refuse(http.StatusBadRequest, "a PR's title is one line", "title"),
			wantCalls: 3, wantStatus: http.StatusBadRequest, wantMessage: "a PR's title is one line"},
		{name: "a 409", answer: refuse(http.StatusConflict, "the PR is open", "title"),
			wantCalls: 1, wantStatus: http.StatusConflict, wantMessage: "the PR is open"},
		{name: "a 400 for review, then a 502", answer: func(body []byte) (int, any) {
			if bytes.Contains(body, []byte(`"review"`)) {
				return http.StatusBadRequest, dispatcherapi.Problem{Error: noField}
			}
			return http.StatusBadGateway, dispatcherapi.Problem{Error: "the forge is down"}
		}, wantCalls: 2, wantStatus: http.StatusBadGateway, wantMessage: "the forge is down"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, d := executionWithScript(t, &fakeBoundary{emptyAfter: 1}, func(_ string, body []byte) (int, any) {
				return c.answer(body)
			})
			tip := prCheckout(t, e)
			post := onSocket(t, e)
			var facts any
			if err := json.Unmarshal([]byte(prReviewFacts), &facts); err != nil {
				t.Fatal(err)
			}
			ladder := []map[string]any{
				{"title": "Fix the cart", "description": "Fixed", "head_commit": tip, "review": facts},
				{"title": "Fix the cart", "description": "Fixed", "head_commit": tip},
				{"title": "Fix the cart", "description": "Fixed"},
			}

			status, body := post("/pr", prReviewBody)

			if got := prCalls(t, d); !reflect.DeepEqual(got, ladder[:c.wantCalls]) {
				t.Errorf("the Dispatcher got the pr calls\n%v\nwant\n%v", got, ladder[:c.wantCalls])
			}
			if status != c.wantStatus || problemOf(body) != c.wantMessage {
				t.Errorf("the agent got %d %s, want %d with the message %q", status, body, c.wantStatus, c.wantMessage)
			}
		})
	}
}
