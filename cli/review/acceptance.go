package review

import (
	"fmt"
	"slices"
	"sort"
)

// RecordTicket is a tracker ticket that the work started from, as the
// newest acceptance run of the ticket read it.
type RecordTicket struct {
	Tracker string         `json:"tracker"`
	ID      string         `json:"id"`
	URL     *string        `json:"url"`
	Title   string         `json:"title"`
	Project *RecordProject `json:"project"`
}

// RecordProject is the tracker's project of a ticket.
type RecordProject struct {
	Name string  `json:"name"`
	URL  *string `json:"url"`
}

// RecordCriterion is one acceptance criterion of a ticket, with the result
// of the newest acceptance run that has it, and the older results in
// Earlier. Finding and Decision are record ids.
type RecordCriterion struct {
	Ticket    string         `json:"ticket"`
	ID        string         `json:"id"`
	Text      string         `json:"text"`
	Status    string         `json:"status"`
	Test      *string        `json:"test"`
	Live      *string        `json:"live"`
	Artifacts []string       `json:"artifacts"`
	Why       *string        `json:"why"`
	Finding   *string        `json:"finding"`
	Decision  *string        `json:"decision"`
	Run       int            `json:"run"`
	Evidence  []string       `json:"evidence"`
	Earlier   []RecordResult `json:"earlier"`
}

// RecordResult is an older result of an acceptance criterion. Text is the
// criterion's text then, when it is not its newest text.
type RecordResult struct {
	Status   string   `json:"status"`
	Run      int      `json:"run"`
	Text     *string  `json:"text,omitempty"`
	Finding  *string  `json:"finding,omitempty"`
	Evidence []string `json:"evidence"`
}

// RecordDecision is a build decision of the agent or the person. ID is
// D<n> for a decision of a block, in time order, and PD<n> for a decision
// of the person that the notes found. Supersedes is a record id.
type RecordDecision struct {
	ID           string   `json:"id"`
	BlockID      *string  `json:"block_id"`
	Session      string   `json:"session"`
	By           string   `json:"by"`
	About        *string  `json:"about"`
	Decision     string   `json:"decision"`
	Why          string   `json:"why"`
	Alternatives []string `json:"alternatives"`
	FollowUp     bool     `json:"follow_up"`
	Supersedes   *string  `json:"supersedes"`
	Source       string   `json:"source"`
	Evidence     []string `json:"evidence"`
}

// blockCriterion and blockDecision are the parts of a block that the record
// copies.
type blockCriterion struct {
	ID, Text, Status  string
	Test, Live, Why   *string
	Artifacts         []string
	Finding, Decision string
}

type blockDecision struct {
	ID           string   `json:"id"`
	By           string   `json:"by"`
	About        *string  `json:"about"`
	Decision     string   `json:"decision"`
	Why          string   `json:"why"`
	Alternatives []string `json:"alternatives"`
	FollowUp     bool     `json:"follow_up"`
	Supersedes   string   `json:"supersedes"`
}

type criterionKey struct {
	ticket, id string
}

// decisionBlock adds the decisions of a block, each with the next record
// id. A block's ids count in its transcript, so a supersedes names the
// latest decision of that id before it in the same transcript.
func (b *recordBuilder) decisionBlock(e Entry, rb recordBlock) {
	for _, d := range rb.Decisions {
		rd := RecordDecision{ID: fmt.Sprintf("D%d", len(b.r.Decisions)+1), BlockID: textOrNil(d.ID), Session: e.Session,
			By: d.By, About: d.About, Decision: d.Decision, Why: d.Why, Alternatives: append([]string{}, d.Alternatives...),
			FollowUp: d.FollowUp, Source: "block", Evidence: []string{e.UUID}}
		if d.Supersedes != "" {
			if rd.Supersedes = b.decisionRef(e, d.Supersedes); rd.Supersedes == nil {
				b.warn("the decision %s of the block %s supersedes %s, which its transcript has not decided before", d.ID, e.UUID, d.Supersedes)
			}
		}
		b.decisionAt[writerID{e.Session, e.Writer, d.ID}] = rd.ID
		b.r.Decisions = append(b.r.Decisions, rd)
	}
}

// decisionRef is the record id of the latest decision id of the block e's
// transcript, else of its session's main transcript, or nil for none.
func (b *recordBuilder) decisionRef(e Entry, id string) *string {
	for _, writer := range []string{e.Writer, ""} {
		if rid, ok := b.decisionAt[writerID{e.Session, writer, id}]; ok {
			return &rid
		}
	}
	return nil
}

// acceptanceRun keeps the ticket of an acceptance run and the result of
// each criterion, which becomes the criterion's newest result.
func (b *recordBuilder) acceptanceRun(e Entry, run int, rb recordBlock) {
	t := *rb.Ticket
	if i, ok := b.tickets[t.ID]; ok {
		b.r.Tickets[i] = t
	} else {
		b.tickets[t.ID] = len(b.r.Tickets)
		b.r.Tickets = append(b.r.Tickets, t)
	}
	for _, c := range rb.Criteria {
		rc := RecordCriterion{Ticket: t.ID, ID: c.ID, Text: c.Text, Status: c.Status, Test: c.Test, Live: c.Live,
			Artifacts: append([]string{}, c.Artifacts...), Why: c.Why, Run: run, Evidence: []string{e.UUID}, Earlier: []RecordResult{}}
		if c.Finding != "" {
			if i, ok := b.members[memberKey{run, c.Finding}]; ok {
				rc.Finding = &b.r.Findings[i].ID
			} else {
				b.warn("%s of %s in the block %s names %s, which the block does not have", c.ID, t.ID, e.UUID, c.Finding)
			}
		}
		if c.Decision != "" {
			if rc.Decision = b.decisionRef(e, c.Decision); rc.Decision == nil {
				b.warn("%s of %s in the block %s is moved by %s, which its transcript has not decided before", c.ID, t.ID, e.UUID, c.Decision)
			}
		}
		k := criterionKey{t.ID, c.ID}
		i, ok := b.criteria[k]
		if !ok {
			b.criteria[k] = len(b.r.Acceptance)
			b.r.Acceptance = append(b.r.Acceptance, rc)
			continue
		}
		old := b.r.Acceptance[i]
		rc.Earlier = append(old.Earlier, RecordResult{Status: old.Status, Run: old.Run, Text: &old.Text, Finding: old.Finding, Evidence: old.Evidence})
		b.r.Acceptance[i] = rc
	}
}

// finishAcceptance keeps the text of an older result only when it is not
// the newest text, and puts the decisions in time order.
func (b *recordBuilder) finishAcceptance() {
	for i := range b.r.Acceptance {
		c := &b.r.Acceptance[i]
		for j := range c.Earlier {
			if r := &c.Earlier[j]; r.Text != nil && *r.Text == c.Text {
				r.Text = nil
			}
		}
	}
	sort.SliceStable(b.r.Decisions, func(x, y int) bool {
		return b.firstPlace(b.r.Decisions[x].Evidence) < b.firstPlace(b.r.Decisions[y].Evidence)
	})
}

func (b *recordBuilder) firstPlace(evidence []string) int {
	return b.place(RecordEvent{Evidence: evidence})
}

// acceptanceProblems are the problems of a record's acceptance criteria
// and decisions that the record alone shows, for review check and review
// final. state gives the outcome and the last triage decision of a
// finding.
func acceptanceProblems(acceptance []RecordCriterion, decisions []RecordDecision, state func(id string) (outcome, decision string, ok bool)) []string {
	var problems []string
	ids := map[string]bool{}
	for _, d := range decisions {
		if d.Supersedes != nil && !ids[*d.Supersedes] {
			problems = append(problems, fmt.Sprintf("the decision %s supersedes %s, which is not an earlier decision of the record", d.ID, *d.Supersedes))
		}
		ids[d.ID] = true
	}
	for _, c := range acceptance {
		name := c.ID + " of " + c.Ticket
		switch c.Status {
		case "moved":
			if c.Decision == nil || !ids[*c.Decision] {
				problems = append(problems, fmt.Sprintf("%s is moved, and its decision is not in the record", name))
			}
		case "not_proved":
			if c.Finding == nil {
				problems = append(problems, fmt.Sprintf("%s is not proved, and names no finding", name))
				continue
			}
			outcome, decision, ok := state(*c.Finding)
			switch {
			case ok && (outcome == "fixed" || decision == "fix"):
				problems = append(problems, fmt.Sprintf("%s is not proved: check it again after the fix", name))
			case !ok || outcome != "open" || decision != "ask":
				problems = append(problems, fmt.Sprintf("%s is not proved, and its finding %s is not open with the decision ask", name, *c.Finding))
			}
		}
	}
	return problems
}

// lastDecision is the decision of the last triage event of events.
func lastDecision[E any](events []E, triage func(E) (string, bool)) string {
	last := ""
	for _, e := range events {
		if d, ok := triage(e); ok {
			last = d
		}
	}
	return last
}

// recordState is the state function of acceptanceProblems for a Record.
func recordState(findings []RecordFinding) func(string) (string, string, bool) {
	return func(id string) (string, string, bool) {
		i := slices.IndexFunc(findings, func(f RecordFinding) bool { return f.ID == id })
		if i < 0 {
			return "", "", false
		}
		f := findings[i]
		return f.Outcome, lastDecision(f.Events, func(e RecordEvent) (string, bool) { return e.Decision, e.Type == "triage" }), true
	}
}
