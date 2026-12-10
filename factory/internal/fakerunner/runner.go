package fakerunner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type State string

const (
	Pending  State = "pending"
	Running  State = "running"
	Complete State = "complete"
	Failed   State = "failed"
	Lost     State = "lost"
)

func (s State) Ended() bool { return s == Complete || s == Failed || s == Lost }

type Execution struct {
	ID  string
	Env []string
}

type Event struct {
	Execution string
	State     State
	ExitCode  int
	Stopped   bool
	Err       string
	At        time.Time
}

type Options struct {
	Command     []string
	Env         []string
	Dir         string
	KillTimeout time.Duration
}

const MarkEnv = "FAKERUNNER_EXECUTION"

type Runner struct {
	opts    Options
	tempDir string

	mu      sync.Mutex
	changed *sync.Cond
	events  []Event
	procs   map[string]*proc
}

type proc struct {
	mark    string
	cmd     *exec.Cmd
	state   State
	stopped bool
	lost    bool
	done    chan struct{}
}

func New(opts Options) (*Runner, error) {
	if len(opts.Command) == 0 {
		return nil, errors.New("fakerunner: Options.Command is required")
	}
	r := &Runner{opts: opts, procs: map[string]*proc{}}
	r.changed = sync.NewCond(&r.mu)
	if r.opts.Env == nil {
		r.opts.Env = os.Environ()
	}
	if r.opts.KillTimeout == 0 {
		r.opts.KillTimeout = 5 * time.Second
	}
	if r.opts.Dir == "" {
		d, err := os.MkdirTemp("", "fakerunner-")
		if err != nil {
			return nil, err
		}
		r.opts.Dir, r.tempDir = d, d
	}
	return r, nil
}

func (r *Runner) Dispatch(ctx context.Context, e Execution) error {
	r.mu.Lock()
	if _, ok := r.procs[e.ID]; ok || e.ID == "" {
		r.mu.Unlock()
		return fmt.Errorf("fakerunner: Execution %q is already dispatched or has no id", e.ID)
	}
	dir := filepath.Join(r.opts.Dir, e.ID)
	p := &proc{mark: dir, done: make(chan struct{})}
	r.procs[e.ID] = p
	r.record(e.ID, Event{State: Pending})
	r.mu.Unlock()

	if err := os.MkdirAll(dir, 0o711); err != nil {
		return r.failStart(e.ID, p, err)
	}
	out, err := os.Create(filepath.Join(dir, "output.log"))
	if err != nil {
		return r.failStart(e.ID, p, err)
	}
	task := filepath.Join(dir, "alloc", "task")
	if err := os.MkdirAll(task, 0o700); err != nil {
		return r.failStart(e.ID, p, err)
	}
	cmd := exec.Command(r.opts.Command[0], r.opts.Command[1:]...)
	cmd.Dir = task
	cmd.Env = append(append(append([]string{}, r.opts.Env...), e.Env...), MarkEnv+"="+p.mark)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		out.Close()
		return r.failStart(e.ID, p, err)
	}
	r.mu.Lock()
	p.cmd = cmd
	r.record(e.ID, Event{State: Running})
	r.mu.Unlock()
	go r.wait(e.ID, p, out)
	return nil
}

func (r *Runner) failStart(id string, p *proc, err error) error {
	r.mu.Lock()
	r.record(id, Event{State: Failed, ExitCode: -1, Err: err.Error()})
	r.mu.Unlock()
	close(p.done)
	return fmt.Errorf("fakerunner: start Execution %s: %w", id, err)
}

func (r *Runner) wait(id string, p *proc, out *os.File) {
	err := p.cmd.Wait()
	out.Close()
	// As Nomad does when a task ends, kill the processes that are left.
	killAll(p)
	r.mu.Lock()
	defer r.mu.Unlock()
	defer close(p.done)
	if p.lost {
		r.record(id, Event{State: Lost})
		return
	}
	ev := Event{State: Complete, Stopped: p.stopped, ExitCode: p.cmd.ProcessState.ExitCode()}
	if err != nil {
		ev.State = Failed
		if ev.ExitCode < 0 {
			ev.Err = err.Error()
		}
	}
	r.record(id, ev)
}

func (r *Runner) record(id string, ev Event) {
	ev.Execution, ev.At = id, time.Now()
	if p := r.procs[id]; p != nil {
		p.state = ev.State
	}
	r.events = append(r.events, ev)
	r.changed.Broadcast()
}

func (r *Runner) Stop(ctx context.Context, id string) error {
	r.mu.Lock()
	p, ok := r.procs[id]
	if ok && p.cmd != nil && !p.state.Ended() {
		p.stopped = true
		p.cmd.Process.Signal(syscall.SIGTERM)
	}
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("fakerunner: no Execution %q", id)
	}
	select {
	case <-p.done:
	case <-time.After(r.opts.KillTimeout):
		killAll(p)
		<-p.done
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}

func (r *Runner) Signal(id string, sig os.Signal) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.procs[id]
	if !ok || p.cmd == nil || p.state.Ended() {
		return fmt.Errorf("fakerunner: no running Execution %q", id)
	}
	return p.cmd.Process.Signal(sig)
}

func (r *Runner) Freeze(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.procs[id]
	if !ok || p.cmd == nil || p.state.Ended() {
		return fmt.Errorf("fakerunner: no running Execution %q", id)
	}
	return p.cmd.Process.Signal(syscall.SIGSTOP)
}

func (r *Runner) LoseMachine(id string) error {
	r.mu.Lock()
	p, ok := r.procs[id]
	if !ok || p.cmd == nil || p.state.Ended() {
		r.mu.Unlock()
		return fmt.Errorf("fakerunner: no running Execution %q", id)
	}
	p.lost = true
	r.mu.Unlock()
	killAll(p)
	<-p.done
	return nil
}

func (r *Runner) State(id string) (State, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.procs[id]
	if !ok {
		return "", false
	}
	return p.state, true
}

func (r *Runner) Events(ctx context.Context, from int) ([]Event, error) {
	stop := context.AfterFunc(ctx, func() {
		r.mu.Lock()
		r.changed.Broadcast()
		r.mu.Unlock()
	})
	defer stop()
	r.mu.Lock()
	defer r.mu.Unlock()
	for len(r.events) <= from {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.changed.Wait()
	}
	return append([]Event{}, r.events[from:]...), nil
}

func (r *Runner) Wait(ctx context.Context, id string) (Event, error) {
	for seen := 0; ; {
		evs, err := r.Events(ctx, seen)
		if err != nil {
			return Event{}, err
		}
		seen += len(evs)
		for _, ev := range evs {
			if ev.Execution == id && ev.State.Ended() {
				return ev, nil
			}
		}
	}
}

func (r *Runner) Output(id string) string {
	b, _ := os.ReadFile(filepath.Join(r.opts.Dir, id, "output.log"))
	return string(b)
}

func (r *Runner) Close() {
	r.mu.Lock()
	var running []*proc
	for _, p := range r.procs {
		if p.cmd != nil && !p.state.Ended() {
			running = append(running, p)
		}
	}
	r.mu.Unlock()
	for _, p := range running {
		killAll(p)
		<-p.done
	}
	if r.tempDir != "" {
		os.RemoveAll(r.tempDir)
	}
}

func killAll(p *proc) {
	syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	mark := []byte(MarkEnv + "=" + p.mark + "\x00")
	for pass := 0; pass < 100; pass++ {
		found := false
		for _, pid := range markedPIDs(mark) {
			syscall.Kill(pid, syscall.SIGKILL)
			found = true
		}
		if !found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func markedPIDs(mark []byte) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		env, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil {
			continue
		}
		if strings.HasPrefix(string(env), string(mark)) || strings.Contains(string(env), "\x00"+string(mark)) {
			pids = append(pids, pid)
		}
	}
	return pids
}
