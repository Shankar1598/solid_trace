package dispatcher

import "testing"

// F42: a spawn that ended does not hide a subagent that works after that end.
func TestASpawnThatEndedHidesNoSubagentThatWorksAfterThatEnd(t *testing.T) {
	cases := []struct {
		name   string
		events []subagentEvent
		rows   int
	}{
		{"a subagent that starts after a spawn that failed", []subagentEvent{
			spawned("toolu_1", "Find it", 0), subagentFailed("toolu_1", 1), subagentStarted("a-later", 100),
		}, 2},
		{"a subagent that is resumed after its Agent call failed", []subagentEvent{
			spawned("toolu_1", "Find it", 0), subagentStarted("a1", 1), subagentFailed("toolu_1", 50),
			subagentStarted("a1", 100),
		}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newStagesWorld(t, "r-1")
			w.sendSubagent(t, "e-r-1", c.events...)

			got := w.subagentsOf(t, "r-1")
			working := 0
			for _, s := range got {
				if s.Working {
					working++
				}
			}
			if len(got) != c.rows || working != 1 {
				t.Errorf("the subagents are\n%v\nwant %d rows, one of which works", got, c.rows)
			}
		})
	}
}
