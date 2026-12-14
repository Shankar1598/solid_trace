package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/command"
	"github.com/solidtrace/cli/credentials"
	"github.com/solidtrace/cli/dispatcherapi"
)

type keyTerminal struct {
	keys   []string
	err    error
	screen strings.Builder
	closed bool
}

func (f *keyTerminal) Read(p []byte) (int, error) {
	if len(f.keys) == 0 {
		if f.err != nil {
			return 0, f.err
		}
		return 0, io.EOF
	}
	n := copy(p, f.keys[0])
	f.keys = f.keys[1:]
	return n, nil
}

func (f *keyTerminal) Write(p []byte) (int, error) { return f.screen.Write(p) }

func (f *keyTerminal) Close() error {
	f.closed = true
	return nil
}

const (
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyEnter = "\r"
	keyEsc   = "\x1b"
	keyCtrlC = "\x03"
)

type picker struct {
	active       []dispatcherapi.Run
	activeStatus int
	keys         []string
	readErr      error
	rawErr       error
	rows         int
}

type pickResult struct {
	code           int
	stdout, stderr string
	calls          []string
	bodies         []string
	terminal       *keyTerminal
}

func (p picker) run(t *testing.T, args ...string) pickResult {
	t.Helper()
	var mu sync.Mutex
	var result pickResult
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, dispatcherapi.Path)
		if path == "/active-runs" {
			if p.activeStatus != 0 {
				http.Error(w, `{"error":"the store is down"}`, p.activeStatus)
				return
			}
			if p.active == nil {
				http.NotFound(w, r)
				return
			}
			listed := slices.Clone(p.active)
			for i := range listed {
				listed[i].Executions, listed[i].StartSteps = nil, nil
			}
			json.NewEncoder(w).Encode(dispatcherapi.Runs{Runs: listed})
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		result.calls = append(result.calls, r.Method+" "+path)
		if len(body) > 0 {
			result.bodies = append(result.bodies, strings.TrimSpace(string(body)))
		}
		mu.Unlock()
		id, _, _ := strings.Cut(strings.TrimPrefix(path, "/runs/"), "/")
		i := slices.IndexFunc(p.active, func(r dispatcherapi.Run) bool { return r.ID == id })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(p.active[i])
	}))
	t.Cleanup(dispatcher.Close)
	config := t.TempDir()
	if err := (credentials.Store{Dir: config}).Save(credentials.Credentials{InstanceURL: "https://console.example.com",
		AccessToken: "access", AccessTokenExpiresAt: time.Now().Add(time.Hour), RefreshToken: "refresh"}); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	env := command.Env{Stdout: &stdout, Stderr: &stderr, ConfigDir: config, HTTP: dispatcher.Client(), Now: time.Now,
		Sleep: noWait}
	if p.keys != nil {
		result.terminal = &keyTerminal{keys: p.keys, err: p.readErr}
		env.RawTerminal = func() (io.ReadWriteCloser, error) {
			if p.rawErr != nil {
				return nil, p.rawErr
			}
			return result.terminal, nil
		}
		if p.rows > 0 {
			env.StdoutSize = func() command.TerminalSize { return command.TerminalSize{Columns: 80, Rows: p.rows} }
		}
	}
	result.code = command.Run(context.Background(), append(args, "--dispatcher", dispatcher.URL), env)
	result.stdout, result.stderr = stdout.String(), stderr.String()
	return result
}

func activeRun(id, state, title string) dispatcherapi.Run {
	return dispatcherapi.Run{ID: id, State: state, Project: "shop", Title: title, Kind: dispatcherapi.RunTask}
}

func devEnvironment(id string) dispatcherapi.Run {
	r := activeRun(id, dispatcherapi.StateTakenOver, "Dev environment on dev-us-east1 from main")
	r.Kind = dispatcherapi.RunEnvironment
	return r
}

var personsRuns = []dispatcherapi.Run{
	activeRun("r1", dispatcherapi.StateRunning, "Fix the cart"),
	activeRun("r2", dispatcherapi.StateDone, "Fix the tax\nwith its PR open"),
	activeRun("r3", dispatcherapi.StateTakenOver, "Fix the tax"),
	devEnvironment("e1"),
}

func TestThePickerSelectsTheRunWithTheArrowKeysAndEnter(t *testing.T) {
	got := picker{active: personsRuns, keys: []string{keyDown, keyDown, keyDown, keyUp, keyEnter}}.run(t, "stop")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r3/stop"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the stop of r3", got.code, got.calls, got.stderr)
	}
	first := "Select a Run that you can stop (↑ ↓ and Enter, Esc cancels):\r\n" +
		"\r\x1b[K> r1  running     shop  Fix the cart\r\n" +
		"\r\x1b[K  r3  taken_over  shop  Fix the tax\r\n" +
		"\r\x1b[K  e1  taken_over  shop  Dev environment on dev-us-east1 from main\r\n"
	if !strings.HasPrefix(got.terminal.screen.String(), first) {
		t.Errorf("the first screen:\n%q\nwant:\n%q", got.terminal.screen.String(), first)
	}
	if !strings.HasSuffix(got.terminal.screen.String(), "\x1b[4A\r\x1b[J") || !got.terminal.closed {
		t.Errorf("the picker did not erase its lines and restore the terminal: closed %v, screen %q",
			got.terminal.closed, got.terminal.screen.String())
	}
	if !strings.HasPrefix(got.stdout, "Selected r3 (taken_over, shop): Fix the tax\nRun r3 is stopped.") {
		t.Errorf("stdout:\n%s", got.stdout)
	}
}

func TestThePickerScrollsAListLongerThanTheTerminal(t *testing.T) {
	keys := []string{keyDown, "\x1bOB", "\x1b[1;2B", keyEnter}
	got := picker{active: personsRuns, keys: keys, rows: 4}.run(t, "stop")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/e1/stop"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the stop of e1", got.code, got.calls, got.stderr)
	}
	last := "\x1b[2A\r\x1b[K  r3  taken_over  shop  Fix the tax\r\n" +
		"\r\x1b[K> e1  taken_over  shop  Dev environment on dev-us-east1 from main\r\n"
	if !strings.Contains(got.terminal.screen.String(), last) {
		t.Errorf("the screen:\n%q\nwant a last frame of two lines with e1 selected:\n%q", got.terminal.screen.String(),
			last)
	}
}

func TestEscOrCtrlCInThePickerCancelsTheCommand(t *testing.T) {
	for _, key := range []string{keyEsc, keyCtrlC} {
		got := picker{active: personsRuns, keys: []string{keyDown, key}}.run(t, "stop")
		if got.code != 1 || len(got.calls) != 0 || got.stderr != "solidtrace stop: no Run selected.\n" ||
			!got.terminal.closed {
			t.Errorf("%q: exit %d, calls %q, stderr %q, terminal closed %v; want 1, no call and no Run selected",
				key, got.code, got.calls, got.stderr, got.terminal.closed)
		}
	}
}

func TestThePickerUsesTheOneRunThatTheCommandCanUseAndSaysWhich(t *testing.T) {
	got := picker{active: personsRuns, keys: []string{}}.run(t, "env", "shell")

	if got.code != 0 || !slices.Equal(got.calls, []string{"GET /runs/e1"}) || got.terminal.screen.Len() != 0 {
		t.Fatalf("exit %d, calls %q, screen %q, stderr %q; want the read of e1 and no picker", got.code, got.calls,
			got.terminal.screen.String(), got.stderr)
	}
	if want := "Your one dev environment: e1 (taken_over, shop): Dev environment on dev-us-east1 from main\n"; !strings.
		HasPrefix(got.stdout, want) {
		t.Errorf("stdout:\n%s\nwant the start:\n%s", got.stdout, want)
	}

	got = picker{active: personsRuns, keys: []string{}}.run(t, "hand-back")
	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r3/hand-back"}) ||
		!strings.HasPrefix(got.stdout, "Your one taken-over Run: r3 ") {
		t.Errorf("hand-back: exit %d, calls %q, stdout %q, stderr %q", got.code, got.calls, got.stdout, got.stderr)
	}
}

func TestThePickerSaysWhenThePersonHasNoRunThatTheCommandCanUse(t *testing.T) {
	got := picker{active: personsRuns[:2], keys: []string{}}.run(t, "attach")

	if got.code != 1 || len(got.calls) != 0 || got.stderr != "solidtrace attach: you have no Runs with a terminal.\n" {
		t.Errorf("exit %d, calls %q, stderr %q", got.code, got.calls, got.stderr)
	}
}

func TestWithNoTerminalACommandWithNoRunIDPrintsTheRunsThatItCanUse(t *testing.T) {
	got := picker{active: personsRuns}.run(t, "attach")

	want := "solidtrace attach: give one RUN_ID. Your Runs with a terminal:\nruns[2]{id,state,project,title}:\n" +
		"  r3,taken_over,shop,Fix the tax\n  e1,taken_over,shop,Dev environment on dev-us-east1 from main\n"
	if got.code != 2 || len(got.calls) != 0 || !strings.HasPrefix(got.stderr, want) {
		t.Errorf("exit %d, calls %q, stderr:\n%s\nwant 2, no call and the start:\n%s", got.code, got.calls, got.stderr,
			want)
	}

	got = picker{active: []dispatcherapi.Run{}}.run(t, "hand-back")
	if want := "solidtrace hand-back: give a RUN_ID, and a message if you have one. You have no taken-over Runs.\n"; got.
		code != 2 || !strings.HasPrefix(got.stderr, want) {
		t.Errorf("no Runs: exit %d, stderr %q, want 2 and %q", got.code, got.stderr, want)
	}
}

func TestACommandWithNoRunIDOnAnOlderDispatcherAsksForARunID(t *testing.T) {
	got := picker{keys: []string{}}.run(t, "env", "herdr")

	want := "solidtrace env herdr: give one RUN_ID. The Dispatcher is older than this CLI, and does not list your " +
		"Active Runs.\n"
	if got.code != 2 || len(got.calls) != 0 || !strings.HasPrefix(got.stderr, want) {
		t.Errorf("exit %d, calls %q, stderr %q; want 2 and %q", got.code, got.calls, got.stderr, want)
	}
}

func TestThePickerScrollsBackUpAndStaysAtTheFirstRun(t *testing.T) {
	keys := []string{keyDown, keyDown, keyUp, keyUp, keyUp, keyEnter}
	got := picker{active: personsRuns, keys: keys, rows: 4}.run(t, "stop")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r1/stop"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the stop of r1", got.code, got.calls, got.stderr)
	}
	top := "\x1b[2A\r\x1b[K> r1  running     shop  Fix the cart\r\n" +
		"\r\x1b[K  r3  taken_over  shop  Fix the tax\r\n"
	if !strings.Contains(got.terminal.screen.String(), top) {
		t.Errorf("the screen:\n%q\nwant a frame that scrolled back up to r1:\n%q", got.terminal.screen.String(), top)
	}
}

func TestStopShowsThePickerAlsoForOneRun(t *testing.T) {
	got := picker{active: personsRuns[:2], keys: []string{keyEnter}}.run(t, "stop")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r1/stop"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the stop of r1", got.code, got.calls, got.stderr)
	}
	if want := "Select a Run that you can stop (↑ ↓ and Enter, Esc cancels):\r\n" +
		"\r\x1b[K> r1  running  shop  Fix the cart\r\n"; !strings.HasPrefix(got.terminal.screen.String(), want) {
		t.Errorf("the screen:\n%q\nwant the start:\n%q", got.terminal.screen.String(), want)
	}
	if !strings.HasPrefix(got.stdout, "Selected r1 (running, shop): Fix the cart\n") {
		t.Errorf("stdout:\n%s", got.stdout)
	}

	got = picker{active: personsRuns[:2], keys: []string{keyEsc}}.run(t, "stop")
	if got.code != 1 || len(got.calls) != 0 {
		t.Errorf("Esc: exit %d, calls %q; want 1 and no stop", got.code, got.calls)
	}
}

func TestAnArrowKeyThatTwoReadsCutStaysOneKey(t *testing.T) {
	var runs []dispatcherapi.Run
	for i := range 30 {
		runs = append(runs, activeRun(fmt.Sprintf("r%02d", i), dispatcherapi.StateRunning, "Fix the cart"))
	}
	for _, c := range []struct {
		keys []string
		want string
	}{
		// A read takes 64 bytes: 21 Down keys and the Esc of the 22nd.
		{[]string{strings.Repeat(keyDown, 21) + "\x1b", "[B" + keyEnter}, "POST /runs/r22/stop"},
		{[]string{keyDown, "\x1b[", "B", keyEnter}, "POST /runs/r02/stop"},
	} {
		got := picker{active: runs, keys: c.keys}.run(t, "stop")

		if got.code != 0 || !slices.Equal(got.calls, []string{c.want}) {
			t.Errorf("%q: exit %d, calls %q, stderr %q; want %s", c.keys, got.code, got.calls, got.stderr, c.want)
		}
	}
}

// screenOf gives the rows that the bytes leave on a terminal of the given
// columns: a character that does not fit on its row goes to the next row.
// A character from U+1100 up, other than "…", takes 2 columns.
func screenOf(b string, columns int) []string {
	var rows [][]rune
	row, col := 0, 0
	at := func() *[]rune {
		for len(rows) <= row {
			rows = append(rows, nil)
		}
		return &rows[row]
	}
	clearFrom := func(col int) { r := at(); *r = (*r)[:min(len(*r), col)] }
	for len(b) > 0 {
		if strings.HasPrefix(b, "\x1b[") {
			end := strings.IndexAny(b, "AJK")
			count := 1
			fmt.Sscanf(b[2:end], "%d", &count)
			switch b[end] {
			case 'A':
				row = max(row-count, 0)
			case 'K':
				clearFrom(col)
			case 'J':
				clearFrom(col)
				rows = rows[:min(len(rows), row+1)]
			}
			b = b[end+1:]
			continue
		}
		r, size := utf8.DecodeRuneInString(b)
		b = b[size:]
		switch r {
		case '\r':
			col = 0
		case '\n':
			row++
		default:
			width := 1
			if r >= 0x1100 && r != '…' {
				width = 2
			}
			if col+width > columns {
				row, col = row+1, 0
			}
			line := at()
			for len(*line) < col {
				*line = append(*line, ' ')
			}
			*line = append((*line)[:col], r)
			for range width - 1 {
				*line = append(*line, 0)
			}
			col += width
		}
	}
	screen := make([]string, len(rows))
	for i, r := range rows {
		screen[i] = strings.ReplaceAll(string(r), "\x00", "")
	}
	return screen
}

func TestThePickerCutsWideTitlesToTheColumnsOfTheTerminal(t *testing.T) {
	runs := []dispatcherapi.Run{
		activeRun("r1", dispatcherapi.StateRunning,
			"🐛 Fix the rounding of the tax in the cart when a coupon and a gift card are both used"),
		activeRun("r2", dispatcherapi.StateRunning,
			"検索インデックスを新しいクラスターに移動し、古いクラスターのデータを削除する"),
		activeRun("r3", dispatcherapi.StateRunning, "Update the docs"),
	}
	got := picker{active: runs, keys: []string{keyDown, keyDown, keyEnter}, rows: 24}.run(t, "stop")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r3/stop"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the stop of r3", got.code, got.calls, got.stderr)
	}
	bytes := got.terminal.screen.String()
	erase := strings.LastIndex(bytes, "\x1b[4A")
	last := screenOf(bytes[:erase], 80)
	want := []string{
		"Select a Run that you can stop (↑ ↓ and Enter, Esc cancels):",
		"  r1  running  shop  🐛 Fix the rounding of the tax in the cart when a coupon …",
		"  r2  running  shop  検索インデックスを新しいクラスターに移動し、古いクラスタ…",
		"> r3  running  shop  Update the docs",
	}
	if !slices.Equal(last, want) {
		t.Errorf("the screen before Enter:\n%s\nwant:\n%s", strings.Join(last, "\n"), strings.Join(want, "\n"))
	}
	if after := screenOf(bytes, 80); strings.Join(after, "") != "" {
		t.Errorf("the screen after Enter:\n%s\nwant no line of the picker", strings.Join(after, "\n"))
	}
}

func TestAttachOffersARunThatIsQueuedForATerminal(t *testing.T) {
	takeOver := activeRun("r1", dispatcherapi.StateQueued, "Fix the cart")
	takeOver.StartSteps = []dispatcherapi.RunStep{{Step: dispatcherapi.StepQueued}}
	headless := activeRun("r2", dispatcherapi.StateQueued, "Fix the tax")
	runs := []dispatcherapi.Run{takeOver, headless}

	got := picker{active: runs, keys: []string{}}.run(t, "attach", "--no-attach")
	byID := picker{active: runs}.run(t, "attach", "--no-attach", "r1")

	if got.code != 0 || !slices.Equal(got.calls, []string{"GET /runs/r1", "GET /runs/r2", "GET /runs/r1"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the read of r1 and r2, then the attach of r1", got.code,
			got.calls, got.stderr)
	}
	want := "Your one Run with a terminal: r1 (queued, shop): Fix the cart\n" + byID.stdout
	if got.stdout != want || !strings.Contains(byID.stdout, "not known yet") {
		t.Errorf("stdout:\n%s\nwant the one Run, then what attach r1 prints:\n%s", got.stdout, want)
	}
}

func withPROutcome(r dispatcherapi.Run, outcome string) dispatcherapi.Run {
	r.PROutcome = outcome
	return r
}

var runsOfEachState = []dispatcherapi.Run{
	activeRun("r1", dispatcherapi.StateRunning, "Fix the cart"),
	activeRun("r2", dispatcherapi.StateQueued, "Fix the tax"),
	activeRun("r3", dispatcherapi.StateWaitingOnPerson, "Fix the search"),
	activeRun("r4", dispatcherapi.StateWaitingOnAccountLimit, "Fix the docs"),
	activeRun("r5", dispatcherapi.StateTakenOver, "Fix the login"),
	activeRun("r6", dispatcherapi.StateDone, "Fix the menu"),
	withPROutcome(activeRun("r7", dispatcherapi.StateDone, "Fix the footer"), dispatcherapi.PRMerged),
	devEnvironment("e1"),
}

func TestTakeOverSwitchAccountAndInterruptListTheRunsThatTheyCanUse(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"take-over"}, "solidtrace take-over: give one RUN_ID. Your Runs that you can take over:\n" +
			"runs[3]{id,state,project,title}:\n  r1,running,shop,Fix the cart\n" +
			"  r3,waiting_on_person,shop,Fix the search\n  r6,done,shop,Fix the menu\n"},
		{[]string{"switch-account"}, "solidtrace switch-account: give one RUN_ID. Your Runs that wait on an " +
			"account limit:\nruns[1]{id,state,project,title}:\n  r4,waiting_on_account_limit,shop,Fix the docs\n"},
		{[]string{"interrupt"}, "solidtrace interrupt: give a RUN_ID, and a message if you have one. Your " +
			"running Runs:\nruns[1]{id,state,project,title}:\n  r1,running,shop,Fix the cart\n"},
	} {
		got := picker{active: runsOfEachState}.run(t, c.args...)

		if got.code != 2 || len(got.calls) != 0 || !strings.HasPrefix(got.stderr, c.want) {
			t.Errorf("%v: exit %d, calls %q, stderr:\n%s\nwant 2, no call and the start:\n%s", c.args, got.code,
				got.calls, got.stderr, c.want)
		}
	}
}

func TestTakeOverAndInterruptAlwaysAskAndSwitchAccountUsesItsOneRun(t *testing.T) {
	got := picker{active: runsOfEachState, keys: []string{keyDown, keyDown, keyEnter}}.run(t, "take-over",
		"--no-attach")
	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r6/take-over"}) ||
		!strings.HasPrefix(got.terminal.screen.String(), "Select a Run that you can take over") {
		t.Errorf("take-over: exit %d, calls %q, stderr %q; want the take-over of r6", got.code, got.calls, got.stderr)
	}

	got = picker{active: runsOfEachState, keys: []string{keyEnter}}.run(t, "interrupt")
	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r1/interrupt"}) ||
		!strings.HasPrefix(got.terminal.screen.String(), "Select a running Run") ||
		!slices.Equal(got.bodies, []string{`{}`}) {
		t.Errorf("interrupt: exit %d, calls %q, bodies %q, stderr %q; want the interrupt of r1 with no message",
			got.code, got.calls, got.bodies, got.stderr)
	}

	got = picker{active: runsOfEachState, keys: []string{}}.run(t, "switch-account")
	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r4/switch-account"}) ||
		got.terminal.screen.Len() != 0 ||
		!strings.HasPrefix(got.stdout, "Your one Run that waits on an account limit: r4 (waiting_on_account_limit, ") {
		t.Errorf("switch-account: exit %d, calls %q, stdout %q, stderr %q; want the switch of r4 with no picker",
			got.code, got.calls, got.stdout, got.stderr)
	}
}

func TestInterruptWithARunIDSendsItsMessage(t *testing.T) {
	got := picker{active: runsOfEachState, keys: []string{}}.run(t, "interrupt", "r1", "Stop", "the", "push")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r1/interrupt"}) ||
		!slices.Equal(got.bodies, []string{`{"text":"Stop the push"}`}) || got.terminal.screen.Len() != 0 {
		t.Errorf("exit %d, calls %q, bodies %q, stderr %q; want the interrupt of r1 with its message", got.code,
			got.calls, got.bodies, got.stderr)
	}
}

func TestAnErrorOfTheListOfActiveRunsExitsWith1(t *testing.T) {
	got := picker{activeStatus: http.StatusInternalServerError, keys: []string{}}.run(t, "attach")

	if got.code != 1 || len(got.calls) != 0 || !strings.HasPrefix(got.stderr, "solidtrace attach: ") ||
		strings.Contains(got.stderr, "older") || got.terminal.screen.Len() != 0 {
		t.Errorf("exit %d, calls %q, stderr %q, screen %q; want 1, no call and the error", got.code, got.calls,
			got.stderr, got.terminal.screen.String())
	}
}

func TestATerminalThatCannotGoToRawModeExitsWith1(t *testing.T) {
	got := picker{active: personsRuns, keys: []string{}, rawErr: errors.New("inappropriate ioctl for device")}.run(t,
		"stop")

	if got.code != 1 || len(got.calls) != 0 ||
		got.stderr != "solidtrace stop: inappropriate ioctl for device\n" || got.terminal.screen.Len() != 0 {
		t.Errorf("exit %d, calls %q, stderr %q, screen %q; want 1, no call and the error", got.code, got.calls,
			got.stderr, got.terminal.screen.String())
	}
}

func TestAReadErrorInThePickerErasesItAndExitsWith1(t *testing.T) {
	for _, readErr := range []error{nil, errors.New("input/output error")} {
		got := picker{active: personsRuns, keys: []string{keyDown}, readErr: readErr}.run(t, "stop")

		want := "solidtrace stop: EOF\n"
		if readErr != nil {
			want = "solidtrace stop: " + readErr.Error() + "\n"
		}
		if got.code != 1 || len(got.calls) != 0 || got.stderr != want {
			t.Errorf("%v: exit %d, calls %q, stderr %q; want 1, no call and %q", readErr, got.code, got.calls,
				got.stderr, want)
		}
		if !strings.HasSuffix(got.terminal.screen.String(), "\x1b[4A\r\x1b[J") || !got.terminal.closed {
			t.Errorf("%v: the picker did not erase its lines and restore the terminal: closed %v, screen %q", readErr,
				got.terminal.closed, got.terminal.screen.String())
		}
	}
}

func TestACommandWithThePickerRefusesTwoRunIDs(t *testing.T) {
	for _, args := range [][]string{{"stop"}, {"env", "shell"}, {"env", "herdr"}, {"attach"}, {"take-over"},
		{"switch-account"}} {
		got := picker{active: personsRuns, keys: []string{}}.run(t, append(args, "r1", "r3")...)

		want := "solidtrace " + strings.Join(args, " ") + ": give one RUN_ID\n"
		if got.code != 2 || len(got.calls) != 0 || !strings.HasPrefix(got.stderr, want) {
			t.Errorf("%v: exit %d, calls %q, stderr %q; want 2, no call and %q", args, got.code, got.calls, got.stderr,
				want)
		}
	}
}

func TestACommandWithThePickerRefusesAnEmptyRunID(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"stop", ""}, "solidtrace stop: give one RUN_ID"},
		{[]string{"attach", " "}, "solidtrace attach: give one RUN_ID"},
		{[]string{"env", "shell", ""}, "solidtrace env shell: give one RUN_ID"},
		{[]string{"hand-back", "", "Continue"}, "solidtrace hand-back: give a RUN_ID, and a message if you have one"},
		{[]string{"take-over", ""}, "solidtrace take-over: give one RUN_ID"},
		{[]string{"switch-account", ""}, "solidtrace switch-account: give one RUN_ID"},
		{[]string{"interrupt", " ", "Stop"}, "solidtrace interrupt: give a RUN_ID, and a message if you have one"},
	} {
		got := picker{active: personsRuns, keys: []string{}}.run(t, c.args...)

		want := c.want + ". The RUN_ID that you gave is empty.\n"
		if got.code != 2 || len(got.calls) != 0 || !strings.HasPrefix(got.stderr, want) {
			t.Errorf("%q: exit %d, calls %q, stderr %q; want 2, no call and %q", c.args, got.code, got.calls,
				got.stderr, want)
		}
	}
}

func TestThePickerShowsTheControlCharactersOfATitleAsText(t *testing.T) {
	title := "Fix the cart\x1b]52;c;ZXZpbA==\x07\x1b[2J"
	active := []dispatcherapi.Run{activeRun("r1", dispatcherapi.StateRunning, title),
		activeRun("r2", dispatcherapi.StateRunning, "Fix the tax")}
	got := picker{active: active, keys: []string{keyEnter}}.run(t, "stop")

	if got.code != 0 || !slices.Equal(got.calls, []string{"POST /runs/r1/stop"}) {
		t.Fatalf("exit %d, calls %q, stderr %q; want the stop of r1", got.code, got.calls, got.stderr)
	}
	for name, out := range map[string]string{"the screen": got.terminal.screen.String(), "stdout": got.stdout} {
		if strings.Contains(out, "\x1b]") || strings.Contains(out, "\x07") || strings.Contains(out, "\x1b[2J") {
			t.Errorf("%s has the title's control characters:\n%q", name, out)
		}
		if !strings.Contains(out, `Fix the cart\x1b]52;c;ZXZpbA==\a\x1b[2J`) {
			t.Errorf("%s does not show the title's control characters as text:\n%q", name, out)
		}
	}
}
