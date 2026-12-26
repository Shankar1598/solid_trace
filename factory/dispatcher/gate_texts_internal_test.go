package dispatcher

import (
	"strings"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

func TestTheWouldRefuseRowSaysWhatIsMissingInEachText(t *testing.T) {
	const (
		pushed = "89abcdef0123456789abcdef0123456789abcdef"
		other  = gateOtherCommit
	)
	row := dispatcherapi.WouldRefuse{HeadCommit: pushed, NoCheckPassed: true}
	for _, c := range []struct {
		name   string
		review *dispatcherapi.ReviewFacts
		item   string
		parts  []string
	}{
		{name: "no record", item: dispatcherapi.GateNoRecord, parts: []string{"no Review record came"}},
		{name: "no review run", review: &dispatcherapi.ReviewFacts{HeadCommit: pushed}, item: dispatcherapi.GateNoReview,
			parts: []string{"no review run"}},
		{name: "a record of another commit", review: &dispatcherapi.ReviewFacts{HeadCommit: other, Runs: 1},
			item: dispatcherapi.GateRecordCommit, parts: []string{"of commit " + other, "pushed commit is " + pushed}},
		{name: "a record with no head commit", review: &dispatcherapi.ReviewFacts{Runs: 1},
			item: dispatcherapi.GateRecordCommit, parts: []string{"has no head commit"}},
		{name: "no check", review: &dispatcherapi.ReviewFacts{HeadCommit: pushed, Runs: 1}, item: dispatcherapi.GateNoCheck,
			parts: []string{"no clean check passed", pushed}},
	} {
		t.Run(c.name, func(t *testing.T) {
			texts := map[string]string{}
			for _, m := range gateItems(row, c.review, true) {
				texts[m.Item] = m.Text
			}

			for _, part := range c.parts {
				if !strings.Contains(texts[c.item], part) {
					t.Errorf("the text of %s is %q, want it to have %q", c.item, texts[c.item], part)
				}
			}
		})
	}
}
