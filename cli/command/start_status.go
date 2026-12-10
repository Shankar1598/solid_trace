package command

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// waitForStart reads the Run once a second until waitEnds gives true, and
// shows its start on stdout while it waits (startStatus). The first read is
// at once: the answer of a start has no start steps, and the person sees
// the start steps sooner.
func waitForStart(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	waitLine string, waitEnds func(dispatcherapi.Run) bool) (dispatcherapi.Run, error) {
	if waitEnds(run) {
		return run, nil
	}
	status := newStartStatus(env, run, waitLine)
	for read := 0; ; read++ {
		if read > 0 {
			if err := env.Sleep(ctx, takeOverPoll); err != nil {
				return run, err
			}
		}
		got, err := readThroughNoAnswer(ctx, env, takeOverPoll, func() (dispatcherapi.Run, error) {
			return client.Get(ctx, run.ID)
		})
		if err != nil {
			return run, err
		}
		run = got
		done := waitEnds(run)
		status.show(run, done)
		if done {
			return run, nil
		}
	}
}

// stepMark is the state of a row of the status block.
type stepMark int

const (
	stepDone stepMark = iota
	stepCurrent
	stepFailed
	stepNotReached
)

// stepRow is one row of the status block: a start step of the Run.
type stepRow struct {
	mark stepMark
	step string
	// took is the time of the step: for a done step, from the step before
	// it; for the current step, until now. "" when it is not known.
	took string
	// note is the Run's reason on the current step while the Run is
	// queued, and on a failed step.
	note string
}

// startRows gives the rows of the status block of run, from steps: the
// last start steps that the CLI got. An ended Run gives no steps, so the
// caller keeps the steps of an earlier read. Each step before the last
// step with a time is done, also when it has no time itself (a Run that
// started before the Dispatcher's upgrade). The step after it is current,
// or failed when the Run is no longer queued or taken over.
func startRows(run dispatcherapi.Run, steps []dispatcherapi.RunStep, now time.Time) []stepRow {
	currentIndex := 0
	for i, s := range steps {
		if s.At != nil {
			currentIndex = i + 1
		}
	}
	rows := make([]stepRow, len(steps))
	var last *time.Time
	for i, s := range steps {
		row := stepRow{step: s.Step, mark: stepNotReached}
		switch {
		case i < currentIndex:
			row.mark = stepDone
			if s.At != nil {
				row.took = stepTime(s.At, last)
				last = s.At
			}
		case i == currentIndex && startEnded(run):
			row.mark, row.note = stepFailed, run.Reason
			if row.note == "" {
				row.note = run.State
			}
		case i == currentIndex:
			row.mark = stepCurrent
			if last != nil {
				row.took = stepTime(&now, last)
			}
			if run.State == dispatcherapi.StateQueued {
				row.note = run.Reason
			}
		}
		row.note = strings.ReplaceAll(plainText(row.note), "\n", " ")
		rows[i] = row
	}
	return rows
}

// startEnded tells if the Run left its start: it is no longer queued or
// taken over, so its terminal does not come.
func startEnded(run dispatcherapi.Run) bool {
	return run.State != dispatcherapi.StateQueued && run.State != dispatcherapi.StateTakenOver
}

// stepTime is the time from since to at, as 0s, 59s, 1m 04s or 2h 05m.
// The first step, with no step before it, takes 0s. The Dispatcher's times
// and the clock of this computer can be in the wrong order: that is 0s
// too, never a negative time.
func stepTime(at, since *time.Time) string {
	var d time.Duration
	if since != nil {
		d = max(at.Sub(*since), 0)
	}
	s := int(d / time.Second)
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm", s/3600, s%3600/60)
}

var spinner = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// stepMarks are the marks of the rows. On a terminal, while the wait goes
// on, a frame of the spinner replaces the mark of the current step.
var stepMarks = map[stepMark]string{stepDone: "✓", stepCurrent: "…", stepFailed: "✗", stepNotReached: "·"}

// blockLines gives the lines of the status block: the header, then one
// line for each row. The current step has currentMark.
func blockLines(header string, rows []stepRow, currentMark string) []string {
	lines := []string{header}
	width := stepWidth(rows)
	for _, r := range rows {
		mark := stepMarks[r.mark]
		if r.mark == stepCurrent {
			mark = currentMark
		}
		lines = append(lines, rowLine(r, mark, width))
	}
	return lines
}

// stepWidth is the width of the longest step name, so that the times are
// in one column.
func stepWidth(rows []stepRow) int {
	width := 0
	for _, r := range rows {
		width = max(width, len([]rune(r.step)))
	}
	return width
}

func rowLine(r stepRow, mark string, width int) string {
	return strings.TrimRight(fmt.Sprintf("  %s %-*s %7s  %s", mark, width, r.step, r.took, r.note), " ")
}

// fitLine cuts a line to width-1 columns, so that it never wraps: a line
// that wraps would put the redraw's cursor on the wrong line.
func fitLine(line string, width int) string {
	runes := []rune(line)
	if len(runes) < width {
		return line
	}
	return string(runes[:max(width-2, 0)]) + "…"
}

// defaultWidth is the width of a terminal that does not give its width
// (Env.TerminalWidth gives 0).
const defaultWidth = 80

// startStatus shows a Run's start while the CLI waits for its terminal.
// When the Dispatcher gives start steps, it shows the status block: on a
// terminal, drawn again in place at each read; else one line for each
// change. When it gives none (a Dispatcher from before the start steps),
// it prints the wait line, and a line for each new reason of a queued Run.
type startStatus struct {
	out io.Writer
	// width is env.TerminalWidth: nil when stdout is not a terminal.
	width    func() int
	now      func() time.Time
	header   string
	waitLine string
	// steps are the last start steps that the CLI got.
	steps []dispatcherapi.RunStep

	// drawn is how many lines the last draw on a terminal wrote.
	drawn int
	frame int

	// printed is the last line printed for each step of the start whose
	// queued step is at printedFor, when stdout is not a terminal. After a
	// lost VM, the new start has a new queued time, and its steps print
	// again.
	printed       map[string]string
	printedFor    *time.Time
	headerPrinted bool

	// waited and reason are for a Dispatcher from before the start steps.
	waited bool
	reason string
}

func newStartStatus(env Env, run dispatcherapi.Run, waitLine string) *startStatus {
	header := "Run " + run.ID
	if run.Kind == dispatcherapi.RunEnvironment {
		header = "Dev environment " + run.ID + " on " + run.MachineKind
	}
	header += " (Ctrl-C stops the wait, not the " + wordsOf(run).runNoun + ")"
	return &startStatus{out: env.Stdout, width: env.TerminalWidth, now: env.Now, header: header,
		waitLine: waitLine, printed: map[string]string{}, reason: run.Reason}
}

// show shows the Run of a read. done is true at the last read of the wait.
func (s *startStatus) show(run dispatcherapi.Run, done bool) {
	if len(run.StartSteps) > 0 {
		s.steps = run.StartSteps
	}
	switch {
	case s.steps == nil:
		s.showWithNoSteps(run, done)
	case s.width != nil:
		s.draw(startRows(run, s.steps, s.now()), done)
	default:
		s.printChanges(startRows(run, s.steps, s.now()))
	}
}

func (s *startStatus) showWithNoSteps(run dispatcherapi.Run, done bool) {
	if done {
		return
	}
	if !s.waited {
		s.waited = true
		fmt.Fprintln(s.out, s.waitLine)
	}
	if run.State == dispatcherapi.StateQueued && run.Reason != s.reason {
		s.reason = run.Reason
		fmt.Fprintf(s.out, "The Run is queued (%s).\n", s.reason)
	}
}

// draw draws the block again in place: the cursor goes up to the start of
// the last draw, and the screen is cleared from there, so that no line of a
// longer earlier block stays. The current step has a frame of the spinner;
// at the last draw (done), the block stays on screen, so it has its still
// mark.
func (s *startStatus) draw(rows []stepRow, done bool) {
	width := s.width()
	if width <= 0 {
		width = defaultWidth
	}
	var b strings.Builder
	if s.drawn > 0 {
		fmt.Fprintf(&b, "\x1b[%dA", s.drawn)
	}
	b.WriteString("\r\x1b[J")
	currentMark := string(spinner[s.frame%len(spinner)])
	if done {
		currentMark = stepMarks[stepCurrent]
	}
	lines := blockLines(s.header, rows, currentMark)
	for _, line := range lines {
		b.WriteString(fitLine(line, width) + "\n")
	}
	io.WriteString(s.out, b.String())
	s.drawn, s.frame = len(lines), s.frame+1
}

// printChanges prints the header once, then a line for each step that the
// Run reached, for each new reason on the current step, and for a failed
// step. The current step's time is not printed: it changes at each read.
func (s *startStatus) printChanges(rows []stepRow) {
	if !s.headerPrinted {
		s.headerPrinted = true
		fmt.Fprintln(s.out, s.header)
	}
	if queuedAt := s.queuedAt(); !sameTime(queuedAt, s.printedFor) {
		s.printed, s.printedFor = map[string]string{}, queuedAt
	}
	width := stepWidth(rows)
	for _, r := range rows {
		var line string
		if r.mark == stepCurrent {
			r.took = ""
		}
		if r.mark == stepDone || r.mark == stepFailed || r.mark == stepCurrent && r.note != "" {
			line = rowLine(r, stepMarks[r.mark], width)
		}
		if line != "" && line != s.printed[r.step] {
			fmt.Fprintln(s.out, line)
		}
		s.printed[r.step] = line
	}
}

// queuedAt is the time of the queued step in the last start steps, or nil.
func (s *startStatus) queuedAt() *time.Time {
	for _, step := range s.steps {
		if step.Step == dispatcherapi.StepQueued {
			return step.At
		}
	}
	return nil
}

func sameTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}
