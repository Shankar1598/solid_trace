package command

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/cli/internal/axi"
)

type runPick struct {
	verb        string
	usage       string
	noun, nouns string
	usable      func(dispatcherapi.Run) bool
	alwaysAsks  bool
}

func isEnvironment(r dispatcherapi.Run) bool { return r.Kind == dispatcherapi.RunEnvironment }

var (
	attachPick = runPick{verb: "attach", usage: "give one RUN_ID", noun: "Run with a terminal",
		nouns: "Runs with a terminal", usable: func(r dispatcherapi.Run) bool {
			return isEnvironment(r) || r.State == dispatcherapi.StateTakenOver
		}}
	stopPick = runPick{verb: "stop", usage: "give one RUN_ID", noun: "Run that you can stop",
		nouns: "Runs that you can stop", usable: func(r dispatcherapi.Run) bool { return !runEnded(r.State) },
		alwaysAsks: true}
	handBackPick = runPick{verb: "hand-back", usage: "give a RUN_ID, and a message if you have one",
		noun: "taken-over Run", nouns: "taken-over Runs", usable: func(r dispatcherapi.Run) bool {
			return !isEnvironment(r) && r.State == dispatcherapi.StateTakenOver
		}}
)

func runPickerHelp(p runPick, runs string) string {
	one := "    If you have one Run only, the command uses it.\n"
	if p.alwaysAsks {
		one = "    The command always asks, also when you have one Run only.\n"
	}
	return "    With no RUN_ID, it lists " + runs + ".\n" +
		"    On a terminal, select one with the arrow keys and Enter. Esc cancels.\n" +
		one +
		"    With no terminal, the command prints the list and asks for a RUN_ID.\n"
}

func environmentPick(verb string) runPick {
	return runPick{verb: verb, usage: "give one RUN_ID", noun: "dev environment", nouns: "dev environments",
		usable: isEnvironment}
}

func runIDOf(ctx context.Context, env Env, client *dispatcherapi.Client, positional []string,
	p runPick) (string, bool, int) {
	if len(positional) > 0 {
		if strings.TrimSpace(positional[0]) == "" {
			fmt.Fprintf(env.Stderr, "solidtrace %s: %s. The RUN_ID that you gave is empty.\n", p.verb, p.usage)
			return "", false, 2
		}
		return positional[0], true, 0
	}
	runs, err := client.ActiveRuns(ctx)
	if apiErr, ok := errors.AsType[*dispatcherapi.Error](err); ok && apiErr.Status == http.StatusNotFound {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %s. The Dispatcher is older than this CLI, and does not list your "+
			"Active Runs.\n", p.verb, p.usage)
		return "", false, 2
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", p.verb, err)
		return "", false, 1
	}
	var usable []dispatcherapi.Run
	for _, r := range runs {
		if p.usable(r) {
			usable = append(usable, r)
		}
	}
	if env.RawTerminal == nil {
		if len(usable) == 0 {
			fmt.Fprintf(env.Stderr, "solidtrace %s: %s. You have no %s.\n", p.verb, p.usage, p.nouns)
			return "", false, 2
		}
		fmt.Fprintf(env.Stderr, "solidtrace %s: %s. Your %s:\n", p.verb, p.usage, p.nouns)
		rows := make([][]string, len(usable))
		for i, r := range usable {
			rows[i] = []string{r.ID, r.State, r.Project, firstLine(r.Title, 60)}
		}
		axi.Table(env.Stderr, "runs", []string{"id", "state", "project", "title"}, rows)
		return "", false, 2
	}
	switch {
	case len(usable) == 0:
		fmt.Fprintf(env.Stderr, "solidtrace %s: you have no %s.\n", p.verb, p.nouns)
		return "", false, 1
	case len(usable) == 1 && !p.alwaysAsks:
		fmt.Fprintf(env.Stdout, "Your one %s: %s\n", p.noun, pickedLine(usable[0]))
		return usable[0].ID, true, 0
	}
	term, err := env.RawTerminal()
	if err != nil {
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", p.verb, err)
		return "", false, 1
	}
	size := TerminalSize{Columns: 80, Rows: 24}
	if env.StdoutSize != nil {
		size = env.StdoutSize()
	}
	i, selected, err := selectLine(term, "Select a "+p.noun+" (↑ ↓ and Enter, Esc cancels):", pickerLines(usable), size)
	if closeErr := term.Close(); err == nil {
		err = closeErr
	}
	switch {
	case err != nil:
		fmt.Fprintf(env.Stderr, "solidtrace %s: %v\n", p.verb, err)
		return "", false, 1
	case !selected:
		fmt.Fprintf(env.Stderr, "solidtrace %s: no Run selected.\n", p.verb)
		return "", false, 1
	}
	fmt.Fprintf(env.Stdout, "Selected %s\n", pickedLine(usable[i]))
	return usable[i].ID, true, 0
}

func pickedLine(r dispatcherapi.Run) string {
	return fmt.Sprintf("%s (%s, %s): %s", r.ID, r.State, r.Project, firstLine(r.Title, 60))
}

func pickerLines(runs []dispatcherapi.Run) []string {
	var idWidth, stateWidth, projectWidth int
	for _, r := range runs {
		idWidth, stateWidth, projectWidth = max(idWidth, len(r.ID)), max(stateWidth, len(r.State)),
			max(projectWidth, len(r.Project))
	}
	lines := make([]string, len(runs))
	for i, r := range runs {
		lines[i] = fmt.Sprintf("%-*s  %-*s  %-*s  %s", idWidth, r.ID, stateWidth, r.State, projectWidth, r.Project,
			firstLine(r.Title, 200))
	}
	return lines
}

type pickerKey int

const (
	keyUp pickerKey = iota
	keyDown
	keyEnter
	keyCancel
)

// keysOf reads the keys in b, the bytes that a terminal in raw mode sent.
// It gives back the start of a control sequence (Esc [ or Esc O) that b
// cuts, for the next read to complete. An Esc that does not start a
// control sequence is the Esc key. A lone Esc at the end of a full read is
// also given back: the terminal sent more bytes than the read took, and
// the next byte can complete an arrow key.
func keysOf(b []byte, full bool) ([]pickerKey, []byte) {
	var keys []pickerKey
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case 0x03:
			keys = append(keys, keyCancel)
		case '\r', '\n':
			keys = append(keys, keyEnter)
		case 0x1b:
			if i+1 == len(b) && full {
				return keys, b[i:]
			}
			if i+1 == len(b) || b[i+1] != '[' && b[i+1] != 'O' {
				keys = append(keys, keyCancel)
				continue
			}
			// The parameter and intermediate bytes of a control sequence,
			// then its final byte.
			end := i + 2
			for end < len(b) && b[end] >= 0x20 && b[end] < 0x40 {
				end++
			}
			if end == len(b) {
				return keys, b[i:]
			}
			switch b[end] {
			case 'A':
				keys = append(keys, keyUp)
			case 'B':
				keys = append(keys, keyDown)
			}
			i = end
		}
	}
	return keys, nil
}

func selectLine(term io.ReadWriter, title string, lines []string, size TerminalSize) (int, bool, error) {
	shown := min(len(lines), max(1, size.Rows-2))
	width := max(size.Columns-1, 10)
	cursor, top := 0, 0
	draw := func() {
		var b strings.Builder
		for i := top; i < top+shown; i++ {
			mark := "  "
			if i == cursor {
				mark = "> "
			}
			b.WriteString("\r\x1b[K" + mark + firstLine(lines[i], width-2) + "\r\n")
		}
		io.WriteString(term, b.String())
	}
	io.WriteString(term, firstLine(title, width)+"\r\n")
	draw()
	erase := func() { fmt.Fprintf(term, "\x1b[%dA\r\x1b[J", shown+1) }
	buf := make([]byte, 64)
	var cut []byte
	for {
		n, err := term.Read(buf)
		keys, rest := keysOf(append(cut, buf[:n]...), n == len(buf))
		cut = slices.Clone(rest)
		for _, k := range keys {
			switch k {
			case keyUp:
				cursor = max(cursor-1, 0)
			case keyDown:
				cursor = min(cursor+1, len(lines)-1)
			case keyEnter, keyCancel:
				erase()
				return cursor, k == keyEnter, nil
			}
		}
		if err != nil {
			erase()
			return 0, false, err
		}
		top = min(max(top, cursor-shown+1), cursor)
		fmt.Fprintf(term, "\x1b[%dA", shown)
		draw()
	}
}
