package cpuprofile

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
)

const (
	length         = 30 * time.Second
	keep           = 48
	prefix, suffix = "cpu-", ".pprof"
)

var offsets = []time.Duration{30 * time.Second, 30*time.Minute + 30*time.Second}

type Profiler struct {
	dir    string
	clock  clock.Clock
	length time.Duration
	keep   int

	stop chan struct{}
	done chan struct{}
}

func New(dir string, clock clock.Clock) (*Profiler, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("make the CPU profile directory: %w", err)
	}
	return &Profiler{dir: dir, clock: clock, length: length, keep: keep, stop: make(chan struct{}), done: make(chan struct{})}, nil
}

func (p *Profiler) Start() {
	go func() {
		defer close(p.done)
		p.run()
	}()
}

func (p *Profiler) Stop() {
	close(p.stop)
	<-p.done
}

func (p *Profiler) run() {
	for {
		timer := time.NewTimer(next(p.clock.Now()).Sub(p.clock.Now()))
		select {
		case <-p.stop:
			timer.Stop()
			return
		case <-timer.C:
		}
		if err := p.profile(p.clock.Now()); err != nil {
			logger.L.Warn("CPU profile failed", "error", err)
		}
	}
}

func next(now time.Time) time.Time {
	hour := now.Truncate(time.Hour)
	for _, at := range offsets {
		if start := hour.Add(at); start.After(now) {
			return start
		}
	}
	return hour.Add(time.Hour + offsets[0])
}

func (p *Profiler) profile(now time.Time) error {
	name := filepath.Join(p.dir, prefix+now.UTC().Format("20060102T150405Z")+suffix)
	file, err := os.Create(name)
	if err != nil {
		return err
	}
	if err := pprof.StartCPUProfile(file); err != nil {
		file.Close()
		os.Remove(name)
		return err
	}
	began, cpuBefore := time.Now(), processCPU()
	timer := time.NewTimer(p.length)
	select {
	case <-p.stop:
	case <-timer.C:
	}
	timer.Stop()
	pprof.StopCPUProfile()
	took, cpu := time.Since(began), processCPU()-cpuBefore
	if err := file.Close(); err != nil {
		return err
	}
	logger.L.Info("Wrote a CPU profile", "file", name,
		"took", took.Round(time.Millisecond).String(), "process_cpu", cpu.Round(time.Millisecond).String())
	return p.prune()
}

func processCPU() time.Duration {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return 0
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func (p *Profiler) prune() error {
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return err
	}
	var profiles []string
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) {
			profiles = append(profiles, name)
		}
	}
	slices.Sort(profiles)
	for _, name := range profiles[:max(0, len(profiles)-p.keep)] {
		if err := os.Remove(filepath.Join(p.dir, name)); err != nil {
			return err
		}
	}
	return nil
}
