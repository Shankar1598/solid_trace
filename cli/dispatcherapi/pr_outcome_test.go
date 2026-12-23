package dispatcherapi_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Rails tests answer with the same outcome rows.
func TestAnOutcomeRowKeepsEachValueOfTheSharedRows(t *testing.T) {
	file, err := os.ReadFile("testdata/pr-outcomes.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures map[string]json.RawMessage
	if err := json.Unmarshal(file, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"watching", "reverted", "declined", "unknown"} {
		fixture, ok := fixtures[name]
		if !ok {
			t.Fatalf("testdata/pr-outcomes.json has no outcome row %s", name)
		}
		var detail dispatcherapi.RunDetail
		if err := json.Unmarshal([]byte(`{"outcome": `+string(fixture)+`}`), &detail); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		again, err := json.Marshal(detail.Outcome)
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		if err := json.Unmarshal(again, &got); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(fixture, &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the outcome row is\n%s\nwant the row of testdata/pr-outcomes.json\n%s", name, again, fixture)
		}
	}
}

func TestAKnownCountIsANumberOrTheWordUnknown(t *testing.T) {
	for _, c := range []struct {
		count dispatcherapi.KnownCount
		json  string
	}{
		{dispatcherapi.KnownCount{}, `"unknown"`},
		{dispatcherapi.KnownCount{Known: true}, `0`},
		{dispatcherapi.KnownCount{Known: true, N: 86400}, `86400`},
	} {
		if got, err := json.Marshal(c.count); err != nil || string(got) != c.json {
			t.Errorf("%+v is %s in JSON (%v), want %s", c.count, got, err, c.json)
		}
		got := dispatcherapi.KnownCount{Known: true, N: 7}
		if err := json.Unmarshal([]byte(c.json), &got); err != nil || got != c.count {
			t.Errorf("the JSON %s is %+v (%v), want %+v", c.json, got, err, c.count)
		}
	}
	for _, bad := range []string{`"12"`, `"none"`, `1.5`, `{"Known": true, "N": 3}`} {
		var got dispatcherapi.KnownCount
		if err := json.Unmarshal([]byte(bad), &got); err == nil {
			t.Errorf("the JSON %s is %+v, want an error", bad, got)
		}
	}
}
