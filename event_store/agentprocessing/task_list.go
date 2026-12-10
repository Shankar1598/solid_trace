package agentprocessing

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/solidtrace/event_store/storage"
)

const (
	taskListFormat = 1
	taskListLimit  = 64 << 10
)

const taskListTasks = 3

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

type taskListSummary struct {
	Queued     int           `json:"queued"`
	InProgress int           `json:"in_progress"`
	Done       int           `json:"done"`
	Dropped    int           `json:"dropped"`
	Current    []currentTask `json:"current"`
	LastDone   []string      `json:"last_done"`
	ChangedAt  time.Time     `json:"changed_at"`
}

type currentTask struct {
	Title     string    `json:"title"`
	StartedAt time.Time `json:"started_at"`
}

func taskListOfFile(unit storage.AgentFileUnit) string {
	if unit.Path != unit.SessionID.String()+storage.AgentTaskListFile || unit.Offset != 0 || unit.Size > uint64(len(unit.Bytes)) ||
		len(unit.Bytes) > taskListLimit {
		return ""
	}
	var list taskListJSON
	if json.Unmarshal(unit.Bytes, &list) != nil || list.Version != taskListFormat || len(list.Tasks) == 0 {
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
