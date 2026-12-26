package dispatcher

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const maxRowText = 1000

const rowClosedSQL = `(r.closed_at IS NOT NULL OR r.pr_outcome != '')`

var rowActiveStates = slices.Concat(activeStates, []string{dispatcherapi.StateTakenOver})

var rowActiveSQL = `(NOT ` + rowClosedSQL + ` AND (r.pr_url != '' OR r.state IN ('` + strings.Join(rowActiveStates, `', '`) + `')))`

var runStates = slices.Concat(rowActiveStates, endedStates)

var runFilterNames = []string{"from", "to", "project", "state", "active", "limit"}

func readRunFilter(query url.Values) (dispatcherapi.RunFilter, error) {
	f := dispatcherapi.RunFilter{Project: query.Get("project"), Limit: dispatcherapi.DefaultRunRows}
	for name, at := range map[string]*time.Time{"from": &f.From, "to": &f.To} {
		if !query.Has(name) {
			continue
		}
		var err error
		if *at, err = time.Parse(time.RFC3339, query.Get(name)); err != nil {
			return f, fmt.Errorf("%s is %q, not an RFC 3339 time", name, query.Get(name))
		}
	}
	if query.Has("state") {
		if f.State = query.Get("state"); !slices.Contains(runStates, f.State) {
			return f, fmt.Errorf("state is %q, not one of %s", f.State, strings.Join(runStates, ", "))
		}
	}
	if query.Has("active") {
		if f.Active = query.Get("active") == "1"; !f.Active {
			return f, fmt.Errorf("active is %q, not 1", query.Get("active"))
		}
	}
	if query.Has("limit") {
		var err error
		if f.Limit, err = strconv.Atoi(query.Get("limit")); err != nil || f.Limit < 1 || f.Limit > dispatcherapi.MaxRunRows {
			return f, fmt.Errorf("limit is %q, not a number from 1 to %d", query.Get("limit"), dispatcherapi.MaxRunRows)
		}
	}
	return f, nil
}

func (d *Dispatcher) listRunRows(w http.ResponseWriter, query url.Values, p person) {
	filter, err := readRunFilter(query)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	rows, err := d.store.runRows(p.organization.id, filter)
	if err != nil {
		d.serverError(w, "list Runs", err)
		return
	}
	for i := range rows.Runs {
		rows.Runs[i].URL = d.runURL(p, rows.Runs[i].ID)
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *store) runRows(organizationID string, f dispatcherapi.RunFilter) (dispatcherapi.RunRows, error) {
	where, args := `r.organization_id = ?`, []any{organizationID}
	and := func(condition string, values ...any) {
		where += ` AND ` + condition
		args = append(args, values...)
	}
	if !f.From.IsZero() {
		and(`r.last_event_at >= ?`, f.From.UnixMicro())
	}
	if !f.To.IsZero() {
		created := `r.created_at`
		if !f.From.IsZero() {
			created = `+r.created_at` // else SQLite takes runs_by_organization and reads each Run made before To
		}
		and(created+` <= ?`, f.To.UnixMicro())
	}
	if f.Project != "" {
		and(`r.project = ?`, f.Project)
	}
	if f.State != "" {
		and(`r.state = ?`, f.State)
	}
	from := `runs r`
	if f.Active {
		from += ` INDEXED BY runs_open_by_last_event` // SQLite does not select it by itself with no range
		and(`r.closed_at IS NULL`)                    // the term of the partial index
		and(rowActiveSQL)
	}
	return queryRunRows(context.Background(), s.db, from, where, args, f.Limit)
}

// queryRunRows gives the Runs of from that match where, in the order of the list, at most limit of them.
func queryRunRows(ctx context.Context, q contextQuerier, from, where string, args []any, limit int) (dispatcherapi.RunRows, error) {
	// p selects the rows of the answer. Most columns come after the long prompt, so it is slow to read them and
	// to sort them for each Run that matches.
	rows, err := q.QueryContext(ctx, `SELECT r.id, r.state, r.reason, p.active, `+rowClosedSQL+`, r.kind,
		r.machine_kind, r.vm, r.project, r.repository, r.folder, r.base_branch, r.trigger_kind, r.title,
		CASE r.title WHEN '' THEN r.prompt ELSE '' END, r.started_by_kind, r.started_by_id, r.started_by_name, r.pr_url,
		r.pr_outcome, r.last_event_at, r.last_event_estimated, r.summary, r.question, r.stage,
		(SELECT COUNT(*) FROM executions e WHERE e.run_id = r.id),
		(SELECT COUNT(*) FROM build_tickets t WHERE t.run_id = r.id),
		(SELECT COUNT(*) FROM build_tickets t WHERE t.run_id = r.id AND t.stage = '`+dispatcherapi.TicketDone+`')
		FROM (SELECT r.id, `+rowActiveSQL+` AS active, r.last_event_at FROM `+from+` WHERE `+where+`
			ORDER BY active DESC, r.last_event_at DESC, r.id LIMIT ?) p CROSS JOIN runs r ON r.id = p.id
		ORDER BY p.active DESC, p.last_event_at DESC, p.id`, append(args, limit+1)...)
	if err != nil {
		return dispatcherapi.RunRows{}, err
	}
	defer rows.Close()
	list := dispatcherapi.RunRows{Runs: []dispatcherapi.RunRow{}}
	for rows.Next() {
		if len(list.Runs) == limit {
			list.More = true
			break
		}
		r, err := scanRunRow(rows)
		if err != nil {
			return dispatcherapi.RunRows{}, err
		}
		list.Runs = append(list.Runs, r)
	}
	if err := rows.Err(); err != nil {
		return list, err
	}
	rows.Close() // q can be one connection, and the next read is on it
	ids := make([]any, len(list.Runs))
	for i, r := range list.Runs {
		ids[i] = r.ID
	}
	// The pairs need the stopped rows also. Only an Execution that did not end has
	// a subagent that works, and the pages read the lists often.
	open, err := subagentsIn(ctx, q, `s.run_id IN `+inList(len(ids))+` AND e.ended_at IS NULL`, ids...)
	if err != nil {
		return dispatcherapi.RunRows{}, err
	}
	for i := range list.Runs {
		list.Runs[i].Subagents = slices.DeleteFunc(open[list.Runs[i].ID],
			func(s dispatcherapi.Subagent) bool { return !s.Working })
	}
	return list, nil
}

func scanRunRow(row interface{ Scan(...any) error }) (dispatcherapi.RunRow, error) {
	var r dispatcherapi.RunRow
	var prompt string
	var lastEvent int64
	err := row.Scan(&r.ID, &r.State, &r.Reason, &r.Active, &r.Closed, &r.Kind, &r.MachineKind, &r.VM, &r.Project,
		&r.Repository, &r.Folder, &r.BaseBranch, &r.Trigger, &r.Title, &prompt, &r.StartedBy.Kind, &r.StartedBy.ID,
		&r.StartedBy.Name, &r.PRURL, &r.PROutcome, &lastEvent, &r.LastEventEstimated, &r.Summary, &r.Question, &r.Stage,
		&r.ExecutionCount, &r.TicketCount, &r.TicketsDone)
	if err != nil {
		return r, err
	}
	r.Kind = cmp.Or(r.Kind, dispatcherapi.RunTask)
	r.StartedBy.Kind = cmp.Or(r.StartedBy.Kind, actorPerson)
	r.LastEventAt = time.UnixMicro(lastEvent).UTC()
	if r.Title == "" {
		r.Title = title(prompt)
	}
	if r.State == dispatcherapi.StateWaitingOnPerson && r.Reason == reasonNeedsAPerson && !r.Closed {
		r.Summary, r.Question = shorten(r.Summary, maxRowText), shorten(r.Question, maxRowText)
	} else {
		r.Summary, r.Question = "", ""
	}
	return r, nil
}
