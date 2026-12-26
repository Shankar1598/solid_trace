package dispatcher

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	maxBuildTickets    = 50
	maxTicketList      = 20
	maxTicketTitle     = 200
	maxTestCommand     = 4096
	maxCheckCommand    = 4096
	maxRunChecks       = 1000
	maxNotAppliedKept  = 1000
	maxAppliedKept     = 1000
	maxWouldRefuseKept = 100
	maxStageWordRunes  = 64
	noRunStage         = ""
	noTicketStage      = ""
)

var (
	ticketIDRegex       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	contractCommitRegex = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	headCommitRegex     = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

func validHeadCommit(s string) bool { return headCommitRegex.MatchString(s) }

type ticketMove struct {
	to   string
	fail bool
}

type ticketKey struct{ stage, event string }

// ticketTable has the legal changes of a Build ticket. Its key is the stage
// before the event and the event. "to" is the stage after: "" keeps the stage.
// "fail" is true when the event adds 1 to the ticket's fail count.
var ticketTable, ticketEvents = func() (map[ticketKey]ticketMove, map[string]bool) {
	m := map[ticketKey]ticketMove{
		{noTicketStage, dispatcherapi.EventAdd}:                   {to: dispatcherapi.TicketContract},
		{dispatcherapi.TicketContract, dispatcherapi.EventAdd}:    {},
		{dispatcherapi.TicketContract, dispatcherapi.EventRed}:    {to: dispatcherapi.TicketBuild},
		{dispatcherapi.TicketFixing, dispatcherapi.EventRed}:      {},
		{dispatcherapi.TicketBuild, dispatcherapi.EventGuard}:     {to: dispatcherapi.TicketVerify},
		{dispatcherapi.TicketFixing, dispatcherapi.EventFail}:     {fail: true},
		{dispatcherapi.TicketVerify, dispatcherapi.EventVerified}: {to: dispatcherapi.TicketCleanUp},
		{dispatcherapi.TicketCleanUp, dispatcherapi.EventCleaned}: {to: dispatcherapi.TicketReview},
		{dispatcherapi.TicketReview, dispatcherapi.EventFix}:      {to: dispatcherapi.TicketFixing},
		{dispatcherapi.TicketFixing, dispatcherapi.EventFixed}:    {to: dispatcherapi.TicketReview},
		{dispatcherapi.TicketReview, dispatcherapi.EventDone}:     {to: dispatcherapi.TicketDone},
	}
	for _, s := range []string{dispatcherapi.TicketContract, dispatcherapi.TicketBuild, dispatcherapi.TicketFixing} {
		m[ticketKey{s, dispatcherapi.EventContract}] = ticketMove{}
	}
	for _, s := range []string{dispatcherapi.TicketCleanUp, dispatcherapi.TicketReview, dispatcherapi.TicketFixing} {
		m[ticketKey{s, dispatcherapi.EventGuard}] = ticketMove{}
	}
	for _, s := range []string{dispatcherapi.TicketBuild, dispatcherapi.TicketVerify, dispatcherapi.TicketCleanUp} {
		m[ticketKey{s, dispatcherapi.EventFail}] = ticketMove{to: dispatcherapi.TicketBuild, fail: true}
	}
	for _, s := range openTicketStages {
		m[ticketKey{s, dispatcherapi.EventDrop}] = ticketMove{to: dispatcherapi.TicketDropped}
	}
	events := map[string]bool{}
	for k := range m {
		events[k.event] = true
	}
	return m, events
}()

var openTicketStages = []string{dispatcherapi.TicketContract, dispatcherapi.TicketBuild, dispatcherapi.TicketVerify,
	dispatcherapi.TicketCleanUp, dispatcherapi.TicketReview, dispatcherapi.TicketFixing}

// eventsToDone gives the fewest events that take a ticket of the stage to done.
// A ticket with a lost event needs them in this order.
func eventsToDone(stage string) []string {
	type path struct {
		stage  string
		events []string
	}
	seen := map[string]bool{stage: true}
	for queue := []path{{stage: stage}}; len(queue) > 0; queue = queue[1:] {
		for key, move := range ticketTable {
			if key.stage != queue[0].stage || move.to == "" || seen[move.to] {
				continue
			}
			next := path{move.to, append(slices.Clone(queue[0].events), key.event)}
			if move.to == dispatcherapi.TicketDone {
				return next.events
			}
			seen[move.to] = true
			queue = append(queue, next)
		}
	}
	return nil
}

// runStageOrder gives the order of the Run stages. A call of the CLI moves the
// Run stage only forward, up to build: the Dispatcher's rules set the others.
var runStageOrder = map[string]int{noRunStage: 0, dispatcherapi.RunStageCriteria: 1, dispatcherapi.RunStageDesign: 2,
	dispatcherapi.RunStageBuild: 3, dispatcherapi.RunStageFinalReview: 4, dispatcherapi.RunStagePR: 5}

func askableRunStage(stage string) bool {
	return runStageOrder[stage] >= 1 && runStageOrder[stage] <= runStageOrder[dispatcherapi.RunStageBuild]
}

var errTicketList = fmt.Errorf("a ticket has at most %d contract commits and %d test commands", maxTicketList,
	maxTicketList)

type rowReader interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func runStage(q rowReader, runID string) (string, error) {
	var stage string
	err := q.QueryRow(`SELECT stage FROM runs WHERE id = ?`, runID).Scan(&stage)
	return stage, err
}

func scanTickets(rows *sql.Rows) ([]dispatcherapi.BuildTicket, error) {
	defer rows.Close()
	out := []dispatcherapi.BuildTicket{}
	for rows.Next() {
		var t dispatcherapi.BuildTicket
		var commits, commands string
		var created, updated int64
		if err := rows.Scan(&t.ID, &t.Title, &t.Stage, &t.FailCount, &commits, &commands, &created,
			&updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(commits), &t.ContractCommits); err != nil {
			return nil, fmt.Errorf("read the contract commits of %s: %w", t.ID, err)
		}
		if err := json.Unmarshal([]byte(commands), &t.TestCommands); err != nil {
			return nil, fmt.Errorf("read the test commands of %s: %w", t.ID, err)
		}
		t.ContractCommits, t.TestCommands = nonNil(t.ContractCommits), nonNil(t.TestCommands)
		t.CreatedAt, t.UpdatedAt = time.UnixMicro(created).UTC(), time.UnixMicro(updated).UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

const ticketColumns = `id, title, stage, fail_count, contract_commits, test_commands, created_at, updated_at`

func ticketsOf(q rowReader, runID string) ([]dispatcherapi.BuildTicket, error) {
	rows, err := q.Query(`SELECT `+ticketColumns+` FROM build_tickets WHERE run_id = ? ORDER BY created_at, rowid`,
		runID)
	if err != nil {
		return nil, err
	}
	return scanTickets(rows)
}

func ticketOf(q rowReader, runID, id string) (*dispatcherapi.BuildTicket, error) {
	rows, err := q.Query(`SELECT `+ticketColumns+` FROM build_tickets WHERE run_id = ? AND id = ?`, runID, id)
	if err != nil {
		return nil, err
	}
	tickets, err := scanTickets(rows)
	if err != nil || len(tickets) == 0 {
		return nil, err
	}
	return &tickets[0], nil
}

// appendChange keeps at most maxNotAppliedKept not-applied rows and at most maxAppliedKept applied rows for the
// Run (the rows of rule 1 are applied rows): the insert and the delete of the oldest rows are in the caller's
// transaction.
func appendChange(tx *sql.Tx, runID string, c dispatcherapi.StageChange) error {
	if _, err := tx.Exec(`INSERT INTO stage_changes (run_id, ticket_id, event, from_stage, to_stage, applied, reason,
		actor_kind, actor_id, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, runID, c.Ticket, c.Event, c.From, c.To,
		c.Applied, c.Reason, c.Actor.Kind, c.Actor.ID, c.At.UnixMicro()); err != nil {
		return err
	}
	keep := maxNotAppliedKept
	if c.Applied {
		keep = maxAppliedKept
	}
	_, err := tx.Exec(`DELETE FROM stage_changes WHERE run_id = ? AND applied = ? AND seq <= (
		SELECT seq FROM stage_changes WHERE run_id = ? AND applied = ? ORDER BY seq DESC LIMIT 1 OFFSET ?)`,
		runID, c.Applied, runID, c.Applied, keep)
	return err
}

func agentActor(executionID string) dispatcherapi.Person {
	return dispatcherapi.Person{Kind: dispatcherapi.StageActorAgent, ID: executionID}
}

func moveRunStage(tx *sql.Tx, runID, event, from, to string, actor dispatcherapi.Person,
	at time.Time) (dispatcherapi.StageChange, error) {
	change := dispatcherapi.StageChange{Event: event, From: from, To: to, Applied: true, Actor: actor, At: at}
	if _, err := tx.Exec(`UPDATE runs SET stage = ? WHERE id = ?`, to, runID); err != nil {
		return change, err
	}
	return change, appendChange(tx, runID, change)
}

func syncRunStageWithTickets(tx *sql.Tx, runID string, at time.Time) error {
	stage, err := runStage(tx, runID)
	if err != nil {
		return err
	}
	if stage != dispatcherapi.RunStageBuild && stage != dispatcherapi.RunStageFinalReview {
		return nil
	}
	tickets, err := ticketsOf(tx, runID)
	if err != nil || len(tickets) == 0 {
		return err
	}
	want := dispatcherapi.RunStageFinalReview
	if slices.ContainsFunc(tickets, func(t dispatcherapi.BuildTicket) bool { return !dispatcherapi.EndTicketStage(t.Stage) }) {
		want = dispatcherapi.RunStageBuild
	}
	if want == stage {
		return nil
	}
	_, err = moveRunStage(tx, runID, dispatcherapi.EventRule, stage, want,
		dispatcherapi.Person{Kind: dispatcherapi.StageActorDispatcher}, at)
	return err
}

func (s *store) stageCall(runID, executionID, asked string, at time.Time) (dispatcherapi.StageAnswer, error) {
	var answer dispatcherapi.StageAnswer
	tx, err := s.db.Begin()
	if err != nil {
		return answer, err
	}
	defer tx.Rollback()
	from, err := runStage(tx, runID)
	if err != nil {
		return answer, err
	}
	actor := agentActor(executionID)
	if reason := refuseRunStage(from, asked); reason != "" {
		answer.Change = dispatcherapi.StageChange{Event: asked, From: from, To: asked, Reason: reason, Actor: actor,
			At: at}
		err = appendChange(tx, runID, answer.Change)
	} else if answer.Change, err = moveRunStage(tx, runID, asked, from, asked, actor, at); err == nil {
		err = syncRunStageWithTickets(tx, runID, at)
	}
	if err != nil {
		return answer, err
	}
	answer.Applied = answer.Change.Applied
	if answer.Stage, err = runStage(tx, runID); err != nil {
		return answer, err
	}
	return answer, tx.Commit()
}

func refuseRunStage(from, asked string) string {
	switch {
	case runStageOrder[asked] == 0:
		return "unknown stage " + asked
	case !askableRunStage(asked):
		return asked + " is set by the Dispatcher, not by a call"
	case runStageOrder[from] > runStageOrder[asked]:
		return fmt.Sprintf("the Run stage is %s: it does not move back to %s", from, asked)
	}
	return ""
}

func refuseTicketEvent(id, event string, ticket *dispatcherapi.BuildTicket, tickets int) string {
	stage := noTicketStage
	if ticket != nil {
		stage = ticket.Stage
	}
	switch {
	case !ticketEvents[event]:
		return "unknown event " + event
	case ticket == nil && event != dispatcherapi.EventAdd:
		return fmt.Sprintf("no ticket %s: add it first", id)
	case ticket == nil && tickets >= maxBuildTickets:
		return fmt.Sprintf("the Run has %d Build tickets: no more", maxBuildTickets)
	case dispatcherapi.EndTicketStage(stage):
		return fmt.Sprintf("%s is %s: no change", id, stage)
	}
	if _, ok := ticketTable[ticketKey{stage, event}]; !ok {
		return fmt.Sprintf("%s: %s is not legal in %s", id, event, stage)
	}
	return ""
}

func addUnique(have, add []string) []string {
	out := slices.Clone(have)
	for _, v := range add {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (s *store) ticketCall(runID, executionID string, in dispatcherapi.TicketEvent, at time.Time) (dispatcherapi.StageAnswer, error) {
	var answer dispatcherapi.StageAnswer
	tx, err := s.db.Begin()
	if err != nil {
		return answer, err
	}
	defer tx.Rollback()
	ticket, err := ticketOf(tx, runID, in.Ticket)
	if err != nil {
		return answer, err
	}
	var tickets int
	if err := tx.QueryRow(`SELECT count(*) FROM build_tickets WHERE run_id = ?`, runID).Scan(&tickets); err != nil {
		return answer, err
	}
	change := dispatcherapi.StageChange{Ticket: in.Ticket, Event: in.Event, Actor: agentActor(executionID), At: at}
	if ticket != nil {
		change.From = ticket.Stage
	}
	change.Reason = refuseTicketEvent(in.Ticket, in.Event, ticket, tickets)
	if change.Reason != "" {
		answer.Change = change
		if err := appendChange(tx, runID, change); err != nil {
			return answer, err
		}
	} else {
		move := ticketTable[ticketKey{change.From, in.Event}]
		change.Applied = true
		change.To = cmp.Or(move.to, change.From)
		if ticket == nil {
			ticket = &dispatcherapi.BuildTicket{ID: in.Ticket, ContractCommits: []string{}, TestCommands: []string{},
				CreatedAt: at}
		}
		ticket.Stage, ticket.UpdatedAt = change.To, at
		if move.fail {
			ticket.FailCount++
		}
		if in.Title != "" {
			ticket.Title = in.Title
		}
		ticket.ContractCommits = addUnique(ticket.ContractCommits, in.ContractCommits)
		ticket.TestCommands = addUnique(ticket.TestCommands, in.TestCommands)
		if len(ticket.ContractCommits) > maxTicketList || len(ticket.TestCommands) > maxTicketList {
			return answer, errTicketList
		}
		if err := saveTicket(tx, runID, *ticket); err != nil {
			return answer, err
		}
		if err := appendChange(tx, runID, change); err != nil {
			return answer, err
		}
		if err := syncRunStageWithTickets(tx, runID, at); err != nil {
			return answer, err
		}
		answer.Change = change
	}
	answer.Applied = change.Applied
	if answer.Stage, err = runStage(tx, runID); err != nil {
		return answer, err
	}
	if answer.Ticket, err = ticketOf(tx, runID, in.Ticket); err != nil {
		return answer, err
	}
	return answer, tx.Commit()
}

func saveTicket(tx *sql.Tx, runID string, t dispatcherapi.BuildTicket) error {
	commits, err := json.Marshal(t.ContractCommits)
	if err != nil {
		return err
	}
	commands, err := json.Marshal(t.TestCommands)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO build_tickets (run_id, id, title, stage, fail_count, contract_commits, test_commands,
		created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (run_id, id) DO UPDATE SET title = excluded.title, stage = excluded.stage,
		fail_count = excluded.fail_count, contract_commits = excluded.contract_commits,
		test_commands = excluded.test_commands, updated_at = excluded.updated_at`,
		runID, t.ID, t.Title, t.Stage, t.FailCount, commits, commands, t.CreatedAt.UnixMicro(),
		t.UpdatedAt.UnixMicro())
	return err
}

// connReader reads on one connection, so a BEGIN DEFERRED on it fixes one snapshot for all reads.
type connReader struct{ conn *sql.Conn }

func (c connReader) Query(query string, args ...any) (*sql.Rows, error) {
	return c.conn.QueryContext(context.Background(), query, args...)
}

func (c connReader) QueryRow(query string, args ...any) *sql.Row {
	return c.conn.QueryRowContext(context.Background(), query, args...)
}

// BEGIN DEFERRED takes no write lock (the database's default is IMMEDIATE).
func (s *store) stagesOf(runID string) (dispatcherapi.Stages, error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return dispatcherapi.Stages{}, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN DEFERRED"); err != nil {
		return dispatcherapi.Stages{}, err
	}
	defer func() { _, _ = conn.ExecContext(ctx, "ROLLBACK") }()
	q := connReader{conn}
	stage, err := runStage(q, runID)
	if err != nil {
		return dispatcherapi.Stages{}, err
	}
	tickets, err := ticketsOf(q, runID)
	return dispatcherapi.Stages{Stage: stage, Tickets: tickets}, err
}

// saveCheck keeps at most maxRunChecks rows for the Run: the insert and the
// delete of the oldest rows are one transaction.
func (s *store) saveCheck(runID, executionID string, c dispatcherapi.CheckResult, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO run_checks (run_id, execution_id, name, command, exit_status, passed, started_at,
		duration_ms, head_commit, clean, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, runID, executionID, c.Name,
		c.Command, c.ExitStatus, c.Passed, c.StartedAt.UnixMicro(), c.DurationMS, c.HeadCommit, c.Clean,
		at.UnixMicro()); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM run_checks WHERE run_id = ? AND seq <= (
		SELECT seq FROM run_checks WHERE run_id = ? ORDER BY seq DESC LIMIT 1 OFFSET ?)`,
		runID, runID, maxRunChecks); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) movePRStage(runID, executionID string, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stage, err := runStage(tx, runID)
	if err != nil {
		return err
	}
	if stage == noRunStage || stage == dispatcherapi.RunStagePR {
		return nil
	}
	if _, err := moveRunStage(tx, runID, dispatcherapi.EventPR, stage, dispatcherapi.RunStagePR, agentActor(executionID),
		at); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) recordWouldRefuse(runID, executionID, head string, review *dispatcherapi.ReviewFacts, canRefuse bool,
	at time.Time) (missing []dispatcherapi.GateItem, refused bool, err error) {
	if head == "" && !canRefuse {
		return nil, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	tickets, err := ticketsOf(tx, runID)
	if err != nil {
		return nil, false, err
	}
	open := []dispatcherapi.TicketStage{}
	for _, t := range tickets {
		if !dispatcherapi.EndTicketStage(t.Stage) {
			open = append(open, dispatcherapi.TicketStage{ID: t.ID, Stage: t.Stage})
		}
	}
	var passed bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM run_checks WHERE run_id = ? AND head_commit = ?
		AND passed = 1 AND clean = 1)`, runID, head).Scan(&passed); err != nil {
		return nil, false, err
	}
	list, err := json.Marshal(open)
	if err != nil {
		return nil, false, err
	}
	if review != nil {
		cutReview(review)
	}
	// No record is the JSON null. The column is NULL only in an older row.
	facts, err := json.Marshal(review)
	if err != nil {
		return nil, false, err
	}
	missing = gateItems(dispatcherapi.WouldRefuse{HeadCommit: head, OpenTickets: open, NoCheckPassed: !passed}, review,
		true)
	refused = canRefuse && len(missing) > 0
	if _, err = tx.Exec(`INSERT INTO would_refuse (run_id, execution_id, head_commit, open_tickets, no_check_passed,
		review, refused, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, runID, executionID, head, list, !passed, string(facts),
		refused, at.UnixMicro()); err != nil {
		return nil, false, err
	}
	if _, err = tx.Exec(`DELETE FROM would_refuse WHERE run_id = ? AND seq <= (
		SELECT seq FROM would_refuse WHERE run_id = ? ORDER BY seq DESC LIMIT 1 OFFSET ?)`,
		runID, runID, maxWouldRefuseKept); err != nil {
		return nil, false, err
	}
	return missing, refused, tx.Commit()
}

// encoding/json turns each byte that is not UTF-8 into U+FFFD.
func lossyText(s string) bool { return !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError) }

func singleLineWord(w string) bool {
	return w != "" && utf8.ValidString(w) && utf8.RuneCountInString(w) <= maxStageWordRunes &&
		!strings.ContainsFunc(w, unicode.IsControl)
}

func checkTicketEvent(in dispatcherapi.TicketEvent) string {
	switch {
	case !ticketIDRegex.MatchString(in.Ticket):
		return "a ticket id has 1 to 64 letters, digits, '.', '_' and '-', and starts with a letter or a digit"
	case !singleLineWord(in.Event):
		return fmt.Sprintf("an event is one line of text of at most %d characters", maxStageWordRunes)
	case lossyText(in.Title) || utf8.RuneCountInString(in.Title) > maxTicketTitle ||
		strings.ContainsFunc(in.Title, unicode.IsControl):
		return fmt.Sprintf("a title is one line of UTF-8 text of at most %d characters", maxTicketTitle)
	case len(in.ContractCommits) > maxTicketList || len(in.TestCommands) > maxTicketList:
		return errTicketList.Error()
	}
	for _, c := range in.ContractCommits {
		if !contractCommitRegex.MatchString(c) {
			return "a contract commit is 7 to 64 lower case hex digits"
		}
	}
	for _, c := range in.TestCommands {
		if lossyText(c) || strings.ContainsRune(c, 0) || len(c) > maxTestCommand {
			return fmt.Sprintf("a test command is UTF-8 text with no NUL, of at most %d bytes", maxTestCommand)
		}
	}
	return ""
}

func checkCheckResult(c dispatcherapi.CheckResult) string {
	switch {
	case len(c.Command) > maxCheckCommand || len(c.Name) > dispatcherapi.MaxCheckText ||
		!utf8.ValidString(c.Command+c.Name):
		return fmt.Sprintf("a check has a command of UTF-8 text with at most %d bytes, and a name with at most %d bytes",
			maxCheckCommand, dispatcherapi.MaxCheckText)
	case c.HeadCommit != "" && !validHeadCommit(c.HeadCommit):
		return "a head commit is 40 to 64 lower case hex digits"
	}
	return ""
}

func (d *Dispatcher) refuseNotRunning(w http.ResponseWriter, e storedExecution) bool {
	if e.state == dispatcherapi.ExecutionRunning {
		return false
	}
	writeProblem(w, http.StatusConflict, "the Execution is not running: "+errEnded.Error()+" or has not started")
	return true
}

func (d *Dispatcher) stage(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var call dispatcherapi.StageEvent
	if !decode(w, r, &call, "the body must be a JSON object with stage") {
		return
	}
	if !singleLineWord(call.Stage) {
		writeProblem(w, http.StatusBadRequest,
			fmt.Sprintf("a stage is one line of text of at most %d characters", maxStageWordRunes))
		return
	}
	if d.refuseNotRunning(w, e) {
		return
	}
	answer, err := d.store.stageCall(e.runID, e.id, call.Stage, d.now().UTC())
	if err != nil {
		d.serverError(w, "record the stage", err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

func (d *Dispatcher) ticket(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var call dispatcherapi.TicketEvent
	if !decode(w, r, &call, "the body must be a JSON object with ticket and event") {
		return
	}
	if problem := checkTicketEvent(call); problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	if d.refuseNotRunning(w, e) {
		return
	}
	answer, err := d.store.ticketCall(e.runID, e.id, call, d.now().UTC())
	if errors.Is(err, errTicketList) {
		writeProblem(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		d.serverError(w, "record the ticket", err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

func (d *Dispatcher) stages(w http.ResponseWriter, _ *http.Request, e storedExecution) {
	stages, err := d.store.stagesOf(e.runID)
	if err != nil {
		d.serverError(w, "read the stages", err)
		return
	}
	writeJSON(w, http.StatusOK, stages)
}

func (d *Dispatcher) checks(w http.ResponseWriter, r *http.Request, e storedExecution) {
	var check dispatcherapi.CheckResult
	if !decode(w, r, &check, "the body must be a JSON object with a check's fields") {
		return
	}
	if problem := checkCheckResult(check); problem != "" {
		writeProblem(w, http.StatusBadRequest, problem)
		return
	}
	if d.refuseNotRunning(w, e) {
		return
	}
	if err := d.store.saveCheck(e.runID, e.id, check, d.now().UTC()); err != nil {
		d.serverError(w, "record the check", err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}
