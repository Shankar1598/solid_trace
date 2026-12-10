package command_test

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

var stepsFrom = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

// sec is the time s seconds after stepsFrom.
func sec(s int) *time.Time {
	t := stepsFrom.Add(time.Duration(s) * time.Second)
	return &t
}

var envStepNames = []string{dispatcherapi.StepQueued, dispatcherapi.StepVMCreated, dispatcherapi.StepPlaced,
	dispatcherapi.StepStarted, dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady}

// withSteps gives run with the start steps of names, each reached at its
// time in ats (nil: not reached).
func withSteps(run dispatcherapi.Run, names []string, ats ...*time.Time) dispatcherapi.Run {
	run.StartSteps = make([]dispatcherapi.RunStep, len(names))
	for i, name := range names {
		run.StartSteps[i] = dispatcherapi.RunStep{Step: name, At: ats[i]}
	}
	return run
}

// clockFrom gives a clock that starts s seconds after stepsFrom, and a
// sleep that moves it on. The sleep stops the wait at sleep number stopAt
// (0: never).
func clockFrom(s, stopAt int) (func() time.Time, func(context.Context, time.Duration) error) {
	now, sleeps := *sec(s), 0
	return func() time.Time { return now }, func(_ context.Context, d time.Duration) error {
		if sleeps++; sleeps == stopAt {
			return context.Canceled
		}
		now = now.Add(d)
		return nil
	}
}

func queuedEnv(reason string) dispatcherapi.Run {
	return dispatcherapi.Run{State: dispatcherapi.StateQueued, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1", Reason: reason}
}

const (
	envHeader     = "Dev environment r1 on env-asia-south1 (Ctrl-C stops the wait, not the dev environment)"
	runHeader     = "Run r1 (Ctrl-C stops the wait, not the Run)"
	noCapacity    = "waiting for a VM: its create command failed, and the Dispatcher tries it again each minute: no capacity in dev-region-1-a"
	notPlaced     = "waiting for a VM: the Runner has not placed the Execution on a machine yet"
	envQueuedLine = "Dev environment r1 is queued on env-asia-south1.\n" + queuedRunURL + "\n"
)

var redraw = regexp.MustCompile(`(?:\x1b\[(\d+)A)?\r\x1b\[J`)

// checkFrames checks that stdout is before, then each draw of the status
// block in want, and gives the text after the last draw. Each draw must go
// up by the lines of the draw before it, so that no line of it stays.
func checkFrames(t *testing.T, stdout, before string, want ...[]string) string {
	t.Helper()
	draws := redraw.FindAllStringSubmatchIndex(stdout, -1)
	if len(draws) != len(want) || stdout[:draws[0][0]] != before {
		t.Fatalf("got %d draws, want %d after %q\nstdout:\n%q", len(draws), len(want), before, stdout)
	}
	rest := ""
	for i, d := range draws {
		up, wantUp := 0, 0
		if d[2] >= 0 {
			up, _ = strconv.Atoi(stdout[d[2]:d[3]])
		}
		if i > 0 {
			wantUp = len(want[i-1])
		}
		if up != wantUp {
			t.Errorf("draw %d goes up %d lines, want %d: the lines of the draw before it", i+1, up, wantUp)
		}
		end := len(stdout)
		if i+1 < len(draws) {
			end = draws[i+1][0]
		}
		frame := strings.Join(want[i], "\n") + "\n"
		got := stdout[d[1]:end]
		if i+1 < len(draws) && got != frame || !strings.HasPrefix(got, frame) {
			t.Errorf("draw %d:\n%s\nwant:\n%s", i+1, got, frame)
			continue
		}
		rest = got[len(frame):]
	}
	return rest
}

func TestOnATerminalTheStatusBlockIsDrawnAgainInPlaceWithTheTimeOfEachStep(t *testing.T) {
	now, sleep := clockFrom(74, 0)
	f := fakeRun{posted: queuedEnv(""), now: now, sleep: sleep, width: 200, reads: []dispatcherapi.Run{
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, false), envStepNames, sec(0), sec(10), sec(70), sec(72), nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, true), envStepNames, sec(0), sec(10), sec(70), sec(72), sec(73),
			sec(74), sec(75)),
	}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1", "--no-attach")

	after := checkFrames(t, got.stdout, envQueuedLine, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ VM created         10s",
		"  ⠋ placed          1m 04s  " + notPlaced,
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	}, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ VM created         10s",
		"  ✓ placed          1m 00s",
		"  ✓ started             2s",
		"  ⠙ cloned              3s",
		"  · setup returned",
		"  · shell ready",
	}, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ VM created         10s",
		"  ✓ placed          1m 00s",
		"  ✓ started             2s",
		"  ✓ cloned              1s",
		"  ✓ setup returned      1s",
		"  ✓ shell ready         1s",
	})
	want := "Dev environment r1 is ready on agent-vm-x1.\nAttach with:\n  ssh -t env-vm-x1 sudo -u agent hc attach shell\n"
	if got.code != 0 || !strings.HasPrefix(after, want) {
		t.Errorf("exit %d, and after the block:\n%s\nwant exit 0 and the start:\n%s", got.code, after, want)
	}
}

func TestOnANarrowTerminalEachLineOfTheBlockIsCutSoThatItDoesNotWrap(t *testing.T) {
	now, sleep := clockFrom(74, 1)
	f := fakeRun{posted: queuedEnv(""), now: now, sleep: sleep, width: 40, reads: []dispatcherapi.Run{
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	checkFrames(t, got.stdout, envQueuedLine, []string{
		"Dev environment r1 on env-asia-south1 …",
		"  ✓ queued              0s",
		"  ✓ VM created         10s",
		"  ⠋ placed          1m 04s  waiting fo…",
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	})
	if got.code != 1 || !strings.HasPrefix(got.stderr, "solidtrace env start: the wait stopped, and the dev environment goes on.") {
		t.Errorf("exit %d, stderr %q; want 1 and that the wait stopped", got.code, got.stderr)
	}
}

func TestWhenStdoutIsNotATerminalTheWaitPrintsOneLineForEachChange(t *testing.T) {
	queued := withSteps(queuedEnv(noCapacity), envStepNames, sec(0), nil, nil, nil, nil, nil, nil)
	f := fakeRun{posted: queuedEnv(""), reads: []dispatcherapi.Run{queued, queued,
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, false), envStepNames, sec(0), sec(10), sec(70), sec(72), nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, true), envStepNames, sec(0), sec(10), sec(70), sec(72), sec(73),
			sec(74), sec(75)),
	}}
	got := f.run(t, nil, "env", "start", "--project", "shop", "--region", "asia-south1")

	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  … VM created              " + noCapacity + "\n" +
		"  ✓ VM created         10s\n" +
		"  … placed                  " + notPlaced + "\n" +
		"  ✓ placed          1m 00s\n" +
		"  ✓ started             2s\n" +
		"  ✓ cloned              1s\n" +
		"  ✓ setup returned      1s\n" +
		"  ✓ shell ready         1s\n" +
		"Dev environment r1 is ready on agent-vm-x1.\n"
	if got.code != 0 || !strings.HasPrefix(got.stdout, want) || strings.Contains(got.stdout, "\x1b") {
		t.Errorf("exit %d\nstdout:\n%s\nwant exit 0, no cursor code, and the start:\n%s", got.code, got.stdout, want)
	}
}

func TestAFailureBeforeTheShellIsReadyShowsTheFailedStepWithTheReasonAndExits1(t *testing.T) {
	const lost = "the VM was lost before the Execution started"
	failed := dispatcherapi.Run{State: dispatcherapi.StateFailed, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1", Reason: lost}
	reads := []dispatcherapi.Run{withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil),
		failed}
	wantStderr := "solidtrace env start: the dev environment is failed (" + lost + ")\n"
	now, sleep := clockFrom(74, 0)

	onTerminal := fakeRun{posted: queuedEnv(""), reads: reads, now: now, sleep: sleep, width: 200}.run(t,
		exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")
	checkFrames(t, onTerminal.stdout, envQueuedLine, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ VM created         10s",
		"  ⠋ placed          1m 04s  " + notPlaced,
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	}, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ VM created         10s",
		"  ✗ placed                  " + lost,
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	})

	plain := fakeRun{posted: queuedEnv(""), reads: reads}.run(t, nil, "env", "start", "--project", "shop",
		"--region", "asia-south1")
	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  ✓ VM created         10s\n" +
		"  … placed                  " + notPlaced + "\n" +
		"  ✗ placed                  " + lost + "\n"
	if plain.stdout != want {
		t.Errorf("not on a terminal, stdout:\n%s\nwant:\n%s", plain.stdout, want)
	}
	for how, got := range map[string]attachResult{"on a terminal": onTerminal, "not on a terminal": plain} {
		if got.code != 1 || len(got.ran) != 0 || got.stderr != wantStderr {
			t.Errorf("%s: exit %d, ran %q, stderr %q; want 1, nothing, %q", how, got.code, got.ran, got.stderr, wantStderr)
		}
	}
}

func TestTheBlockShowsTheStepsOfEachReadAsTheyAre(t *testing.T) {
	withoutVM := []string{dispatcherapi.StepQueued, dispatcherapi.StepPlaced, dispatcherapi.StepStarted,
		dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady}
	// A Run from before the Dispatcher's upgrade has no time for its first
	// step, and the Runner's and the wrapper's clocks can be in the wrong
	// order.
	first := withSteps(shell(dispatcherapi.ExecutionRunning, false), withoutVM, nil, sec(5), sec(2), nil, nil, nil)
	now, sleep := clockFrom(10, 0)
	f := fakeRun{now: now, sleep: sleep, width: 200, reads: []dispatcherapi.Run{
		first, // the read of attach
		first,
		// After a lost VM, a new VM is made: the list gets longer.
		withSteps(queuedEnv("waiting for the VM to come back (preempted)"), envStepNames, sec(20), nil, nil, nil, nil,
			nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, true), withoutVM, sec(20), sec(21), sec(22), sec(23), sec(24), sec(25)),
	}}
	got := f.run(t, exitCode(0), "attach", "r1")

	after := checkFrames(t, got.stdout, "", []string{envHeader,
		"  ✓ queued",
		"  ✓ placed              0s",
		"  ✓ started             0s",
		"  ⠋ cloned              8s",
		"  · setup returned",
		"  · shell ready",
	}, []string{envHeader,
		"  ✓ queued              0s",
		"  ⠙ VM created          0s  waiting for the VM to come back (preempted)",
		"  · placed",
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	}, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ placed              1s",
		"  ✓ started             1s",
		"  ✓ cloned              1s",
		"  ✓ setup returned      1s",
		"  ✓ shell ready         1s",
	})
	if got.code != 0 || len(got.ran) != 1 || !strings.HasPrefix(after, "Attaching: ") {
		t.Errorf("exit %d, ran %q, and after the block:\n%s", got.code, got.ran, after)
	}
}

func TestStartInATerminalAndTakeOverShowTheirOwnSteps(t *testing.T) {
	short := []string{dispatcherapi.StepQueued, dispatcherapi.StepVMCreated, dispatcherapi.StepPlaced,
		dispatcherapi.StepStarted, dispatcherapi.StepReady}
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "waiting for a VM"}
	now, sleep := clockFrom(3, 0)
	start := fakeRun{posted: dispatcherapi.Run{State: dispatcherapi.StateQueued}, now: now, sleep: sleep, width: 200,
		reads: []dispatcherapi.Run{withSteps(queued, short, sec(0), nil, nil, nil, nil),
			withSteps(takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true)), short, sec(0), sec(10), sec(20),
				sec(25), sec(30))}}
	got := start.run(t, exitCode(0), "start", "--project", "shop", "--interactive", "Fix the cart")
	after := checkFrames(t, got.stdout, "Run r1 is queued to start in a terminal.\n"+queuedRunURL+"\n", []string{runHeader,
		"  ✓ queued           0s",
		"  ⠋ VM created       3s  waiting for a VM",
		"  · placed",
		"  · started",
		"  · shell ready",
	}, []string{runHeader,
		"  ✓ queued           0s",
		"  ✓ VM created      10s",
		"  ✓ placed          10s",
		"  ✓ started          5s",
		"  ✓ shell ready      5s",
	})
	if got.code != 0 || len(got.ran) != 1 || !strings.HasPrefix(after, "Attaching: ") {
		t.Errorf("start --interactive: exit %d, ran %q, and after the block:\n%s", got.code, got.ran, after)
	}

	onSameMachine := []string{dispatcherapi.StepQueued, dispatcherapi.StepStarted, dispatcherapi.StepReady}
	now, sleep = clockFrom(2, 0)
	takeOver := fakeRun{posted: takenOver(takeOverExecution(dispatcherapi.ExecutionDispatched, false)), now: now,
		sleep: sleep, width: 200, reads: []dispatcherapi.Run{
			withSteps(takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, false)), onSameMachine, sec(0), nil, nil),
			withSteps(takenOver(takeOverExecution(dispatcherapi.ExecutionRunning, true)), onSameMachine, sec(0), sec(1),
				sec(4))}}
	got = takeOver.run(t, exitCode(0), "take-over", "r1")
	after = checkFrames(t, got.stdout,
		"Run r1 is taken over. Its Agent session continues in a terminal on agent-vm-x1.\n", []string{runHeader,
			"  ✓ queued           0s",
			"  ⠋ started          2s",
			"  · shell ready",
		}, []string{runHeader,
			"  ✓ queued           0s",
			"  ✓ started          1s",
			"  ✓ shell ready      3s",
		})
	if got.code != 0 || len(got.ran) != 1 || !strings.HasPrefix(after, "Attaching: ") {
		t.Errorf("take-over: exit %d, ran %q, and after the block:\n%s", got.code, got.ran, after)
	}
}

func TestOnATerminalAnOlderDispatcherWithNoStartStepsGivesTheWaitLine(t *testing.T) {
	f := fakeRun{width: 200, reads: []dispatcherapi.Run{shell(dispatcherapi.ExecutionRunning, false),
		shell(dispatcherapi.ExecutionRunning, false), shell(dispatcherapi.ExecutionRunning, true)}}
	got := f.run(t, exitCode(0), "attach", "r1")

	want := "Waiting until the shell is ready (Ctrl-C stops the wait, not the dev environment).\nAttaching: "
	if got.code != 0 || !strings.HasPrefix(got.stdout, want) || strings.Contains(got.stdout, "\x1b") {
		t.Errorf("exit %d\nstdout:\n%q\nwant exit 0, no cursor code, and the start:\n%s", got.code, got.stdout, want)
	}
}

func TestWhenStdoutIsNotATerminalANewStartAfterALostVMPrintsItsStepsAgain(t *testing.T) {
	withoutVM := []string{dispatcherapi.StepQueued, dispatcherapi.StepPlaced, dispatcherapi.StepStarted,
		dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady}
	const preempted = "waiting for the VM to come back (preempted)"
	// Each step of the new start takes as long as in the first start, so
	// its lines are the same as the lines of the first start.
	f := fakeRun{posted: queuedEnv(""), reads: []dispatcherapi.Run{
		withSteps(shell(dispatcherapi.ExecutionRunning, false), withoutVM, sec(0), sec(1), sec(2), nil, nil, nil),
		withSteps(queuedEnv(preempted), envStepNames, sec(20), nil, nil, nil, nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, true), withoutVM, sec(20), sec(21), sec(22), sec(23), sec(24),
			sec(25)),
	}}
	got := f.run(t, nil, "env", "start", "--project", "shop", "--region", "asia-south1")

	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  ✓ placed              1s\n" +
		"  ✓ started             1s\n" +
		"  ✓ queued              0s\n" +
		"  … VM created              " + preempted + "\n" +
		"  ✓ placed              1s\n" +
		"  ✓ started             1s\n" +
		"  ✓ cloned              1s\n" +
		"  ✓ setup returned      1s\n" +
		"  ✓ shell ready         1s\n" +
		"Dev environment r1 is ready on agent-vm-x1.\n"
	if got.code != 0 || !strings.HasPrefix(got.stdout, want) {
		t.Errorf("exit %d\nstdout:\n%s\nwant exit 0 and the start:\n%s", got.code, got.stdout, want)
	}
}

func TestOnATerminalAReasonOfMoreThanOneLineIsOneLineOfTheBlock(t *testing.T) {
	queued := withSteps(queuedEnv("no VM yet:\nno capacity in dev-region-1-a\n"), envStepNames, sec(0), sec(10), nil,
		nil, nil, nil, nil)
	now, sleep := clockFrom(74, 2)
	f := fakeRun{posted: queuedEnv(""), now: now, sleep: sleep, width: 200, reads: []dispatcherapi.Run{queued}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	// checkFrames also checks that the second draw goes up by the 8 lines of
	// the first draw.
	block := func(mark, took string) []string {
		return []string{envHeader,
			"  ✓ queued              0s",
			"  ✓ VM created         10s",
			"  " + mark + " placed          " + took + "  no VM yet: no capacity in dev-region-1-a",
			"  · started",
			"  · cloned",
			"  · setup returned",
			"  · shell ready",
		}
	}
	checkFrames(t, got.stdout, envQueuedLine, block("⠋", "1m 04s"), block("⠙", "1m 05s"))
	if got.code != 1 {
		t.Errorf("exit %d, want 1: the wait stopped", got.code)
	}
}

func TestAFailedRunWithNoReasonShowsItsStateOnTheFailedStep(t *testing.T) {
	failed := dispatcherapi.Run{State: dispatcherapi.StateFailed, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1"}
	f := fakeRun{posted: queuedEnv(""), reads: []dispatcherapi.Run{
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil), failed}}
	got := f.run(t, nil, "env", "start", "--project", "shop", "--region", "asia-south1")

	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  ✓ VM created         10s\n" +
		"  … placed                  " + notPlaced + "\n" +
		"  ✗ placed                  failed\n"
	if got.code != 1 || got.stdout != want {
		t.Errorf("exit %d\nstdout:\n%s\nwant exit 1 and:\n%s", got.code, got.stdout, want)
	}
}

func TestAStepOfMoreThanAnHourShowsItsHoursAndMinutes(t *testing.T) {
	now, sleep := clockFrom(7564, 1)
	f := fakeRun{posted: queuedEnv(""), now: now, sleep: sleep, width: 200, reads: []dispatcherapi.Run{
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(7500), nil, nil, nil, nil, nil)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	checkFrames(t, got.stdout, envQueuedLine, []string{envHeader,
		"  ✓ queued              0s",
		"  ✓ VM created      2h 05m",
		"  ⠋ placed          1m 04s  " + notPlaced,
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	})
}

func TestStartInteractiveWithNoAttachShowsTheCurrentStepWithAStillMarkWhenTheWaitEnds(t *testing.T) {
	short := []string{dispatcherapi.StepQueued, dispatcherapi.StepVMCreated, dispatcherapi.StepPlaced,
		dispatcherapi.StepStarted, dispatcherapi.StepReady}
	queued := dispatcherapi.Run{State: dispatcherapi.StateQueued, Reason: "waiting for a VM"}
	now, sleep := clockFrom(3, 0)
	f := fakeRun{posted: dispatcherapi.Run{State: dispatcherapi.StateQueued}, now: now, sleep: sleep, width: 200,
		reads: []dispatcherapi.Run{withSteps(queued, short, sec(0), nil, nil, nil, nil),
			// The wait ends when the Run is taken over, before its terminal
			// is ready.
			withSteps(takenOver(takeOverExecution(dispatcherapi.ExecutionDispatched, false)), short, sec(0), sec(1),
				sec(2), nil, nil)}}
	got := f.run(t, exitCode(0), "start", "--project", "shop", "--interactive", "--no-attach", "Fix the cart")

	after := checkFrames(t, got.stdout, "Run r1 is queued to start in a terminal.\n"+queuedRunURL+"\n", []string{runHeader,
		"  ✓ queued           0s",
		"  ⠋ VM created       3s  waiting for a VM",
		"  · placed",
		"  · started",
		"  · shell ready",
	}, []string{runHeader,
		"  ✓ queued           0s",
		"  ✓ VM created       1s",
		"  ✓ placed           1s",
		"  … started          2s",
		"  · shell ready",
	})
	want := "Run r1 is taken over. Its Agent session starts in a terminal on agent-vm-x1.\n"
	if got.code != 0 || len(got.ran) != 0 || !strings.HasPrefix(after, want) {
		t.Errorf("exit %d, ran %q, and after the block:\n%s\nwant exit 0, no attach, and:\n%s", got.code, got.ran,
			after, want)
	}
}
