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
		got, err := readThroughNoAnswer(ctx, env, takeOverPoll, status.noAnswer, func() (dispatcherapi.Run, error) {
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

func blockLines(header string, rows []stepRow, currentMark string, columns int) []string {
	lines := []string{fitLine(header, columns)}
	width := stepWidth(rows)
	for _, r := range rows {
		mark := stepMarks[r.mark]
		if r.mark == stepCurrent {
			mark = currentMark
		}
		line := rowLine(r, mark, width)
		if r.note == "" || len([]rune(line)) < columns {
			lines = append(lines, fitLine(line, columns))
			continue
		}
		note := r.note
		r.note = ""
		lines = append(lines, fitLine(rowLine(r, mark, width), columns))
		lines = append(lines, wrapText(note, noteIndent, columns)...)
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

// Each line of the block is shorter than the terminal, because a line that
// the terminal wraps makes the redraw go up too few lines.
func fitLine(line string, columns int) string {
	runes := []rune(line)
	if len(runes) < columns {
		return line
	}
	return string(runes[:max(columns-2, 0)]) + "…"
}

const noteIndent = "      "

func wrapText(text, indent string, columns int) []string {
	room := columns - 1 - len(indent)
	if room < 1 {
		indent, room = "", max(columns-1, 1)
	}
	var lines []string
	var line []rune
	for _, word := range strings.Fields(text) {
		w := []rune(word)
		if len(line) > 0 && len(line)+1+len(w) <= room {
			line = append(append(line, ' '), w...)
			continue
		}
		if len(line) > 0 {
			lines = append(lines, indent+string(line))
		}
		for len(w) > room {
			lines = append(lines, indent+string(w[:room]))
			w = w[room:]
		}
		line = w
	}
	if len(line) > 0 {
		lines = append(lines, indent+string(line))
	}
	return lines
}

type startStatus struct {
	out      io.Writer
	size     func() TerminalSize
	now      func() time.Time
	header   string
	waitLine string
	run      dispatcherapi.Run
	steps    []dispatcherapi.RunStep

	// inLines stays set after the block did not fit the terminal once: a
	// redraw that goes up past the top of the screen puts a copy of the
	// block in the scrollback each time.
	inLines bool
	drawn   int
	frame   int

	printed         map[string]string
	printedFor      *time.Time
	printedNote     string
	headerPrinted   bool
	noAnswerPrinted bool

	waited bool
	reason string
}

func newStartStatus(env Env, run dispatcherapi.Run, waitLine string) *startStatus {
	header := "Run " + run.ID
	if run.Kind == dispatcherapi.RunEnvironment {
		header = "Dev environment " + run.ID + " on " + run.MachineKind
	}
	header += " (Ctrl-C stops the wait, not the " + wordsOf(run).runNoun + ")"
	return &startStatus{out: env.Stdout, size: env.StdoutSize, now: env.Now, header: header, waitLine: waitLine,
		run: run, printed: map[string]string{}, reason: run.Reason}
}

func (s *startStatus) show(run dispatcherapi.Run, done bool) {
	s.run, s.noAnswerPrinted = run, false
	if len(run.StartSteps) > 0 {
		s.steps = run.StartSteps
	}
	switch {
	case s.steps == nil:
		s.showWithNoSteps(run, done)
	case !s.draw(done, ""):
		s.printChanges(startRows(run, s.steps, s.now()))
	}
}

func (s *startStatus) noAnswer(read int) {
	warning := fmt.Sprintf("the Dispatcher does not answer (read %d of %d)", read, noAnswerReads)
	if s.steps != nil && s.draw(false, warning) || s.noAnswerPrinted {
		return
	}
	s.noAnswerPrinted = true
	fmt.Fprintf(s.out, "The Dispatcher does not answer. The CLI reads the Run again, %d times at most.\n",
		noAnswerReads-read)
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

func (s *startStatus) draw(done bool, warning string) bool {
	if s.size == nil || s.inLines {
		return false
	}
	size := s.size()
	currentMark := string(spinner[s.frame%len(spinner)])
	if done {
		currentMark = stepMarks[stepCurrent]
	}
	lines := blockLines(s.header, startRows(s.run, s.steps, s.now()), currentMark, size.Columns)
	if warning != "" {
		lines = append(lines, wrapText(warning, "  ", size.Columns)...)
	}
	if len(lines) >= size.Rows {
		s.inLines = true
		return false
	}
	var b strings.Builder
	if s.drawn > 0 {
		fmt.Fprintf(&b, cursorUp, s.drawn)
	}
	b.WriteString(clearToEnd)
	for _, line := range lines {
		b.WriteString(line + "\n")
	}
	io.WriteString(s.out, b.String())
	s.drawn, s.frame = len(lines), s.frame+1
	return true
}

func (s *startStatus) printChanges(rows []stepRow) {
	if !s.headerPrinted {
		s.headerPrinted = true
		fmt.Fprintln(s.out, s.header)
	}
	if queuedAt := s.queuedAt(); !sameTime(queuedAt, s.printedFor) {
		s.printed, s.printedFor, s.printedNote = map[string]string{}, queuedAt, ""
	}
	width := stepWidth(rows)
	for _, r := range rows {
		var line string
		switch {
		case r.mark == stepDone || r.mark == stepFailed:
			line = rowLine(r, stepMarks[r.mark], width)
		case r.mark == stepCurrent && r.note != "" && r.note != s.printedNote:
			r.took, s.printedNote = "", r.note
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
