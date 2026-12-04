package agentprocessing

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/solidtrace/event_store/storage"
)

// The Agent tasks of an Agent session (agent_sessions.task_list): the parse
// keeps the summary of a whole tasks.json, which solidtrace task writes in
// the Agent session's own folder.

var taskListPath = titleSession.String() + "/solidtrace/tasks.json"

// taskLists parses the units as one range and gives the task_list of each
// row by "path version".
func taskLists(units ...storage.AgentFileUnit) map[string]string {
	_, days, _, _ := parseUnits(units, 30, parseState{})
	lists := map[string]string{}
	for _, d := range days {
		lists[fmt.Sprintf("%s %d", d.Path, d.Version)] = d.TaskList
	}
	return lists
}

// taskListBody is a tasks.json as solidtrace task writes it.
func taskListBody(tasks ...string) string {
	return fmt.Sprintf(`{"version":1,"next":%d,"tasks":[%s]}`, len(tasks)+1, strings.Join(tasks, ",")) + "\n"
}

// task is a task of the list that was added at 10:00 on 2026-11-20; times
// are the started_at and the ended_at of that hour, as minutes, "" for none.
func task(id, title, state, started, ended string) string {
	body := `{"id":"` + id + `","title":` + string(quote(title)) + `,"state":"` + state + `","added_at":"2026-11-20T10:00:00Z"`
	for name, minute := range map[string]string{"started_at": started, "ended_at": ended} {
		if minute != "" {
			body += `,"` + name + `":"2026-11-20T10:` + minute + `:00.25Z"`
		}
	}
	return body + "}"
}

var taskListOfTwo = taskListBody(task("t1", "Read the parser", "done", "01", "02"), task("t2", "Write the tests", "in_progress", "03", ""))

const taskListOfTwoSummary = `{"queued":0,"in_progress":1,"done":1,"dropped":0,` +
	`"current":[{"title":"Write the tests","started_at":"2026-11-20T10:03:00.25Z"}],` +
	`"last_done":["Read the parser"],"changed_at":"2026-11-20T10:03:00.25Z"}`

func TestATasksFileOfTheAgentSessionGivesItsSummaryInItsOwnRow(t *testing.T) {
	transcript := unitOf("session.jsonl", 0, person("Fix the cart"))
	units := []storage.AgentFileUnit{transcript, recordFile(taskListPath, 1, taskListOfTwo), recordFile(taskListPath, 2, taskListBody(task("t1", "Plan", "queued", "", "")))}
	want := map[string]string{
		"session.jsonl 1":   "",
		taskListPath + " 1": taskListOfTwoSummary,
		taskListPath + " 2": `{"queued":1,"in_progress":0,"done":0,"dropped":0,"current":[],"last_done":[],"changed_at":"2026-11-20T10:00:00Z"}`,
	}
	if got := taskLists(units...); !reflect.DeepEqual(got, want) {
		t.Errorf("Expected %v, got %v", want, got)
	}
	if again := taskLists(units...); !reflect.DeepEqual(again, want) {
		t.Errorf("Expected a parse again to give the same rows, got %v", again)
	}
}

func TestTheSummaryOfAgentTasksHasTheLastThreeInProgressAndDone(t *testing.T) {
	long := strings.Repeat("a", 201)
	body := taskListBody(
		task("t1", "one", "in_progress", "01", ""), task("t2", "two\n"+long, "in_progress", "04", ""), task("t3", "three", "in_progress", "02", ""),
		task("t4", "four", "in_progress", "03", ""), task("t5", "five", "done", "", "20"), task("t6", "six", "done", "05", "50"),
		task("t7", "seven", "done", "", "30"), task("t8", long, "done", "", "40"), task("t9", "nine", "dropped", "", "55"),
		task("t10", "ten", "queued", "", ""),
	)
	var got taskListSummary
	if err := json.Unmarshal([]byte(taskLists(recordFile(taskListPath, 1, body))[taskListPath+" 1"]), &got); err != nil {
		t.Fatal(err)
	}
	var current []string
	for _, c := range got.Current {
		current = append(current, c.Title)
	}
	if !reflect.DeepEqual(current, []string{("two " + long)[:199] + "…", "four", "three"}) || !reflect.DeepEqual(got.LastDone, []string{"six", long[:199] + "…", "seven"}) {
		t.Errorf("Expected the last three of each, the last first, with each title cut to 200 characters, got %v and %v", current, got.LastDone)
	}
	if got.Queued != 1 || got.InProgress != 4 || got.Done != 4 || got.Dropped != 1 {
		t.Errorf("Expected the counts of all the Agent tasks, got %+v", got)
	}
	if got.ChangedAt.Format("15:04:05.00") != "10:55:00.25" {
		t.Errorf("Expected the time of the dropped Agent task, the greatest, got %s", got.ChangedAt)
	}
}

func TestATasksFileOfExactly64KiBIsAList(t *testing.T) {
	body := taskListOfTwo + strings.Repeat(" ", 64<<10-len(taskListOfTwo))
	if got := taskLists(recordFile(taskListPath, 1, body))[taskListPath+" 1"]; got != taskListOfTwoSummary {
		t.Errorf("Expected the summary, got %q", got)
	}
}

func TestOnlyAWholeTasksFileOfItsOwnAgentSessionIsAList(t *testing.T) {
	cases := []struct {
		name string
		unit storage.AgentFileUnit
	}{
		{"a file of another Agent session's folder", recordFile("6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e/solidtrace/tasks.json", 1, taskListOfTwo)},
		{"a file in a folder under the folder", recordFile(titleSession.String()+"/solidtrace/old/tasks.json", 1, taskListOfTwo)},
		{"a file of a subagent", recordFile(titleSession.String()+"/subagents/solidtrace/tasks.json", 1, taskListOfTwo)},
		{"a file that is not valid JSON", recordFile(taskListPath, 1, taskListOfTwo[:len(taskListOfTwo)-2])},
		{"JSON that is not an object", recordFile(taskListPath, 1, `[1]`)},
		{"a list of another version", recordFile(taskListPath, 1, strings.Replace(taskListOfTwo, `"version":1`, `"version":2`, 1))},
		{"a list with no Agent task", recordFile(taskListPath, 1, taskListBody())},
		{"a file over 64 KiB", recordFile(taskListPath, 1, taskListOfTwo+strings.Repeat(" ", 64<<10))},
		{"a cut file", func() storage.AgentFileUnit {
			u := recordFile(taskListPath, 1, taskListOfTwo)
			u.Size = uint64(len(taskListOfTwo)) + 1
			return u
		}()},
		{"a later part of a file", func() storage.AgentFileUnit {
			u := recordFile(taskListPath, 1, taskListOfTwo)
			u.Offset = 10
			return u
		}()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lists := taskLists(c.unit, unitOf("session.jsonl", 0, person("Fix the cart")), recordFile(taskListPath, 9, taskListOfTwo))
			if got, ok := lists[fmt.Sprintf("%s %d", c.unit.Path, c.unit.Version)]; !ok || got != "" {
				t.Errorf("Expected a row with no list, got %v", lists)
			}
			if _, ok := lists["session.jsonl 1"]; !ok || lists[taskListPath+" 9"] != taskListOfTwoSummary {
				t.Errorf("Expected the other units to parse, got %v", lists)
			}
		})
	}
}
