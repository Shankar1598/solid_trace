package dispatcher

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	eventCreated          = "created"
	eventQueued           = "queued"
	eventExecutionStarted = "execution_started"
	eventExecutionEnded   = "execution_ended"
	eventReport           = "report"
	eventPreempting       = "preempting"
	eventPreemption       = "preemption"
	eventPROpened         = "pr_opened"
	eventPROutcome        = "pr_outcome"
	eventClosed           = "closed"
	eventOutcomeRow       = "outcome_row"
	eventLogsStarted      = "logs_started"
	eventLogsNotSent      = "logs_not_sent"
	eventLogsStopped      = "logs_stopped"
	eventPlugins          = "plugins"
	eventHarnessLoaded    = "harness_loaded"
)

const (
	triggerPerson   = "person"
	triggerSchedule = "schedule"
	triggerWebhook  = "webhook"
	triggerTracker  = "tracker"
)

const (
	actorPerson   = "person"
	actorSchedule = dispatcherapi.ActorSchedule
	actorSender   = dispatcherapi.ActorSender
	actorTracker  = dispatcherapi.ActorTracker
)

const runEventsPath = "/api/agent/v1/run-events"

const maxTitle = 100

func title(prompt string) string { return firstLine(prompt, maxTitle) }

// firstLine gives the first line of text, at most most characters long.
func firstLine(text string, most int) string {
	text = strings.TrimSpace(text)
	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text = strings.TrimSpace(text[:i])
	}
	return shorten(text, most)
}

func shorten(text string, most int) string {
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return string([]rune(text)[:most-1]) + "…"
}

func recordEvent(tx *sql.Tx, at time.Time, runID, kind string, details map[string]any) error {
	var seq int64
	if err := tx.QueryRow(`UPDATE runs SET seq = seq + 1 WHERE id = ? RETURNING seq`, runID).Scan(&seq); err != nil {
		return fmt.Errorf("count the run event: %w", err)
	}
	// The outcome row changes for some days after the decision of the PR. That
	// must not move the Run to the top of the Runs list.
	if kind != eventOutcomeRow {
		if _, err := tx.Exec(`UPDATE runs SET last_event_at = ?, last_event_estimated = 0 WHERE id = ?`,
			at.UnixMicro(), runID); err != nil {
			return fmt.Errorf("keep the time of the run event: %w", err)
		}
	}
	var state, reason, project, repository, folder, baseBranch, trigger, prompt, actorKind, actorID, actorName,
		sessionID, runTitle, link, attributes, scheduleID, scheduledByID, scheduledByName, prURL, flags, prOutcome,
		runKind, machineKind, vm, model, effort string
	var executions int64
	var firedAt sql.NullInt64
	err := tx.QueryRow(`SELECT state, reason, project, repository, folder, base_branch, trigger_kind, prompt,
		started_by_kind, started_by_id, started_by_name, session_id, title, link, attributes, schedule_id, fired_at,
		scheduled_by_id, scheduled_by_name, pr_url, flags, pr_outcome, kind, machine_kind, vm, model, effort,
		(SELECT COUNT(*) FROM executions e WHERE e.run_id = r.id)
		FROM runs r WHERE id = ?`, runID).Scan(&state, &reason, &project, &repository, &folder, &baseBranch, &trigger,
		&prompt, &actorKind, &actorID, &actorName, &sessionID, &runTitle, &link, &attributes, &scheduleID, &firedAt,
		&scheduledByID, &scheduledByName, &prURL, &flags, &prOutcome, &runKind, &machineKind, &vm, &model, &effort,
		&executions)
	if err != nil {
		return fmt.Errorf("read the Run for its event: %w", err)
	}
	if actorKind == "" {
		actorKind = actorPerson
	}
	if runTitle == "" {
		runTitle = title(prompt)
	}
	event := map[string]any{
		"time":            at.UTC().Format(time.RFC3339Nano),
		"level":           "info",
		"message":         "Run " + runID + ": " + kind,
		"run.id":          runID,
		"run.seq":         seq,
		"event.id":        fmt.Sprintf("%s-%d", runID, seq),
		"event.kind":      kind,
		"run.state":       state,
		"run.reason":      reason,
		"run.trigger":     trigger,
		"run.title":       runTitle,
		"run.kind":        runKind,
		"run.executions":  executions,
		"run.pr.url":      prURL,
		"run.pr.outcome":  prOutcome,
		"run.flags":       []string{},
		"run.base_branch": baseBranch,
		"factory.project": project,
		"repository":      repository,
		"folder":          folder,
		"actor.kind":      actorKind,
		"actor.id":        actorID,
		"actor.name":      actorName,
	}
	if f := runFlags(state, flags); f != nil {
		event["run.flags"] = f
	}
	if link != "" {
		event["run.link"] = link
	}
	if machineKind != "" {
		event["run.machine_kind"] = machineKind
	}
	if vm != "" {
		event["run.vm"] = vm
	}
	if model != "" {
		event["run.model"] = model
	}
	if effort != "" {
		event["run.effort"] = effort
	}
	if attributes != "" {
		var values map[string]string
		if err := json.Unmarshal([]byte(attributes), &values); err != nil {
			return fmt.Errorf("read the Run's attributes: %w", err)
		}
		for k, v := range values {
			event["run.attributes."+k] = v
		}
	}
	if scheduleID != "" {
		event["schedule.fire_time"] = time.UnixMicro(firedAt.Int64).UTC().Format(time.RFC3339)
		event["schedule.created_by.id"] = scheduledByID
		event["schedule.created_by.name"] = scheduledByName
	}
	if _, ok := details["execution.id"]; ok && sessionID != "" {
		event["agent.session_id"] = sessionID
	}
	for k, v := range details {
		event[k] = v
	}
	event["run.started_by.kind"] = actorKind
	event["run.started_by.id"] = actorID
	event["run.started_by.name"] = actorName
	if err := countEvent(tx, at, runID, kind, event); err != nil {
		return err
	}
	if err := queueWriteBack(tx, at, runID, kind, details); err != nil {
		return err
	}
	if err := queueIssueComment(tx, at, runID, kind, details); err != nil {
		return err
	}
	body, err := addToOutbox(tx, event)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO run_events (run_id, seq, body) VALUES (?, ?, ?)`, runID, seq, body); err != nil {
		return fmt.Errorf("keep the run event: %w", err)
	}
	return nil
}

// addToOutbox gives the line as the outbox keeps it.
func addToOutbox(tx *sql.Tx, log map[string]any) ([]byte, error) {
	body, err := json.Marshal(log)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(`INSERT INTO outbox (body) VALUES (?)`, body)
	return body, err
}

func (s *store) commit(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	s.wakeSender()
	s.wakeWriteBack()
	s.wakeVMs()
	return nil
}

func (s *store) wakeSender() {
	select {
	case s.sendWake <- struct{}{}:
	default:
	}
}

func (s *store) addWarning(at time.Time, message string, attrs map[string]any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := addOwnLog(tx, at, "warn", message, attrs); err != nil {
		return err
	}
	return s.commit(tx)
}

func addOwnLog(tx *sql.Tx, at time.Time, level, message string, attrs map[string]any) error {
	log := map[string]any{"time": at.UTC().Format(time.RFC3339Nano), "level": level, "message": message}
	for k, v := range attrs {
		log[k] = v
	}
	_, err := addToOutbox(tx, log)
	return err
}

func (d *Dispatcher) warn(message string, args ...string) {
	attrs := map[string]any{}
	logArgs := make([]any, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		attrs[args[i]] = args[i+1]
		logArgs = append(logArgs, args[i], args[i+1])
	}
	d.log.Warn(message, logArgs...)
	if err := d.store.addWarning(d.now(), message, attrs); err != nil {
		d.log.Error("could not keep a warning for SolidTrace", "error", err)
	}
}

type starter struct {
	organization   organization
	kind, id, name string
	projects       []string
}

func (p person) starter() starter {
	return starter{organization: p.organization, kind: actorPerson, id: p.id, name: p.email}
}

func (s starter) warnArgs(slug string) []string {
	return []string{"organization", s.organization.slug, "factory.project", slug,
		"actor.kind", s.kind, "actor.id", s.id, "actor.name", s.name}
}

const (
	maxBatchLogs  = 500
	maxBatchBytes = 1 << 20
)

const (
	minEventRetry = 250 * time.Millisecond
	maxEventRetry = 30 * time.Second
)

func (s *store) outboxBatch() (body []byte, last int64, err error) {
	rows, err := s.db.Query(`SELECT id, body FROM outbox ORDER BY id LIMIT ?`, maxBatchLogs)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var buf bytes.Buffer
	for rows.Next() {
		var id int64
		var log []byte
		if err := rows.Scan(&id, &log); err != nil {
			return nil, 0, err
		}
		if buf.Len() > 0 && buf.Len()+len(log) > maxBatchBytes {
			break
		}
		if buf.Len() == 0 {
			buf.WriteByte('[')
		} else {
			buf.WriteByte(',')
		}
		buf.Write(log)
		last = id
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if buf.Len() == 0 {
		return nil, 0, nil
	}
	buf.WriteByte(']')
	return buf.Bytes(), last, nil
}

func (s *store) sent(last int64) error {
	_, err := s.db.Exec(`DELETE FROM outbox WHERE id <= ?`, last)
	return err
}

func (d *Dispatcher) sendLoop(ctx context.Context) {
	var wait time.Duration
	failing := false
	for {
		err := d.sendOutbox(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			if failing {
				d.log.Info("the run events are sent to SolidTrace again")
			}
			failing, wait = false, 0
			select {
			case <-ctx.Done():
				return
			case <-d.store.sendWake:
			}
			continue
		}
		if !failing {
			d.log.Warn("could not send the run events to SolidTrace: the Dispatcher keeps them and tries again",
				"error", err)
		}
		failing = true
		wait = min(max(2*wait, minEventRetry), d.eventRetry)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (d *Dispatcher) sendOutbox(ctx context.Context) error {
	for {
		body, last, err := d.store.outboxBatch()
		if err != nil || body == nil {
			return err
		}
		if err := d.sendBatch(ctx, body); err != nil {
			return err
		}
		if err := d.store.sent(last); err != nil {
			return err
		}
	}
}

func (d *Dispatcher) sendBatch(ctx context.Context, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.config.ingestURL()+runEventsPath,
		bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.config.SolidTraceToken)
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("SolidTrace answered %d: %s", resp.StatusCode, strings.TrimSpace(string(answer)))
	}
	var counts struct {
		Dropped int `json:"dropped"`
	}
	if json.Unmarshal(answer, &counts) == nil && counts.Dropped > 0 {
		d.log.Warn("SolidTrace dropped run events", "dropped", counts.Dropped)
	}
	return nil
}
