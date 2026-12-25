package review

import "github.com/solidtrace/cli/dispatcherapi"

const maxSentTitleRunes = 200

// GateFacts gives what a gate on the PR needs of the record, and no other
// part of it. A finding is undecided when its outcome is open and its last
// decision is not ask.
func GateFacts(r Record) dispatcherapi.ReviewFacts {
	facts := dispatcherapi.ReviewFacts{HeadCommit: r.Head, Undecided: []dispatcherapi.UndecidedFinding{}}
	for _, rv := range r.Reviews {
		if rv.Skipped == nil {
			facts.Runs++
		}
	}
	for _, f := range r.Findings {
		decision := lastDecision(f.Events, func(e RecordEvent) (string, bool) { return e.Decision, e.Type == "triage" })
		if f.Outcome == "open" && decision != "ask" {
			facts.Undecided = append(facts.Undecided, dispatcherapi.UndecidedFinding{ID: f.ID,
				Title: cut(collapse(deref(f.Title)), maxSentTitleRunes)})
		}
	}
	return facts
}
