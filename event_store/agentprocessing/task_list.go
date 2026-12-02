package agentprocessing

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/solidtrace/event_store/storage"
)

// taskListFile is the file in an Agent session's own folder where solidtrace
// task keeps the session's Agent tasks (cli/command/task.go).
const taskListFile = "/solidtrace/tasks.json"

// taskListVersion is the version of the file that the parse reads, and
// taskListLimit is the most bytes of the file.
const (
	taskListVersion = 1
	taskListLimit   = 64 << 10
)

// taskListTasks is the most Agent tasks in each list of a taskListSummary.
const taskListTasks = 3

// taskListJSON is the part of tasks.json that its summary reads.
type taskListJSON struct {
	Version int        `json:"version"`
	Tasks   []taskJSON `json:"tasks"`
}

type taskJSON struct {
	Title     string    `json:"title"`
	State     string    `json:"state"`
	AddedAt   time.Time `json:"added_at"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}

// taskListSummary is the task_list of agent_sessions, and of the Agent
// session's row in the Query API. The counts are of each state. Current are
// the Agent tasks in progress, the last started first, and LastDone the
// titles of the done ones, the last ended first: at most taskListTasks of
// each. A list of Agent sessions has one in each row, so it is short.
type taskListSummary struct {
	Queued     int           `json:"queued"`
	InProgress int           `json:"in_progress"`
	Done       int           `json:"done"`
	Dropped    int           `json:"dropped"`
	Current    []currentTask `json:"current"`
	LastDone   []string      `json:"last_done"`
	// ChangedAt is the greatest time of the list.
	ChangedAt time.Time `json:"changed_at"`
}

type currentTask struct {
	Title     string    `json:"title"`
	StartedAt time.Time `json:"started_at"`
}

// taskListOfFile is the summary, as JSON, of unit when it is a whole file
// <session id>/solidtrace/tasks.json of its own Agent session; "" for
// another unit, a cut file, or a file that is not a list of version 1 with
// an Agent task.
func taskListOfFile(unit storage.AgentFileUnit) string {
	if unit.Path != unit.SessionID.String()+taskListFile || unit.Offset != 0 || unit.Size > uint64(len(unit.Bytes)) ||
		len(unit.Bytes) > taskListLimit {
		return ""
	}
	var list taskListJSON
	if json.Unmarshal(unit.Bytes, &list) != nil || list.Version != taskListVersion || len(list.Tasks) == 0 {
		return ""
	}
	slices.SortStableFunc(list.Tasks, func(a, b taskJSON) int { return b.EndedAt.Compare(a.EndedAt) })
	summary := taskListSummary{Current: []currentTask{}, LastDone: []string{}}
	for _, t := range list.Tasks {
		switch t.State {
		case "queued":
			summary.Queued++
		case "in_progress":
			summary.InProgress++
			summary.Current = append(summary.Current, currentTask{oneLine(t.Title, maxStepRunes), t.StartedAt})
		case "done":
			summary.Done++
			summary.LastDone = append(summary.LastDone, oneLine(t.Title, maxStepRunes))
		case "dropped":
			summary.Dropped++
		}
		for _, at := range []time.Time{t.AddedAt, t.StartedAt, t.EndedAt} {
			if at.After(summary.ChangedAt) {
				summary.ChangedAt = at
			}
		}
	}
	slices.SortStableFunc(summary.Current, func(a, b currentTask) int { return b.StartedAt.Compare(a.StartedAt) })
	summary.Current = summary.Current[:min(len(summary.Current), taskListTasks)]
	summary.LastDone = summary.LastDone[:min(len(summary.LastDone), taskListTasks)]
	body, err := json.Marshal(summary)
	if err != nil {
		return ""
	}
	return string(body)
}
