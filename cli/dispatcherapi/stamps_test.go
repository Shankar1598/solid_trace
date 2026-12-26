package dispatcherapi_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// roundTrip decodes the JSON into a value of v's type, encodes it again,
// and gives the keys and values that came back.
func roundTrip[T any](t *testing.T, in string) map[string]any {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(in), &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestACheckResultCarriesItsHeadCommitAndCleanFlag(t *testing.T) {
	const head = "3f1c0d6a9b8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a"
	got := roundTrip[dispatcherapi.CheckResult](t, `{"command": "go test ./...", "exit_status": 0, "passed": true,
		"started_at": "2026-12-21T15:02:11Z", "duration_ms": 12, "output": "ok", "head_commit": "`+head+`",
		"clean": true}`)
	if got["head_commit"] != head || got["clean"] != true {
		t.Errorf("a stamped check comes back as %v, want head_commit %s and clean true", got, head)
	}

	got = roundTrip[dispatcherapi.CheckResult](t, `{"command": "go test ./...", "exit_status": 1, "passed": false,
		"started_at": "2026-12-21T15:02:11Z", "duration_ms": 12, "output": ""}`)
	for _, key := range []string{"head_commit", "clean"} {
		if _, ok := got[key]; ok {
			t.Errorf("a check with no stamp comes back with %s: %v", key, got)
		}
	}
}

func TestAPRTextCarriesTheHeadCommit(t *testing.T) {
	const head = "3f1c0d6a9b8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a"
	got := roundTrip[dispatcherapi.PRText](t, `{"title": "Fix the cart", "head_commit": "`+head+`"}`)
	if want := map[string]any{"title": "Fix the cart", "head_commit": head}; !reflect.DeepEqual(got, want) {
		t.Errorf("a pr call comes back as %v, want %v", got, want)
	}
	got = roundTrip[dispatcherapi.PRText](t, `{"title": "Fix the cart"}`)
	if _, ok := got["head_commit"]; ok {
		t.Errorf("a pr call with no head commit comes back with head_commit: %v", got)
	}
}

func TestAPRTextCarriesTheReviewFacts(t *testing.T) {
	const facts = `{"head_commit": "", "runs": 2, "undecided": [{"id": "1.F1", "title": "No cap"}]}`
	var want any
	if err := json.Unmarshal([]byte(facts), &want); err != nil {
		t.Fatal(err)
	}
	got := roundTrip[dispatcherapi.PRText](t, `{"title": "Fix the cart", "review": `+facts+`}`)
	if !reflect.DeepEqual(got["review"], want) {
		t.Errorf("a pr call comes back as %v, want the review %v", got, want)
	}
	got = roundTrip[dispatcherapi.PRText](t, `{"title": "Fix the cart"}`)
	if _, ok := got["review"]; ok {
		t.Errorf("a pr call with no review comes back with review: %v", got)
	}
}
