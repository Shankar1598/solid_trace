package wrapper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const maxSkipped = 200

const (
	ownerNone int32 = iota
	ownerEnd
	ownerPreemption
)

var errMarked = errors.New("the machine is being taken back")

var errNotSent = errors.New("the end call was not sent")

type workSaver interface {
	save(ctx context.Context, reason string) (savedWork, error)
	checkpoint(ctx context.Context) (savedWork, bool, error)
	takeOverEnded(ctx context.Context) (savedWork, bool, error)
	lastCheckpoint() time.Time
	// saved tells if a save of the Execution was pushed.
	saved() bool
}

type preemption struct {
	clock      clock
	saver      workSaver
	owner      atomic.Int32
	marked     context.Context
	mark       context.CancelFunc
	markedFlag atomic.Bool
	preempted  chan struct{}
	preemptMu  sync.Mutex
	preemptEnd error
}

func (e *execution) isMarked() bool { return e.markedFlag.Load() }

func (e *execution) watch(ctx context.Context, notice machineNotice, signals <-chan os.Signal) {
	noticed := make(chan time.Time, 1)
	go func() {
		if notice.Wait(ctx) == nil {
			noticed <- e.clock.Now()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case at := <-noticed:
			e.trigger(dispatcherapi.EndPreempted, at)
		case sig := <-signals:
			if e.stopping.Load() {
				fmt.Fprintf(e.log, "wrapper: %s after a stop command: the stop command ends the Execution\n", sig)
				continue
			}
			at := e.clock.Now()
			go func() {
				read, cancel := context.WithTimeout(ctx, time.Second)
				defer cancel()
				reason := dispatcherapi.EndMachineStopped
				if preempted, err := notice.Preempted(read); err != nil {
					fmt.Fprintf(e.log, "wrapper: %s: read the Machine notice: %v\n", sig, err)
				} else if preempted {
					reason = dispatcherapi.EndPreempted
				}
				e.trigger(reason, at)
			}()
		}
	}
}

func (e *execution) trigger(reason string, at time.Time) {
	if !e.owner.CompareAndSwap(ownerNone, ownerPreemption) {
		return
	}
	fmt.Fprintf(e.log, "wrapper: %s: the preemption handler starts\n", reason)
	go func() {
		defer close(e.preempted)
		handlePreemption(e.clock, reason, at, preemptSteps{
			mark:           e.setMarker,
			tell:           e.tellPreempting,
			halt:           func(ctx context.Context) { e.halt(ctx, reason) },
			save:           e.save,
			lastUpload:     e.uploads.last,
			lastCheckpoint: e.saver.lastCheckpoint,
			end:            e.endPreempted,
		})
		if left := at.Add(hardLimit).Sub(e.clock.Now()); left > 0 {
			within(e.clock, left, func(context.Context) struct{} {
				if err := e.deleteSecrets(); err != nil {
					fmt.Fprintln(e.log, "wrapper: delete the secrets after the preemption:", err)
				}
				return struct{}{}
			})
		}
	}()
}

func (e *execution) save(ctx context.Context, reason string) (savedWork, error) {
	saved, err := e.saver.save(ctx, reason)
	if failed := e.push(e.environ, saved.parent); failed != "" {
		err = errors.Join(err, errors.New(failed))
	}
	return saved, err
}

func (e *execution) setMarker(string) {
	e.markedFlag.Store(true)
	e.mark()
}

func (e *execution) tellPreempting(ctx context.Context, p dispatcherapi.Preempting) {
	a, err := e.client.call(ctx, "preempting", p)
	if err == nil {
		err = a.err("preempting")
	}
	if err != nil {
		fmt.Fprintln(e.log, "wrapper: tell the Dispatcher that the machine goes:", err)
	}
}

func (e *execution) halt(ctx context.Context, reason string) {
	e.mu.Lock()
	started := e.stdin != nil
	e.mu.Unlock()
	if started {
		go func() {
			if err := e.interrupt(); err != nil {
				fmt.Fprintln(e.log, "wrapper: the halt's interrupt request:", err)
			}
		}()
		timer, stop := e.clock.Timer(haltInterruptWait)
		select {
		case <-e.results:
		case <-e.followed:
		case <-timer:
		case <-ctx.Done():
		}
		stop()
		e.beginEndWithin(reason, "", false, haltEndWait)
		select {
		case <-e.followed:
		case <-ctx.Done():
			return
		}
	}
	e.endProcedure(ctx)
}

func (e *execution) endPreempted(ctx context.Context, p dispatcherapi.Preemption) {
	saving, cancel := context.WithTimeout(ctx, memorySaveLimit)
	e.memory.save(saving, memoryTries)
	cancel()
	if len(p.Skipped) > maxSkipped {
		p.Problems = append(p.Problems, fmt.Sprintf("the save left out %d more files", len(p.Skipped)-maxSkipped))
		p.Skipped = p.Skipped[:maxSkipped]
	}
	// The messages that the harness did not deliver go back to the
	// Dispatcher, which sends them again in a new Execution.
	end := dispatcherapi.ExecutionEnd{Reason: p.Reason, Preemption: &p, Messages: e.messageStates(),
		Saved: e.saver.saved()}
	select {
	case <-e.followed:
		end.ExitCode, end.TaskDeliveredAt = e.followEnd.ExitCode, e.followEnd.TaskDeliveredAt
	default:
	}
	e.mu.Lock()
	if e.populatedAtKill {
		end.BackgroundTasksKilled = e.backgroundTasks
	}
	end.ContainerStep = e.containerStep
	e.mu.Unlock()
	end.Memory = e.memory.problems()
	_, err := e.client.end(ctx, end)
	if err != nil {
		fmt.Fprintln(e.log, "wrapper: the end call after the preemption:", err)
	}
	e.preemptMu.Lock()
	e.preemptEnd = err
	e.preemptMu.Unlock()
}

func (e *execution) preemptionCode() int {
	e.preemptMu.Lock()
	err := e.preemptEnd
	e.preemptMu.Unlock()
	select {
	case <-e.finished:
	default:
		return 1
	}
	if err != nil || e.left != nil {
		return 1
	}
	return 0
}
