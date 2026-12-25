package dispatcher

import (
	"fmt"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	maxUndecidedKept   = 100
	maxHeadKeptRunes   = 64
	maxIDKeptRunes     = 100
	maxTitleKeptRunes  = 200
	maxShownTitleRunes = 100
)

// cutReview limits what a row keeps of the facts that an agent sent. It cuts
// and never refuses: after a 400 the wrapper sends the call with no facts.
func cutReview(review *dispatcherapi.ReviewFacts) {
	first := func(s string, most int) string {
		r := []rune(s)
		return string(r[:min(len(r), most)])
	}
	review.HeadCommit = first(review.HeadCommit, maxHeadKeptRunes)
	review.Undecided = review.Undecided[:min(len(review.Undecided), maxUndecidedKept)]
	for i, f := range review.Undecided {
		review.Undecided[i] = dispatcherapi.UndecidedFinding{ID: first(f.ID, maxIDKeptRunes),
			Title: first(f.Title, maxTitleKeptRunes)}
	}
}

// reviewKept is false for a row from before the Dispatcher kept the review
// facts. A nil review with reviewKept true means that no record came.
func gateItems(row dispatcherapi.WouldRefuse, review *dispatcherapi.ReviewFacts, reviewKept bool) []dispatcherapi.GateItem {
	items := []dispatcherapi.GateItem{}
	miss := func(item, text, repair string) {
		items = append(items, dispatcherapi.GateItem{Item: item, Text: text, Repair: repair})
	}
	const makeRecord = "solidtrace review record start DIR, then solidtrace review record finish DIR, " +
		"and give --record DIR to solidtrace pr"
	// A check and a record are of a commit: with none, only no_head says so.
	hasHead := row.HeadCommit != ""
	if !hasHead {
		miss(dispatcherapi.GateNoHead, "the pr call has no head commit: the agent VM image is older than the PR gate",
			"bake the agent VM image again")
	}
	switch {
	case !reviewKept:
	case review == nil:
		miss(dispatcherapi.GateNoRecord, "no Review record came with the call",
			"run "+makeRecord+". If you gave --record, the agent VM image is too old and drops it: bake the image again")
	default:
		if review.Runs == 0 {
			miss(dispatcherapi.GateNoReview, "the Review record has no review run that was not skipped",
				"run a review, such as solidtrace:code-review, then make the Review record again")
		}
		if hasHead && review.HeadCommit != row.HeadCommit {
			text := "the Review record has no head commit"
			if review.HeadCommit != "" {
				text = fmt.Sprintf("the Review record is of commit %s, and the pushed commit is %s", review.HeadCommit,
					row.HeadCommit)
			}
			miss(dispatcherapi.GateRecordCommit, text, "at the pushed commit, run "+makeRecord)
		}
		if len(review.Undecided) > 0 {
			miss(dispatcherapi.GateUndecided, "findings are not decided: "+undecidedText(review.Undecided),
				"decide each one with solidtrace review block, or record its fix with solidtrace review fixed, "+
					"then make the Review record again")
		}
	}
	if hasHead && row.NoCheckPassed {
		miss(dispatcherapi.GateNoCheck, "no clean check passed at commit "+row.HeadCommit,
			"commit your work, then run solidtrace check COMMAND with a clean work tree")
	}
	if len(row.OpenTickets) > 0 {
		tickets := make([]string, len(row.OpenTickets))
		for i, t := range row.OpenTickets {
			tickets[i] = fmt.Sprintf("%s (%s)", t.ID, t.Stage)
		}
		miss(dispatcherapi.GateOpenTickets, "Build tickets are not done or dropped: "+strings.Join(tickets, ", "),
			"end or drop each one with solidtrace ticket ID EVENT")
	}
	return items
}

// The item at the start of each line is stable: open-pr counts it.
func refusalText(project string, missing []dispatcherapi.GateItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "the PR gate of the Project %s refused this call, so no PR opened. The branch is pushed. "+
		"Do each repair, then run the same solidtrace pr call again.", project)
	for _, m := range missing {
		fmt.Fprintf(&b, "\n- %s: %s. Repair: %s", m.Item, m.Text, m.Repair)
	}
	return b.String()
}

func undecidedText(findings []dispatcherapi.UndecidedFinding) string {
	texts := make([]string, len(findings))
	for i, f := range findings {
		texts[i] = f.ID
		if title := shorten(f.Title, maxShownTitleRunes); title != "" {
			texts[i] += " (" + title + ")"
		}
	}
	return strings.Join(texts, ", ")
}
