package wrapper

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// EventStore's title and current step leave out the note, and find it by
// this text (factoryNoteStarts in event_store/agentprocessing).
func TestLostNoteHasTheStartThatEventStoreReads(t *testing.T) {
	machine := "A message from the factory: the machine of this Run's last Execution "
	for reason, start := range map[string]string{
		dispatcherapi.EndPreempted: machine, dispatcherapi.EndMachineStopped: machine, dispatcherapi.MachineLost: machine, "another": machine,
		dispatcherapi.WrapperLost:   "A message from the factory: the wrapper of this Run's last Execution ",
		dispatcherapi.TakeOverEnded: "A message from the factory: the take-over of this Run by ",
	} {
		if note := lostNote(&dispatcherapi.Restore{Reason: reason}, ""); !strings.HasPrefix(note, start) {
			t.Errorf("the note after %s: %q", reason, note)
		}
	}
}

// The WIP commit's message has the tips of the Run's branch, and names the
// files that the save left out. The restore reads the same tips and names
// back, also a name with a new line.
func TestTheTipsAndTheLeftOutFilesOfASaveComeBackFromItsMessage(t *testing.T) {
	skipped := []string{"build/", "big.bin", "odd\nname.txt", `"quoted".txt`, `"a"`}
	tip, other := strings.Repeat("a", 40), strings.Repeat("b", 40)
	message := "WIP [skip ci]: saved by the factory at 2026-11-21T03:00:00Z, Run r1, Execution e1, reason checkpoint. Not reviewed." +
		tipsText([]string{tip, other}) + leftOutText(skipped)
	subject, body, _ := strings.Cut(message, "\n")
	if got := tips(body); !slices.Equal(got, []string{tip, other}) {
		t.Errorf("the tips from the message: %q", got)
	}
	if !wipSubject.MatchString(subject) {
		t.Errorf("the first line %q is not a WIP subject", subject)
	}
	if got := leftOut(body); !slices.Equal(got, skipped) {
		t.Errorf("the names from the message: %q, want %q", got, skipped)
	}
	if got := tips("\n" + leftOutText([]string{tipsHeading + tip})); len(got) != 0 {
		t.Errorf("the tips from the name of a left-out file: %q", got)
	}
	if leftOutText(nil) != "" {
		t.Error("a save that left out no file has a list in its message")
	}
}

func TestTheMessageNamesAtMost200LeftOutFiles(t *testing.T) {
	var skipped []string
	for i := range maxSkipped + 5 {
		skipped = append(skipped, fmt.Sprintf("f%d.bin", i))
	}
	got := leftOut(leftOutText(skipped))
	if len(got) != maxSkipped+1 || got[maxSkipped] != "(and 5 more)" {
		t.Errorf("%d names, the last %q", len(got), got[len(got)-1])
	}
}

// The restore uses only a save of the Run that restores and of an Execution
// that the Dispatcher names: a WIP commit of another Run, or of an
// Execution that is not in the list, is not the Run's last work.
func TestTheRestoreFindsOnlyASaveOfThisRunAndOfTheNamedExecutions(t *testing.T) {
	e, _ := savingExecution(t, map[string]string{"a.txt": "one\n"}, nil)
	writeFiles(t, e.checkout, map[string]string{"work.txt": "work\n"})
	if _, err := e.saver.save(context.Background(), dispatcherapi.EndPreempted); err != nil {
		t.Fatalf("the save: %v", err)
	}
	ref := "refs/agent-wip/" + saveRunID
	find := func(runID string, executions ...string) *foundSave {
		t.Helper()
		e.task.RunID = runID
		save, err := e.findSave(context.Background(), e.environ, e.checkout,
			saveSource{run: runID, ref: ref, executions: executions})
		if err != nil {
			t.Fatalf("findSave(%s, %v): %v", runID, executions, err)
		}
		return save
	}

	if save := find(saveRunID, "ex1"); save == nil || save.reason != dispatcherapi.EndPreempted {
		t.Errorf("the save of this Run and of ex1 is not found: %+v", save)
	}
	if save := find("run2", "ex1"); save != nil {
		t.Errorf("the save of another Run is found: %+v", save)
	}
	if save := find(saveRunID, "ex2"); save != nil {
		t.Errorf("the save of an Execution that is not named is found: %+v", save)
	}
}
