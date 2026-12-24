package review

import (
	"fmt"
	"slices"
	"strings"
)

// maxFact is the most characters of one text in PRFacts. The record has the
// whole text.
const maxFact = 240

var findingTypes = map[string]string{
	"acceptance":            "Acceptance",
	"security":              "Security",
	"ha-and-infrastructure": "HA and infrastructure",
	"tests":                 "Test",
	"code-quality":          "Code quality",
}

var categoryTypes = map[string]string{
	"spec":         "Spec",
	"security":     "Security",
	"availability": "HA and infrastructure",
	"test-gap":     "Test",
	"design":       "Code quality",
	"other":        "Code quality",
}

// findingType is the word that a PR body gives a finding. The reviewer that
// found it says it, and for the others, such as an adversary or a person, the
// category. An adversary proves each finding with a run, so it is a bug when
// its category is no other type.
func findingType(f RecordFinding) string {
	category := deref(f.Category)
	if t := findingTypes[f.FoundBy.Name]; t != "" && f.FoundBy.Kind == "reviewer" {
		return t
	}
	if f.FoundBy.Name == "bugs-and-spec" && category != "spec" {
		return "Bug"
	}
	if t := categoryTypes[category]; t != "" && !(t == "Code quality" && strings.HasPrefix(f.FoundBy.Name, "adversary-")) {
		return t
	}
	return "Bug"
}

// PRFacts gives, as text, the parts of the record that a PR body is written
// from. It leaves out the fixed and the trivial findings, and the decisions
// that a later one replaces. The decisions come last, and stop at limit
// characters of text.
func PRFacts(r Record, limit int) string {
	var out strings.Builder
	section := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(&out, "\n%s:\n", title)
			for _, l := range lines {
				fmt.Fprintf(&out, "- %s\n", l)
			}
		}
	}
	section("Tickets", ticketFacts(r))
	section("Acceptance criteria", criterionFacts(r))
	section("Changes", r.Story.Changes)
	for _, o := range []struct{ outcome, title string }{
		{"open", "Findings that are open, for the person"},
		{"deferred", "Deferred findings"},
		{"disputed", "Disputed findings"},
		{"ignored_by_person", "Findings that the person ignored"},
	} {
		section(o.title, findingFacts(r, o.outcome))
	}
	section("Confirmations not given", confirmationFacts(r))
	if head := securityHead(r); head != "" {
		section("Head of the last security review", []string{head})
	}
	section("Counts", []string{countFacts(r)})
	section("Decisions", decisionFacts(r, limit-len([]rune(out.String()))))
	return strings.TrimPrefix(out.String(), "\n")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func oneLine(s string) string { return cut(strings.Join(strings.Fields(s), " "), maxFact) }

func ticketFacts(r Record) []string {
	var lines []string
	for _, t := range r.Tickets {
		l := t.ID
		if t.URL != nil {
			l += " " + *t.URL
		}
		if t.Project != nil {
			l += " (project " + strings.TrimSpace(t.Project.Name+" "+deref(t.Project.URL)) + ")"
		}
		lines = append(lines, l+": "+oneLine(t.Title))
	}
	return lines
}

func criterionFacts(r Record) []string {
	var lines []string
	for _, c := range r.Acceptance {
		l := fmt.Sprintf("%s %s %s: %s", c.Ticket, c.ID, c.Status, oneLine(c.Text))
		for _, p := range []struct {
			name  string
			value *string
		}{{"test", c.Test}, {"live", c.Live}, {"why", c.Why}, {"finding", c.Finding}, {"decision", c.Decision}} {
			if v := oneLine(deref(p.value)); v != "" {
				l += "; " + p.name + ": " + v
			}
		}
		if len(c.Artifacts) > 0 {
			l += "; files: " + strings.Join(c.Artifacts, " ")
		}
		lines = append(lines, l)
	}
	return lines
}

func findingFacts(r Record, outcome string) []string {
	var lines []string
	for _, f := range r.Findings {
		if f.Outcome != outcome {
			continue
		}
		l := f.ID + " "
		if deref(f.Severity) == "high" {
			l += "high "
		}
		l += findingType(f)
		if from := foundIn(r, f); from != "" {
			l += " (" + from + ")"
		}
		l += ": " + oneLine(deref(f.Title))
		if why := lastWhy(f.Events); why != "" {
			l += "; why: " + oneLine(why)
		}
		lines = append(lines, l)
	}
	return lines
}

func foundIn(r Record, f RecordFinding) string {
	if f.Run == nil {
		return f.FoundBy.Kind
	}
	i := slices.IndexFunc(r.Reviews, func(rv RecordReview) bool { return rv.Run == *f.Run })
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(deref(r.Reviews[i].Skill) + " " + deref(r.Reviews[i].Step))
}

// lastWhy is the reason of the last decision. An earlier one is not true now.
func lastWhy(events []RecordEvent) string {
	why := ""
	for _, e := range events {
		if e.Type == "triage" {
			why = e.Why
		}
	}
	return why
}

func confirmationFacts(r Record) []string {
	var lines []string
	for _, c := range r.Confirmations {
		switch l := fmt.Sprintf("%s (%s): %s", c.ID, c.Reviewer, oneLine(c.Ask)); {
		case c.Given == nil:
			lines = append(lines, l+"; the record does not say if it was given")
		case !*c.Given:
			lines = append(lines, l)
		}
	}
	return lines
}

func securityHead(r Record) string {
	head := ""
	for _, rv := range r.Reviews {
		if deref(rv.Step) == "security" && rv.Head != nil {
			head = *rv.Head
		}
	}
	return head
}

func countFacts(r Record) string {
	n := map[string]int{}
	for _, f := range r.Findings {
		n[f.Outcome]++
	}
	return fmt.Sprintf("%d review runs, %d findings: %d fixed, %d open, %d deferred, %d disputed, %d ignored by the person, %d trivial",
		len(r.Reviews), len(r.Findings), n["fixed"], n["open"], n["deferred"], n["disputed"], n["ignored_by_person"], n["ignored_trivial"])
}

func decisionFacts(r Record, room int) []string {
	replaced := map[string]bool{}
	for _, d := range r.Decisions {
		if d.Supersedes != nil {
			replaced[*d.Supersedes] = true
		}
	}
	var lines []string
	left := 0
	for _, d := range r.Decisions {
		if replaced[d.ID] {
			continue
		}
		l := d.ID + " (" + d.By
		if d.About != nil {
			l += ", " + *d.About
		}
		l += "): " + oneLine(d.Decision)
		if d.FollowUp {
			l += " [follow-up]"
		}
		if len(d.Alternatives) > 0 {
			l += "; not: " + oneLine(strings.Join(d.Alternatives, "; "))
		}
		if d.Why != "" {
			l += "; why: " + oneLine(d.Why)
		}
		if room -= len([]rune(l)) + 3; room < 0 {
			left++
			continue
		}
		lines = append(lines, l)
	}
	if left > 0 {
		lines = append(lines, fmt.Sprintf("%d more decisions, in decisions of the record", left))
	}
	return lines
}
