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

func sec(s int) *time.Time {
	t := stepsFrom.Add(time.Duration(s) * time.Second)
	return &t
}

var envStepNames = []string{dispatcherapi.StepQueued, dispatcherapi.StepVMCreated, dispatcherapi.StepPlaced,
	dispatcherapi.StepStarted, dispatcherapi.StepCloned, dispatcherapi.StepSetup, dispatcherapi.StepReady}

func withSteps(run dispatcherapi.Run, names []string, ats ...*time.Time) dispatcherapi.Run {
	run.StartSteps = make([]dispatcherapi.RunStep, len(names))
	for i, name := range names {
		run.StartSteps[i] = dispatcherapi.RunStep{Step: name, At: ats[i]}
	}
	return run
}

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

func TestOnANarrowTerminalTheReasonGoesUnderItsStepOnLinesThatDoNotWrap(t *testing.T) {
	now, sleep := clockFrom(74, 2)
	f := fakeRun{posted: queuedEnv(""), now: now, sleep: sleep, width: 40, reads: []dispatcherapi.Run{
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	block := func(mark, took string) []string {
		return []string{
			"Dev environment r1 on env-asia-south1 …",
			"  ✓ queued              0s",
			"  ✓ VM created         10s",
			"  " + mark + " placed          " + took,
			"      waiting for a VM: the Runner has",
			"      not placed the Execution on a",
			"      machine yet",
			"  · started",
			"  · cloned",
			"  · setup returned",
			"  · shell ready",
		}
	}
	checkFrames(t, got.stdout, envQueuedLine, block("⠋", "1m 04s"), block("⠙", "1m 05s"))
	if got.code != 1 || !strings.HasPrefix(got.stderr, "solidtrace env start: the wait stopped, and the dev environment goes on.") {
		t.Errorf("exit %d, stderr %q; want 1 and that the wait stopped", got.code, got.stderr)
	}
}

func TestOnATerminalAWordLongerThanALineIsCutIntoLines(t *testing.T) {
	now, sleep := clockFrom(74, 1)
	f := fakeRun{posted: queuedEnv(""), now: now, sleep: sleep, width: 20, reads: []dispatcherapi.Run{
		withSteps(queuedEnv("no ZONE_RESOURCE_POOL_EXHAUSTED"), envStepNames, sec(0), sec(10), nil, nil, nil, nil,
			nil)}}
	got := f.run(t, exitCode(0), "env", "start", "--project", "shop", "--region", "asia-south1")

	checkFrames(t, got.stdout, envQueuedLine, []string{
		"Dev environment r1…",
		"  ✓ queued        …",
		"  ✓ VM created    …",
		"  ⠋ placed        …",
		"      no",
		"      ZONE_RESOURCE",
		"      _POOL_EXHAUST",
		"      ED",
		"  · started",
		"  · cloned",
		"  · setup returned",
		"  · shell ready",
	})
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
	first := withSteps(shell(dispatcherapi.ExecutionRunning, false), withoutVM, nil, sec(5), sec(2), nil, nil, nil)
	now, sleep := clockFrom(10, 0)
	f := fakeRun{now: now, sleep: sleep, width: 200, reads: []dispatcherapi.Run{
		first,
		first,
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

func TestAFailureThatTheLastReadDidNotSeeShowsTheFailedStepFromTheEndedRun(t *testing.T) {
	const setupFailed = "the setup failed: the setup command (exit 7) failed: exit status 7"
	stopped := withSteps(dispatcherapi.Run{State: dispatcherapi.StateStopped, Kind: dispatcherapi.RunEnvironment,
		MachineKind: "env-asia-south1", Reason: setupFailed}, envStepNames, sec(0), sec(10), sec(70), sec(72), sec(73),
		nil, nil)
	reads := []dispatcherapi.Run{withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil,
		nil), stopped}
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
		"  ✓ placed          1m 00s",
		"  ✓ started             2s",
		"  ✓ cloned              1s",
		"  ✗ setup returned          " + setupFailed,
		"  · shell ready",
	})

	plain := fakeRun{posted: queuedEnv(""), reads: reads}.run(t, nil, "env", "start", "--project", "shop",
		"--region", "asia-south1")
	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  ✓ VM created         10s\n" +
		"  … placed                  " + notPlaced + "\n" +
		"  ✓ placed          1m 00s\n" +
		"  ✓ started             2s\n" +
		"  ✓ cloned              1s\n" +
		"  ✗ setup returned          " + setupFailed + "\n"
	if plain.stdout != want {
		t.Errorf("not on a terminal, stdout:\n%s\nwant:\n%s", plain.stdout, want)
	}
	for how, got := range map[string]attachResult{"on a terminal": onTerminal, "not on a terminal": plain} {
		if got.code != 1 || len(got.ran) != 0 {
			t.Errorf("%s: exit %d, ran %q; want 1 and no attach", how, got.code, got.ran)
		}
	}
}

func TestWhenStdoutIsNotATerminalTheSameReasonOnTheNextStepIsNotPrintedAgain(t *testing.T) {
	const notStarted = "starting on a machine: the wrapper has not started the Execution yet"
	f := fakeRun{posted: queuedEnv(""), reads: []dispatcherapi.Run{
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), nil, nil, nil, nil, nil, nil),
		withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil),
		withSteps(queuedEnv(notStarted), envStepNames, sec(0), sec(10), sec(70), nil, nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, true), envStepNames, sec(0), sec(10), sec(70), sec(72), sec(73),
			sec(74), sec(75)),
	}}
	got := f.run(t, nil, "env", "start", "--project", "shop", "--region", "asia-south1")

	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  … VM created              " + notPlaced + "\n" +
		"  ✓ VM created         10s\n" +
		"  ✓ placed          1m 00s\n" +
		"  … started                 " + notStarted + "\n" +
		"  ✓ started             2s\n" +
		"  ✓ cloned              1s\n" +
		"  ✓ setup returned      1s\n" +
		"  ✓ shell ready         1s\n" +
		"Dev environment r1 is ready on agent-vm-x1.\n"
	if got.code != 0 || !strings.HasPrefix(got.stdout, want) {
		t.Errorf("exit %d\nstdout:\n%s\nwant exit 0 and the start:\n%s", got.code, got.stdout, want)
	}
}

func TestOnATerminalWithTooFewRowsForTheBlockTheWaitPrintsOneLineForEachChange(t *testing.T) {
	reads := []dispatcherapi.Run{withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil),
		withSteps(shell(dispatcherapi.ExecutionRunning, true), envStepNames, sec(0), sec(10), sec(70), sec(72), sec(73),
			sec(74), sec(75))}
	now, sleep := clockFrom(74, 0)
	short := fakeRun{posted: queuedEnv(""), reads: reads, now: now, sleep: sleep, width: 200, rows: 8}.run(t, nil,
		"env", "start", "--project", "shop", "--region", "asia-south1")

	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  ✓ VM created         10s\n" +
		"  … placed                  " + notPlaced + "\n" +
		"  ✓ placed          1m 00s\n" +
		"  ✓ started             2s\n" +
		"  ✓ cloned              1s\n" +
		"  ✓ setup returned      1s\n" +
		"  ✓ shell ready         1s\n" +
		"Dev environment r1 is ready on agent-vm-x1.\n"
	if short.code != 0 || !strings.HasPrefix(short.stdout, want) || strings.Contains(short.stdout, "\x1b") {
		t.Errorf("8 rows: exit %d\nstdout:\n%q\nwant exit 0, no cursor code, and the start:\n%s", short.code,
			short.stdout, want)
	}

	now, sleep = clockFrom(74, 0)
	fits := fakeRun{posted: queuedEnv(""), reads: reads, now: now, sleep: sleep, width: 200, rows: 9}.run(t, nil,
		"env", "start", "--project", "shop", "--region", "asia-south1")
	if draws := len(redraw.FindAllString(fits.stdout, -1)); fits.code != 0 || draws != 2 {
		t.Errorf("9 rows: exit %d and %d draws, want exit 0 and the block drawn 2 times\nstdout:\n%q", fits.code,
			draws, fits.stdout)
	}
}

func TestWhileTheDispatcherDoesNotAnswerTheWaitSaysSo(t *testing.T) {
	queued := withSteps(queuedEnv(notPlaced), envStepNames, sec(0), sec(10), nil, nil, nil, nil, nil)
	reads := []dispatcherapi.Run{queued, queued, queued,
		withSteps(shell(dispatcherapi.ExecutionRunning, true), envStepNames, sec(0), sec(10), sec(70), sec(72), sec(73),
			sec(74), sec(75))}
	now, sleep := clockFrom(74, 0)
	onTerminal := fakeRun{posted: queuedEnv(""), reads: reads, noAnswer: map[int]bool{1: true, 2: true}, now: now,
		sleep: sleep, width: 200}.run(t, nil, "env", "start", "--project", "shop", "--region", "asia-south1")

	block := func(mark, took string, more ...string) []string {
		return append([]string{envHeader,
			"  ✓ queued              0s",
			"  ✓ VM created         10s",
			"  " + mark + " placed          " + took + "  " + notPlaced,
			"  · started",
			"  · cloned",
			"  · setup returned",
			"  · shell ready",
		}, more...)
	}
	after := checkFrames(t, onTerminal.stdout, envQueuedLine, block("⠋", "1m 04s"),
		block("⠙", "1m 05s", "  the Dispatcher does not answer (read 1 of 30)"),
		block("⠹", "1m 06s", "  the Dispatcher does not answer (read 2 of 30)"),
		[]string{envHeader,
			"  ✓ queued              0s",
			"  ✓ VM created         10s",
			"  ✓ placed          1m 00s",
			"  ✓ started             2s",
			"  ✓ cloned              1s",
			"  ✓ setup returned      1s",
			"  ✓ shell ready         1s",
		})
	if onTerminal.code != 0 || !strings.HasPrefix(after, "Dev environment r1 is ready on agent-vm-x1.\n") {
		t.Errorf("on a terminal: exit %d, and after the block:\n%s", onTerminal.code, after)
	}

	plain := fakeRun{posted: queuedEnv(""), reads: reads, noAnswer: map[int]bool{1: true, 2: true}}.run(t, nil,
		"env", "start", "--project", "shop", "--region", "asia-south1")
	want := envQueuedLine + envHeader + "\n" +
		"  ✓ queued              0s\n" +
		"  ✓ VM created         10s\n" +
		"  … placed                  " + notPlaced + "\n" +
		"The Dispatcher does not answer. The CLI reads the Run again, 29 times at most.\n" +
		"  ✓ placed          1m 00s\n"
	if plain.code != 0 || !strings.HasPrefix(plain.stdout, want) {
		t.Errorf("not on a terminal: exit %d\nstdout:\n%s\nwant exit 0 and the start:\n%s", plain.code, plain.stdout,
			want)
	}
}
