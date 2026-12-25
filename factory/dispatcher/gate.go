package dispatcher

import (
	"fmt"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
)

const (
	maxUndecidedKept  = 100
	maxGateTitleRunes = 100
)

// gateItems lists what a gate on the PR misses at the pr call of row. review
// is nil when no record came with the call. reviewKept is false for a row from
// before the Dispatcher kept the review facts: nothing is known of its record.
func gateItems(row dispatcherapi.WouldRefuse, review *dispatcherapi.ReviewFacts, reviewKept bool) []dispatcherapi.GateItem {
	items := []dispatcherapi.GateItem{}
	miss := func(item, text, repair string) {
		items = append(items, dispatcherapi.GateItem{Item: item, Text: text, Repair: repair})
	}
	const makeRecord = "solidtrace review record start DIR, then solidtrace review record finish DIR, " +
		"and give --record DIR to solidtrace pr"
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
		if review.HeadCommit != row.HeadCommit {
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
	if row.NoCheckPassed {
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

func undecidedText(findings []dispatcherapi.UndecidedFinding) string {
	texts := make([]string, len(findings))
	for i, f := range findings {
		texts[i] = f.ID
		title := []rune(f.Title)
		if len(title) > maxGateTitleRunes {
			title = append(title[:maxGateTitleRunes], '…')
		}
		if len(title) > 0 {
			texts[i] += " (" + string(title) + ")"
		}
	}
	return strings.Join(texts, ", ")
}
