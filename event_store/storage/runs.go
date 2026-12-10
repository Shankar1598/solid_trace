package storage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/chsql"
)

const (
	RunEventClosed     = "closed"
	runsFilePrefix     = "runs/"
	reasonNeedsAPerson = "needs a person"
	ReportTextLimit    = 1000
)

var liveRunStates = []string{"queued", "running", "waiting_on_person", "waiting_on_account_limit", "taken_over"}

type RunActor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type RunPR struct {
	URL     string `json:"url"`
	Outcome string `json:"outcome"`
}

type RunSummary struct {
	ID          string    `json:"id"`
	Seq         int64     `json:"seq"`
	Time        time.Time `json:"time"`
	Kind        string    `json:"kind"`
	State       string    `json:"state"`
	Reason      string    `json:"reason"`
	Project     string    `json:"project"`
	Repository  string    `json:"repository"`
	Folder      string    `json:"folder"`
	BaseBranch  string    `json:"base_branch"`
	Trigger     string    `json:"trigger"`
	Title       string    `json:"title"`
	RunKind     string    `json:"run_kind"`
	MachineKind string    `json:"machine_kind,omitempty"`
	VM          string    `json:"vm,omitempty"`
	Actor       RunActor  `json:"actor"`
	PR          RunPR     `json:"pr"`
	Executions  int64     `json:"executions"`
	Active      bool      `json:"active"`
	Closed      bool      `json:"closed"`
	Summary     string    `json:"summary,omitempty"`
	Question    string    `json:"question,omitempty"`
}

func RunSummaryOf(log models.Log) RunSummary {
	s := log.Attributes.String
	r := RunSummary{
		ID: s["run.id"], Seq: int64(log.Attributes.Number["run.seq"]), Time: log.Time, Kind: s["event.kind"],
		State: s["run.state"], Reason: s["run.reason"], Project: s["factory.project"], Repository: s["repository"],
		Folder: s["folder"], BaseBranch: s["run.base_branch"], Trigger: s["run.trigger"], Title: s["run.title"],
		RunKind: cmp.Or(s["run.kind"], "task"), MachineKind: s["run.machine_kind"], VM: s["run.vm"],
		Actor: RunActor{Kind: s["run.started_by.kind"], ID: s["run.started_by.id"],
			Name: s["run.started_by.name"]},
		PR:         RunPR{URL: s["run.pr.url"], Outcome: s["run.pr.outcome"]},
		Executions: int64(log.Attributes.Number["run.executions"]),
	}
	r.Closed = r.Kind == RunEventClosed || r.PR.Outcome == "merged" || r.PR.Outcome == "declined"
	r.Active = !r.Closed && (slices.Contains(liveRunStates, r.State) || (r.PR.URL != "" && r.PR.Outcome == ""))
	return r
}

type RunFilter struct {
	From, To time.Time
	Project  string
	State    string
}

func (s *ClickHouseLogs) RunList(ctx context.Context, projectID uint32, f RunFilter) ([]RunSummary, error) {
	logs, err := s.queryLogs(ctx, fmt.Sprintf(`SELECT %s FROM logs
		WHERE project_id = %d AND startsWith(file, %s) AND file = concat(%s, attributes.run.id.:String)
			AND time >= %s AND time <= %s
		ORDER BY file, attributes.run.seq.:Float64 DESC, time DESC LIMIT 1 BY file`,
		logSelectList, projectID, chsql.String(runsFilePrefix), chsql.String(runsFilePrefix), chsql.Time(f.From), chsql.Time(f.To)))
	if err != nil {
		return nil, fmt.Errorf("read runs: %w", err)
	}
	runs := []RunSummary{}
	for _, log := range logs {
		r := RunSummaryOf(log)
		if (f.Project != "" && r.Project != f.Project) || (f.State != "" && r.State != f.State) {
			continue
		}
		runs = append(runs, r)
	}
	slices.SortFunc(runs, func(a, b RunSummary) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		return cmp.Or(b.Time.Compare(a.Time), cmp.Compare(a.ID, b.ID))
	})
	return runs, nil
}

func (s *ClickHouseLogs) AddWaitingReports(ctx context.Context, projectID uint32, runs []RunSummary, to time.Time) error {
	waiting := map[string]*RunSummary{}
	var keys []string
	for i, r := range runs {
		if r.State == "waiting_on_person" && r.Reason == reasonNeedsAPerson && !r.Closed {
			file := runsFilePrefix + r.ID
			waiting[file] = &runs[i]
			keys = append(keys, fmt.Sprintf("(%s, %s)", chsql.String(r.Repository), chsql.String(file)))
		}
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err := s.conn.Query(ctx, fmt.Sprintf(`SELECT file, ifNull(attributes.report.summary.:String, ''), ifNull(attributes.report.question.:String, '')
		FROM logs WHERE project_id = %d AND (service, file) IN (%s) AND time <= %s
			AND attributes.event.kind.:String = 'report'
		ORDER BY file, attributes.run.seq.:Float64 DESC LIMIT 1 BY file`,
		projectID, strings.Join(keys, ", "), chsql.Time(to)))
	if err != nil {
		return fmt.Errorf("read the reports of waiting runs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var file, summary, question string
		if err := rows.Scan(&file, &summary, &question); err != nil {
			return fmt.Errorf("read the reports of waiting runs: %w", err)
		}
		waiting[file].Summary, waiting[file].Question = cutReportText(summary), cutReportText(question)
	}
	return rows.Err()
}

func cutReportText(text string) string {
	runes := []rune(text)
	if len(runes) <= ReportTextLimit {
		return text
	}
	return string(runes[:ReportTextLimit-1]) + "…"
}

func (s *ClickHouseLogs) RunEvents(ctx context.Context, projectID uint32, runID string) ([]models.Log, error) {
	logs, err := s.queryLogs(ctx, fmt.Sprintf(`SELECT %s FROM logs WHERE project_id = %d AND file = %s
		ORDER BY attributes.run.seq.:Float64, time, %s LIMIT 1 BY attributes.run.seq.:Float64`,
		logSelectList, projectID, chsql.String(runsFilePrefix+runID), chsql.UUIDOrder("id")))
	if err != nil {
		return nil, fmt.Errorf("read run events: %w", err)
	}
	return logs, nil
}
