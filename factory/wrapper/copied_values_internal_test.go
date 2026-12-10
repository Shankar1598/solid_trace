package wrapper

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheWrapperWaitsLongerThanTheCommandsLongPoll(t *testing.T) {
	const commands = "../dispatcher/commands.go"
	data, err := os.ReadFile(commands)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const pollWait = (\d+) \* time\.Second`).FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s has no pollWait in seconds: point this test at where it is now", commands)
	}
	seconds, _ := strconv.Atoi(string(m[1]))
	pollWait := time.Duration(seconds) * time.Second
	if timeout := newClient(config{}).http.Timeout; pollWait >= timeout {
		t.Fatalf("the Dispatcher's commands call waits up to pollWait = %s (%s), but the wrapper's client "+
			"(newClient, factory/wrapper/wrapper.go) gives up after %s: keep pollWait below it", pollWait, commands, timeout)
	}
}

func TestEventStoreKnowsEachLostMachineNote(t *testing.T) {
	const transcript = "../../event_store/agentprocessing/transcript.go"
	data, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)var factoryNoteStarts = \[\]string\{(.*?)\n\}`).FindSubmatch(data)
	if block == nil {
		t.Fatalf("%s has no factoryNoteStarts: point this test at where they are now", transcript)
	}
	var starts []string
	for _, quoted := range regexp.MustCompile(`"(?:[^"\\]|\\.)*"`).FindAll(block[1], -1) {
		start, err := strconv.Unquote(string(quoted))
		if err != nil {
			t.Fatal(err)
		}
		starts = append(starts, start)
	}
	for _, reason := range []string{dispatcherapi.TakeOverEnded, dispatcherapi.EndPreempted, dispatcherapi.EndMachineStopped,
		dispatcherapi.MachineLost, dispatcherapi.WrapperLost, "a reason of a newer Dispatcher"} {
		note := lostNote(&dispatcherapi.Restore{Reason: reason, By: "Ada", LostAt: time.Now()}, "The work is back.")
		known := false
		for _, start := range starts {
			known = known || strings.HasPrefix(note, start)
		}
		if !known {
			t.Errorf("the note after %q (lostNote, factory/wrapper/lost_machine.go) starts with none of "+
				"factoryNoteStarts (%s), so the Agent session shows it as a person's message:\n%s", reason, transcript, note)
		}
	}
}
