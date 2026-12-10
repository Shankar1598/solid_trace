package command

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

func waitForStart(ctx context.Context, env Env, client *dispatcherapi.Client, run dispatcherapi.Run,
	waitLine string, waitEnds func(dispatcherapi.Run) bool) (dispatcherapi.Run, error) {
	if waitEnds(run) {
		return run, nil
	}
	status := newStartStatus(env, run, waitLine)
	for {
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
		if err := env.Sleep(ctx, takeOverPoll); err != nil {
			return run, err
		}
	}
}

type stepMark int

const (
	stepDone stepMark = iota
	stepCurrent
	stepFailed
	stepNotReached
)

type stepRow struct {
	mark stepMark
	step string
	took string
	note string
}

func startRows(run dispatcherapi.Run, steps []dispatcherapi.RunStep, now time.Time) []stepRow {
	currentIndex := stepAfterLastReached(steps)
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

func stepAfterLastReached(steps []dispatcherapi.RunStep) int {
	next := 0
	for i, s := range steps {
		if s.At != nil {
			next = i + 1
		}
	}
	return next
}

const (
	cursorUp   = "\x1b[%dA"
	clearToEnd = "\r\x1b[J"
)

func startEnded(run dispatcherapi.Run) bool {
	return run.State != dispatcherapi.StateQueued && run.State != dispatcherapi.StateTakenOver
}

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

var stepMarks = map[stepMark]string{stepDone: "✓", stepCurrent: "…", stepFailed: "✗", stepNotReached: "·"}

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

func fitLine(line string, width int) string {
	runes := []rune(line)
	if len(runes) < width {
		return line
	}
	return string(runes[:max(width-2, 0)]) + "…"
}

const defaultWidth = 80

type startStatus struct {
	out      io.Writer
	width    func() int
	now      func() time.Time
	header   string
	waitLine string
	steps    []dispatcherapi.RunStep

	drawn int
	frame int

	printed       map[string]string
	printedFor    *time.Time
	headerPrinted bool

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

func (s *startStatus) draw(rows []stepRow, done bool) {
	width := s.width()
	if width <= 0 {
		width = defaultWidth
	}
	var b strings.Builder
	if s.drawn > 0 {
		fmt.Fprintf(&b, cursorUp, s.drawn)
	}
	b.WriteString(clearToEnd)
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
