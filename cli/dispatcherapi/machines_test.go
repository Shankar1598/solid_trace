package dispatcherapi_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Rails tests and the e2e fake Dispatcher answer with the same file, so
// they cannot have a field that the Dispatcher does not give.
func TestMachinesHasEachFieldOfTheSharedMachines(t *testing.T) {
	fixture, err := os.ReadFile("testdata/machines.json")
	if err != nil {
		t.Fatal(err)
	}
	var machines dispatcherapi.Machines
	if err := json.Unmarshal(fixture, &machines); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(machines)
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
		t.Errorf("the machines are\n%s\nwant the ones of testdata/machines.json\n%s", again, fixture)
	}
}
