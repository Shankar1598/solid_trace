package wrapper

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The idle rule of a dev environment, with fake scans of its machine.

var testLimits = environmentLimits{idle: time.Hour, total: 12 * time.Hour, warning: 10 * time.Minute}

// ticks runs the rule from start over the scans, one each minute, and
// gives the step of each scan.
func ticks(start time.Time, scans ...presence) []environmentStep {
	return ticksWith(testLimits, start, scans...)
}

// ticksWith is ticks with the limits l.
func ticksWith(l environmentLimits, start time.Time, scans ...presence) []environmentStep {
	c := environmentClock{start: start, idleSince: start}
	var steps []environmentStep
	for i, p := range scans {
		var step environmentStep
		c, step = c.next(p, start.Add(time.Duration(i+1)*time.Minute), l)
		steps = append(steps, step)
	}
	return steps
}

// repeat is n scans that saw p.
func repeat(p presence, n int) []presence {
	scans := make([]presence, n)
	for i := range scans {
		scans[i] = p
	}
	return scans
}

var (
	nobody    = presence{}
	attached  = presence{connects: 1}
	loggedIn  = presence{logins: []string{"pts/0"}}
	suspended = presence{idleSuspended: true}
)

func TestADevEnvironmentWithNoOneOnItsMachineWarnsThenEndsAtItsIdleLimit(t *testing.T) {
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	steps := ticks(start, repeat(nobody, 60)...)
	for i, step := range steps {
		minute := i + 1
		switch {
		case minute == 50:
			want := "This dev environment ends in 10m: no one was attached or logged in for 50m (the idle limit is 1h)."
			if !strings.HasPrefix(step.warning, want) || step.end != "" {
				t.Errorf("minute 50: %+v, want the warning %q", step, want)
			}
		case minute == 60:
			want := "the dev environment was idle for 1h (the idle limit): no hc connect and no login session on its machine"
			if step.end != want || step.warning != "" {
				t.Errorf("minute 60: %+v, want the end %q", step, want)
			}
		case step != environmentStep{}:
			t.Errorf("minute %d: %+v, want nothing", minute, step)
		}
	}
}

// An idle limit or a total limit of the warning time (10 minutes) or
// less has one warning, at the first scan with no one on the machine:
// while a person is attached, or no idle time counts, no warning goes.
func TestAShortLimitWarnsOnceWhenNoOneIsOnTheMachine(t *testing.T) {
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for _, limit := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
		t.Run(span(limit), func(t *testing.T) {
			l := environmentLimits{idle: limit, total: 12 * time.Hour, warning: 10 * time.Minute}
			scans := append(repeat(attached, 30), repeat(suspended, 30)...)
			scans = append(scans, repeat(nobody, int(limit/time.Minute))...)
			steps := ticksWith(l, start, scans...)
			for i, step := range steps {
				minute := i + 1
				switch {
				case minute == 61:
					want := fmt.Sprintf("This dev environment ends in %s: no one was attached or logged in for 1m "+
						"(the idle limit is %s).", span(limit-time.Minute), span(limit))
					if !strings.HasPrefix(step.warning, want) || step.end != "" {
						t.Errorf("minute 61: %+v, want the warning %q", step, want)
					}
				case minute == 60+int(limit/time.Minute):
					if !strings.HasPrefix(step.end, "the dev environment was idle for "+span(limit)) {
						t.Errorf("minute %d: %+v, want the idle end", minute, step)
					}
				case step != environmentStep{}:
					t.Errorf("minute %d: %+v, want nothing", minute, step)
				}
			}

			l = environmentLimits{idle: time.Hour, total: limit, warning: 10 * time.Minute}
			steps = ticksWith(l, start, repeat(attached, int(limit/time.Minute))...)
			for i, step := range steps {
				minute := i + 1
				switch {
				case minute == 1:
					want := fmt.Sprintf("This dev environment ends in %s, at its total limit of %s.",
						span(limit-time.Minute), span(limit))
					if !strings.HasPrefix(step.warning, want) {
						t.Errorf("minute 1: %+v, want the warning %q", step, want)
					}
				case minute == int(limit/time.Minute):
					if step.end != "the total limit of "+span(limit)+" passed" {
						t.Errorf("minute %d: %+v, want the total end", minute, step)
					}
				case step != environmentStep{}:
					t.Errorf("minute %d: %+v, want nothing", minute, step)
				}
			}
		})
	}
}

// An hc connect, a login session, or a shell that is not ready yet each
// keep the dev environment: its idle time starts again after them, with
// a new warning.
func TestAPersonOnTheMachineKeepsTheDevEnvironment(t *testing.T) {
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	for name, present := range map[string]presence{"attached": attached, "logged in": loggedIn, "idle suspended": suspended} {
		t.Run(name, func(t *testing.T) {
			scans := append(repeat(nobody, 55), present)
			scans = append(scans, repeat(nobody, 60)...)
			steps := ticks(start, scans...)
			var warnings, ends []int
			for i, step := range steps {
				if step.warning != "" {
					warnings = append(warnings, i+1)
				}
				if step.end != "" {
					ends = append(ends, i+1)
				}
			}
			// Idle from minute 56: the warning at 56+50, the end at 56+60.
			if !slices.Equal(warnings, []int{50, 106}) || !slices.Equal(ends, []int{116}) {
				t.Errorf("the warnings at %v and the ends at %v, want [50 106] and [116]", warnings, ends)
			}
		})
	}
	steps := ticks(start, repeat(attached, 200)...)
	for i, step := range steps {
		if step != (environmentStep{}) {
			t.Fatalf("minute %d with a person attached: %+v", i+1, step)
		}
	}
}

// The total limit counts from the Execution's start, also while a person
// is attached: one warning 10 minutes before, then the end.
func TestADevEnvironmentEndsAtItsTotalLimitAlsoWithAPersonAttached(t *testing.T) {
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	steps := ticks(start, repeat(attached, 12*60)...)
	for i, step := range steps {
		minute := i + 1
		switch {
		case minute == 11*60+50:
			want := "This dev environment ends in 10m, at its total limit of 12h."
			if !strings.HasPrefix(step.warning, want) {
				t.Errorf("minute %d: %+v, want the warning %q", minute, step, want)
			}
		case minute == 12*60:
			if step.end != "the total limit of 12h passed" {
				t.Errorf("minute %d: %+v, want the total end", minute, step)
			}
		case step != environmentStep{}:
			t.Errorf("minute %d: %+v, want nothing", minute, step)
		}
	}
}

// The time of the total limit's warning passes while the shell is not
// ready (a slow setup command): the warning reaches no terminal then, so
// it waits, and goes at the first scan with the shell. The end does not
// wait.
func TestTheTotalWarningWaitsForTheShell(t *testing.T) {
	start := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	l := environmentLimits{idle: time.Hour, total: 30 * time.Minute, warning: 10 * time.Minute}
	clock := newEnvironmentClock(start, 0)
	noShell := presence{idleSuspended: true, noShell: true}
	var step environmentStep
	for minute := 1; minute <= 25; minute++ {
		if clock, step = clock.next(noShell, start.Add(time.Duration(minute)*time.Minute), l); step !=
			(environmentStep{}) {
			t.Fatalf("minute %d with no shell: %+v, want nothing", minute, step)
		}
	}
	clock, step = clock.next(presence{connects: 1}, start.Add(26*time.Minute), l)
	if want := "This dev environment ends in 4m, at its total limit of 30m."; !strings.HasPrefix(step.warning, want) {
		t.Errorf("minute 26 with the shell: %+v, want the warning %q", step, want)
	}
	if _, step = clock.next(noShell, start.Add(30*time.Minute), l); step.end != "the total limit of 30m passed" {
		t.Errorf("minute 30 with no shell: %+v, want the total end", step)
	}
}

// The total limit counts from the dev environment's first start: the
// Execution after a lost machine, with 11 hours used, gets the warning 50
// minutes after its start and the end 60 minutes after it. The idle time
// counts from its own start.
func TestTheTotalLimitCountsFromTheFirstStartAfterALostMachine(t *testing.T) {
	start := time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC)
	c := newEnvironmentClock(start, 11*time.Hour)
	for minute := 1; minute <= 60; minute++ {
		var step environmentStep
		c, step = c.next(attached, start.Add(time.Duration(minute)*time.Minute), testLimits)
		switch {
		case minute == 50:
			want := "This dev environment ends in 10m, at its total limit of 12h."
			if !strings.HasPrefix(step.warning, want) {
				t.Errorf("minute %d: %+v, want the warning %q", minute, step, want)
			}
		case minute == 60:
			if step.end != "the total limit of 12h passed" {
				t.Errorf("minute %d: %+v, want the total end", minute, step)
			}
		case step != environmentStep{}:
			t.Errorf("minute %d: %+v, want nothing", minute, step)
		}
	}
	if c := newEnvironmentClock(start, 11*time.Hour); !c.idleSince.Equal(start) {
		t.Errorf("the idle time counts from %s, want the Execution's start %s", c.idleSince, start)
	}
}

// utmpRecord is one record of a utmp file.
func utmpRecordOf(kind int16, pid int32, line string) []byte {
	r := make([]byte, utmpRecord)
	binary.NativeEndian.PutUint16(r[0:2], uint16(kind))
	binary.NativeEndian.PutUint32(r[4:8], uint32(pid))
	copy(r[utmpLine:utmpLineEnd], line)
	copy(r[44:76], "ana")
	return r
}

// fakeMachine is a machine root with the processes (pid to command line)
// and the utmp records.
func fakeMachine(t *testing.T, processes map[int][]string, utmp ...[]byte) machine {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"proc", "dev/pts", "run"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for pid, args := range processes {
		dir := filepath.Join(root, "proc", strconv.Itoa(pid))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.Join(args, "\x00")+"\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(utmp) > 0 {
		if err := os.WriteFile(filepath.Join(root, "run", "utmp"), slices.Concat(utmp...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return machineAt(root)
}

func TestTheScanFindsTheHCConnectProcessesAndTheLiveLoginSessions(t *testing.T) {
	m := fakeMachine(t, map[int][]string{
		10: {"sudo", "-u", "agent", "hc", "connect"},
		11: {"hc", "connect"},
		12: {"/usr/local/bin/herdr-core", "connect"},
		13: {"hc", "get", "--json", "t1"},
		14: {"/bin/bash", "-l"},
		20: {"sshd: ana@pts/0"},
	},
		utmpRecordOf(utmpUserProcess, 20, "pts/0"),
		// A session whose process ended with no logout.
		utmpRecordOf(utmpUserProcess, 21, "pts/1"),
		// A login that ended (DEAD_PROCESS), and the boot record.
		utmpRecordOf(8, 22, "pts/2"), utmpRecordOf(2, 0, "~"))
	p, err := m.people()
	if err != nil {
		t.Fatal(err)
	}
	if p.connects != 2 || !slices.Equal(p.logins, []string{"pts/0"}) {
		t.Errorf("the scan saw %d hc connect and the logins %v, want 2 and [pts/0]", p.connects, p.logins)
	}

	// A machine with no utmp (such as a container) has no login sessions.
	p, err = fakeMachine(t, map[int][]string{14: {"/bin/bash", "-l"}}).people()
	if err != nil || p.connects != 0 || len(p.logins) != 0 {
		t.Errorf("a machine with no one: %+v, %v", p, err)
	}
	if _, err := machineAt(filepath.Join(t.TempDir(), "none")).people(); err == nil {
		t.Error("a machine with no proc/ gave no error")
	}
}

// statOf is a proc/<pid>/stat line of a process with the command name
// and the tty_nr (the controlling terminal's device number).
func statOf(pid int, name string, ttyNr uint64) string {
	return strconv.Itoa(pid) + " (" + name + ") S 1 " + strconv.Itoa(pid) + " " + strconv.Itoa(pid) + " " +
		strconv.FormatUint(ttyNr, 10) + " " + strconv.Itoa(pid) + " 4194560 0 0\n"
}

// The warning goes to the controlling terminal of the shell and of each
// login session, and only to a terminal under dev/: root never writes a
// file that a utmp line names.
func TestAWarningGoesOnlyToATerminal(t *testing.T) {
	m := fakeMachine(t, map[int][]string{})
	for pid, want := range map[int]string{
		30: "pts/4",   // 136:4
		31: "pts/300", // 137:44
		32: "tty2",    // 4:2
		33: "",        // no controlling terminal
		34: "",        // 8:0, a disk
		35: "pts/7",   // a command name with ") " in it
		36: "",        // no such process
	} {
		nr := map[int]uint64{30: 136<<8 | 4, 31: 137<<8 | 44, 32: 4<<8 | 2, 33: 0, 34: 8 << 8, 35: 136<<8 | 7}
		name := "bash"
		if pid == 35 {
			name = "a) S 1 2 3 34816 (b"
		}
		if pid != 36 {
			dir := filepath.Join(m.root, "proc", strconv.Itoa(pid))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(statOf(pid, name, nr[pid])), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if tty, ok := m.ttyOf(pid); tty != want || ok != (want != "") {
			t.Errorf("the process %d has the terminal %q, %v, want %q", pid, tty, ok, want)
		}
	}
	screen := filepath.Join(m.root, "dev", "pts", "4")
	if err := os.WriteFile(screen, []byte("$ "), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.write("pts/4", "ends in 10m"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(screen); string(b) != "$ ends in 10m" {
		t.Errorf("the terminal shows %q", b)
	}
	for _, tty := range []string{"../../etc/passwd", "pts/4/../../x", "sda", "pts/"} {
		if err := m.write(tty, "x"); err == nil {
			t.Errorf("the write to %q did not fail", tty)
		}
	}
}

func TestSpanIsShort(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Hour: "1h", 10 * time.Minute: "10m", 90 * time.Minute: "1h30m",
		45 * time.Second: "45s", 12 * time.Hour: "12h", 9*time.Minute + 59*time.Second + 600*time.Millisecond: "10m"} {
		if got := span(d); got != want {
			t.Errorf("span(%s) is %q, want %q", d, got, want)
		}
	}
}
