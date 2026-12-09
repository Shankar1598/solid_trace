package review

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type Record struct {
	Version       int                  `json:"version"`
	Sessions      []SessionTitle       `json:"sessions"`
	PR            *string              `json:"pr"`
	PRBody        string               `json:"pr_body,omitempty"`
	Round         int                  `json:"round"`
	NotesBy       *NotesBy             `json:"notes_by"`
	Story         Story                `json:"story"`
	Reviews       []RecordReview       `json:"reviews"`
	Findings      []RecordFinding      `json:"findings"`
	Confirmations []RecordConfirmation `json:"confirmations"`
	Tickets       []RecordTicket       `json:"tickets"`
	Acceptance    []RecordCriterion    `json:"acceptance"`
	Decisions     []RecordDecision     `json:"decisions"`
}

const recordVersion = 2

// ReadFinal decodes data as one review record of version 2, the record
// that open-pr and update-pr give to review final. A field that the record
// does not have, no sessions, no findings, a round below 1 or above
// 4294967295 (the uint32 that EventStore keeps), or a problem of its
// acceptance criteria or decisions (acceptanceProblems) is an error.
func ReadFinal(data []byte) (Record, error) {
	var v struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &v) == nil && v.Version != recordVersion {
		return Record{}, fmt.Errorf("version %d is not %d", v.Version, recordVersion)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Record
	if err := dec.Decode(&r); err != nil {
		if err == io.EOF {
			return Record{}, errors.New("no JSON")
		}
		return Record{}, fmt.Errorf("not a review record: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Record{}, errors.New("text after the record")
	}
	switch {
	case r.Sessions == nil:
		return Record{}, errors.New("no sessions")
	case r.Findings == nil:
		return Record{}, errors.New("no findings")
	case r.Round < 1:
		return Record{}, fmt.Errorf("round %d is not 1 or more", r.Round)
	case r.Round > math.MaxUint32:
		return Record{}, fmt.Errorf("round %d is more than %d", r.Round, uint32(math.MaxUint32))
	}
	if problems := acceptanceProblems(r.Acceptance, r.Decisions, recordState(r.Findings)); len(problems) > 0 {
		return Record{}, errors.New(strings.Join(problems, "\n"))
	}
	return r, nil
}

type NotesBy struct {
	Model  string  `json:"model"`
	Effort string  `json:"effort"`
	Plugin *string `json:"plugin"`
}

func ParseNotesBy(value string) (NotesBy, error) {
	f := strings.Fields(value)
	if len(f) != 2 || !slices.Contains(blockModels, f[0]) || !slices.Contains(blockEfforts, f[1]) {
		return NotesBy{}, fmt.Errorf("%q is not \"<model> <effort>\": the model is one of %s, and the effort one of %s",
			value, strings.Join(blockModels, ", "), strings.Join(blockEfforts, ", "))
	}
	return NotesBy{Model: f[0], Effort: f[1]}, nil
}

type Story struct {
	StartedFrom string   `json:"started_from"`
	Changes     []string `json:"changes"`
	Reviews     []string `json:"reviews"`
	AfterReview []string `json:"after_review"`
	Sessions    []string `json:"sessions"`
}

type RecordReview struct {
	Run       int             `json:"run"`
	BlockRun  *int            `json:"block_run"`
	Session   string          `json:"session"`
	Writer    string          `json:"writer"`
	Skill     *string         `json:"skill"`
	Trigger   *string         `json:"trigger"`
	Stage     *string         `json:"stage"`
	Step      *string         `json:"step"`
	Skipped   *string         `json:"skipped"`
	Start     string          `json:"start"`
	Base      *string         `json:"base"`
	Head      *string         `json:"head"`
	Plugin    *string         `json:"plugin"`
	Cost      *Cost           `json:"cost"`
	Reviewers json.RawMessage `json:"reviewers"`
	Verifier  json.RawMessage `json:"verifier"`
	Dropped   json.RawMessage `json:"dropped"`
}

type RecordFinding struct {
	ID         string        `json:"id"`
	BlockID    *string       `json:"block_id"`
	Run        *int          `json:"run"`
	AfterRun   *int          `json:"after_run,omitempty"`
	FoundBy    FoundBy       `json:"found_by"`
	Also       []string      `json:"also,omitempty"`
	Kind       *string       `json:"kind"`
	Severity   *string       `json:"severity"`
	Category   *string       `json:"category"`
	File       *string       `json:"file"`
	Line       *int          `json:"line"`
	Title      *string       `json:"title"`
	Scenario   *string       `json:"scenario"`
	Events     []RecordEvent `json:"events"`
	Outcome    string        `json:"outcome"`
	Confidence string        `json:"confidence"`
}

type FoundBy struct {
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	Access string `json:"access,omitempty"`
	Self   bool   `json:"self,omitempty"`
	Ref    string `json:"ref,omitempty"`
}

type RecordEvent struct {
	Type       string          `json:"type"`
	Run        *int            `json:"run,omitempty"`
	Decision   string          `json:"decision,omitempty"`
	Why        string          `json:"why,omitempty"`
	Tradeoffs  string          `json:"tradeoffs,omitempty"`
	ApprovedBy string          `json:"approved_by,omitempty"`
	Verdict    string          `json:"verdict,omitempty"`
	PushedBack *bool           `json:"pushed_back,omitempty"`
	Said       string          `json:"said,omitempty"`
	Asks       string          `json:"asks,omitempty"`
	Found      string          `json:"found,omitempty"`
	Changed    *[]string       `json:"changed,omitempty"`
	Files      *[]string       `json:"files,omitempty"`
	Commit     json.RawMessage `json:"commit,omitempty"`
	Source     string          `json:"source"`
	Evidence   []string        `json:"evidence"`
}

type RecordConfirmation struct {
	ID       string   `json:"id"`
	Run      int      `json:"run"`
	Reviewer string   `json:"reviewer"`
	Ask      string   `json:"ask"`
	Given    *bool    `json:"given"`
	Evidence []string `json:"evidence"`
}

type NotesError struct {
	Problems []string
}

func (e *NotesError) Error() string { return strings.Join(e.Problems, "\n") }

type RecordOptions struct {
	Notes   []byte
	NotesBy *NotesBy
	PR      *string
	PRBody  string
	Round   int
}

func BuildRecord(digestJSON []byte, opts RecordOptions) (Record, []string, error) {
	var d Digest
	if err := json.Unmarshal(digestJSON, &d); err != nil {
		return Record{}, nil, fmt.Errorf("digest: %w", err)
	}
	b := newRecordBuilder(d)
	b.r.PR, b.r.PRBody, b.r.Round = opts.PR, opts.PRBody, opts.Round
	b.build()
	if opts.Notes != nil {
		if problems := b.notes(opts.Notes); len(problems) > 0 {
			return Record{}, nil, &NotesError{Problems: problems}
		}
		if opts.NotesBy != nil {
			by := *opts.NotesBy
			by.Plugin = textOrNil(d.Plugin)
			b.r.NotesBy = &by
		}
	}
	b.finish()
	return b.r, b.warnings, nil
}

type recordBuilder struct {
	d        Digest
	r        Record
	warnings []string
	// seq is the place of each uuid in the digest.
	seq map[string]int
	// runs has the record's run of the latest block so far of each block
	// run, and members the finding of each block id in each run, refound
	// ones too.
	runs    map[runKey]int
	members map[memberKey]int
	// last is the latest finding of each block id of a writer, for refound.
	last map[writerID]int
	// noBlock are the runs that a review start with no block gave.
	noBlock map[int]bool
	// decisionAt is the record id of the latest decision of each block id
	// of a writer, tickets the place of each ticket id in the record, and
	// criteria the place of each criterion of a ticket.
	decisionAt map[writerID]string
	tickets    map[string]int
	criteria   map[criterionKey]int
}

type memberKey struct {
	run int
	id  string
}

type writerID struct {
	session, writer, id string
}

func newRecordBuilder(d Digest) *recordBuilder {
	b := &recordBuilder{
		d:       d,
		seq:     map[string]int{},
		runs:    map[runKey]int{},
		members: map[memberKey]int{},
		last:    map[writerID]int{},
		noBlock: map[int]bool{},

		decisionAt: map[writerID]string{},
		tickets:    map[string]int{},
		criteria:   map[criterionKey]int{},
	}
	for i, e := range d.Events {
		if _, ok := b.seq[e.UUID]; !ok {
			b.seq[e.UUID] = i
		}
	}
	sessions := d.Sessions
	if sessions == nil {
		sessions = []SessionTitle{}
	}
	b.r = Record{
		Version:  recordVersion,
		Sessions: sessions,
		Round:    1,
		Story:    Story{Changes: []string{}, Reviews: []string{}, AfterReview: []string{}, Sessions: []string{}},
		Reviews:  []RecordReview{}, Findings: []RecordFinding{}, Confirmations: []RecordConfirmation{},
		Tickets: []RecordTicket{}, Acceptance: []RecordCriterion{}, Decisions: []RecordDecision{},
	}
	return b
}

func (b *recordBuilder) warn(format string, args ...any) {
	b.warnings = append(b.warnings, fmt.Sprintf(format, args...))
}

type recordBlock struct {
	Run       *int            `json:"run"`
	Update    *int            `json:"update"`
	Skill     *string         `json:"skill"`
	Trigger   *string         `json:"trigger"`
	Stage     *string         `json:"stage"`
	Step      *string         `json:"step"`
	Skipped   *string         `json:"skipped"`
	Base      json.RawMessage `json:"base"`
	Head      json.RawMessage `json:"head"`
	Reviewers json.RawMessage `json:"reviewers"`
	Verifier  json.RawMessage `json:"verifier"`
	Dropped   json.RawMessage `json:"dropped"`
	Findings  []struct {
		ID       string             `json:"id"`
		Reviewer string             `json:"reviewer"`
		Kind     *string            `json:"kind"`
		Severity *string            `json:"severity"`
		Category *string            `json:"category"`
		File     *string            `json:"file"`
		Line     *int               `json:"line"`
		Title    *string            `json:"title"`
		Scenario *string            `json:"scenario"`
		Also     []string           `json:"also"`
		FoundBy  *FoundBy           `json:"found_by"`
		Events   []recordBlockEvent `json:"events"`
	} `json:"findings"`
	Confirmations []struct {
		ID       string `json:"id"`
		Reviewer string `json:"reviewer"`
		Ask      string `json:"ask"`
	} `json:"confirmations"`
	// An acceptance run has a ticket and criteria; a decision block has
	// only decisions.
	Ticket    *RecordTicket    `json:"ticket"`
	Criteria  []blockCriterion `json:"criteria"`
	Decisions []blockDecision  `json:"decisions"`
}

type recordBlockEvent struct {
	Type       string          `json:"type"`
	Decision   string          `json:"decision"`
	Why        string          `json:"why"`
	Tradeoffs  string          `json:"tradeoffs"`
	ApprovedBy string          `json:"approved_by"`
	Verdict    string          `json:"verdict"`
	PushedBack *bool           `json:"pushed_back"`
	Commit     json.RawMessage `json:"commit"`
	Files      []string        `json:"files"`
}

func blockEvent(be recordBlockEvent, uuid string) RecordEvent {
	ev := RecordEvent{Type: be.Type, Decision: be.Decision, Why: be.Why, Tradeoffs: be.Tradeoffs,
		ApprovedBy: be.ApprovedBy, Verdict: be.Verdict, Source: "block", Evidence: []string{uuid}}
	switch be.Type {
	case "verify":
		ev.PushedBack = boolPtr(be.PushedBack != nil && *be.PushedBack)
	case "fix":
		ev.Files, ev.Commit = filesOf(be.Files), nullIfEmpty(be.Commit)
	}
	return ev
}

func readBlock(raw json.RawMessage) recordBlock {
	var rb recordBlock
	_ = json.Unmarshal(raw, &rb)
	return rb
}

func (b *recordBuilder) build() {
	withBlock := b.startsWithBlock()
	for i, e := range b.d.Events {
		switch {
		case e.Kind == KindReviewStart && !withBlock[i]:
			run := b.newRun(RecordReview{Session: e.Session, Writer: "", Skill: textOrNil(e.Skill),
				Trigger: textOrNil(string(e.Trigger)), Start: e.UUID})
			b.noBlock[run] = true
		case e.Kind == KindFindings && e.Error != "":
			b.warn("the block %s cannot be read (%s): the record has none of its findings", e.UUID, e.Error)
		case e.Kind == KindFindings:
			rb := readBlock(e.Findings)
			switch {
			case isDecisionBlock(e.Findings):
				b.decisionBlock(e, rb)
			case rb.Update != nil:
				b.update(e, rb)
			default:
				b.runBlock(e, rb)
			}
		}
	}
	for _, e := range b.d.Events {
		for _, value := range e.ReviewFindings {
			b.trailer(e, value)
		}
	}
}

func (b *recordBuilder) startsWithBlock() map[int]bool {
	open := map[string]int{}
	marked := map[int]bool{}
	for i, e := range b.d.Events {
		switch {
		case e.Kind == KindReviewStart:
			open[e.Session] = i
		case e.Kind == KindFindings && e.Error == "":
			rb := readBlock(e.Findings)
			start, ok := open[e.Session]
			if !ok || rb.Update != nil || isDecisionBlock(e.Findings) {
				continue
			}
			skill := b.d.Events[start].Skill
			if rb.Skill == nil || *rb.Skill == skill[strings.LastIndex(skill, ":")+1:] {
				marked[start] = true
			}
		}
	}
	return marked
}

func (b *recordBuilder) newRun(rv RecordReview) int {
	rv.Run = len(b.r.Reviews) + 1
	b.r.Reviews = append(b.r.Reviews, rv)
	return rv.Run
}

func (b *recordBuilder) runBlock(e Entry, rb recordBlock) {
	run := b.newRun(RecordReview{BlockRun: rb.Run, Session: e.Session, Writer: e.Writer, Skill: rb.Skill,
		Trigger: rb.Trigger, Stage: rb.Stage, Step: rb.Step, Skipped: rb.Skipped, Start: e.UUID,
		Base: b.commit(e, "base", rb.Base), Head: b.commit(e, "head", rb.Head), Plugin: textOrNil(e.Plugin), Cost: e.Cost,
		Reviewers: nullIfEmpty(rb.Reviewers), Verifier: nullIfEmpty(rb.Verifier), Dropped: droppedList(rb.Dropped)})
	if rb.Run != nil {
		k := runKey{e.Session, e.Writer, *rb.Run}
		if _, ok := b.runs[k]; ok {
			b.warn("the block %s has the run %d of an earlier block of its writer: the update blocks and trailers after it name it", e.UUID, *rb.Run)
		}
		b.runs[k] = run
	}
	for _, bf := range rb.Findings {
		events := make([]RecordEvent, 0, len(bf.Events))
		refound := false
		for _, be := range bf.Events {
			ev := blockEvent(be, e.UUID)
			if be.Type == "refound" {
				refound = true
				ev.Run = intPtr(run)
			}
			events = append(events, ev)
		}
		owner := writerID{e.Session, e.Writer, bf.ID}
		if i, ok := b.last[owner]; ok && refound {
			b.r.Findings[i].Events = append(b.r.Findings[i].Events, events...)
			b.members[memberKey{run, bf.ID}] = i
			continue
		}
		by := FoundBy{Kind: "reviewer", Name: bf.Reviewer}
		if bf.FoundBy != nil {
			by = *bf.FoundBy
		}
		b.r.Findings = append(b.r.Findings, RecordFinding{
			ID: fmt.Sprintf("%d.%s", run, bf.ID), BlockID: textOrNil(bf.ID), Run: intPtr(run), FoundBy: by,
			Also: bf.Also, Kind: bf.Kind, Severity: bf.Severity, Category: bf.Category, File: bf.File,
			Line: bf.Line, Title: bf.Title, Scenario: bf.Scenario, Events: events,
		})
		i := len(b.r.Findings) - 1
		b.last[owner] = i
		b.members[memberKey{run, bf.ID}] = i
	}
	for _, c := range rb.Confirmations {
		b.r.Confirmations = append(b.r.Confirmations, RecordConfirmation{
			ID: fmt.Sprintf("%d.%s", run, c.ID), Run: run, Reviewer: c.Reviewer, Ask: c.Ask, Evidence: []string{},
		})
	}
	if rb.Ticket != nil {
		b.acceptanceRun(e, run, rb)
	}
}

var fullHash = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func (b *recordBuilder) commit(e Entry, field string, raw json.RawMessage) *string {
	var hash string
	if json.Unmarshal(raw, &hash) == nil && fullHash.MatchString(hash) {
		return &hash
	}
	value := string(raw)
	if len(raw) == 0 {
		value = "none"
	}
	b.warn("the block %s has the %s %s, which is not the full hash of a commit: the record gives null", e.UUID, field, value)
	return nil
}

func (b *recordBuilder) update(e Entry, rb recordBlock) {
	run, ok := b.runs[runKey{e.Session, e.Writer, *rb.Update}]
	if !ok {
		b.warn("the update block %s names run %d, and its session and writer have no block of that run", e.UUID, *rb.Update)
		return
	}
	for _, bf := range rb.Findings {
		i, ok := b.members[memberKey{run, bf.ID}]
		if !ok {
			b.warn("the update block %s names %s, which run %d does not have", e.UUID, bf.ID, run)
			continue
		}
		for _, be := range bf.Events {
			b.r.Findings[i].Events = append(b.r.Findings[i].Events, blockEvent(be, e.UUID))
		}
	}
}

func (b *recordBuilder) trailer(e Entry, value string) {
	blockRun, ids, err := ParseReviewFindings(value)
	if err != nil {
		b.warn("the commit %s: %v", e.UUID, err)
		return
	}
	at := b.seq[e.UUID]
	run := b.runAt(runKey{e.Session, e.Writer, blockRun}, at)
	if run == 0 {
		b.warn("the commit %s: %q names run %d, and its session has no block of that run before the commit", e.UUID, value, blockRun)
		return
	}
	for _, id := range ids {
		i, ok := b.members[memberKey{run, id}]
		if !ok {
			b.warn("the commit %s: %q names %s, which run %d does not have", e.UUID, value, id, run)
			continue
		}
		f := &b.r.Findings[i]
		placed := make([]placedEvent, len(f.Events))
		for j, ev := range f.Events {
			placed[j] = placedEvent{ev.Type, b.place(ev)}
		}
		if fixCovers(placed, at) {
			continue
		}
		f.Events = append(f.Events, RecordEvent{Type: "fix", Files: filesOf(nil), Commit: json.RawMessage("null"),
			Source: "record", Evidence: []string{e.UUID}})
	}
}

func (b *recordBuilder) runAt(k runKey, at int) int {
	run := 0
	for _, rv := range b.r.Reviews {
		if rv.BlockRun != nil && (runKey{rv.Session, rv.Writer, *rv.BlockRun}) == k && b.seq[rv.Start] < at {
			run = rv.Run
		}
	}
	return run
}

// finish puts the events of each finding in time order, by their first
// evidence, works out each outcome, and finishes the acceptance criteria
// and the decisions.
func (b *recordBuilder) finish() {
	for i := range b.r.Findings {
		f := &b.r.Findings[i]
		sort.SliceStable(f.Events, func(x, y int) bool { return b.place(f.Events[x]) < b.place(f.Events[y]) })
		f.Outcome = outcome(f.Events)
		if f.Confidence == "" {
			f.Confidence = "high"
		}
	}
	b.finishAcceptance()
}

func (b *recordBuilder) place(e RecordEvent) int {
	if len(e.Evidence) == 0 {
		return len(b.d.Events)
	}
	if s, ok := b.seq[e.Evidence[0]]; ok {
		return s
	}
	return len(b.d.Events)
}

func outcome(events []RecordEvent) string {
	types := make([]string, len(events))
	for i, e := range events {
		types[i] = e.Type
	}
	if fixAfterRefound(types) {
		return "fixed"
	}
	if slices.ContainsFunc(events, func(e RecordEvent) bool { return e.Type == "person" && e.Asks == "ignore" }) {
		return "ignored_by_person"
	}
	last, lastAt, pushedBack := "", -1, false
	for i, e := range events {
		if e.Type == "triage" {
			last, lastAt = e.Decision, i
		}
	}
	for _, e := range events[lastAt+1:] {
		pushedBack = pushedBack || e.Type == "verify" && e.PushedBack != nil && *e.PushedBack
	}
	personDefers := slices.ContainsFunc(events, func(e RecordEvent) bool { return e.Type == "person" && e.Asks == "defer" })
	switch {
	case last == "dispute" && !pushedBack:
		return "disputed"
	case last == "defer" || personDefers:
		return "deferred"
	case last == "trivial" && !pushedBack:
		return "ignored_trivial"
	}
	return "open"
}

func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func intPtr(i int) *int    { return &i }
func boolPtr(v bool) *bool { return &v }
func filesOf(files []string) *[]string {
	out := append([]string{}, files...)
	return &out
}

func droppedList(raw json.RawMessage) json.RawMessage {
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '[' {
		return raw
	}
	return json.RawMessage("null")
}

func nullIfEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
