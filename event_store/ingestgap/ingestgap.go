package ingestgap

import (
	"errors"
	"sync"
	"time"

	"github.com/solidtrace/event_store/pkg/clock"
	"github.com/solidtrace/event_store/pkg/logger"
	"github.com/solidtrace/event_store/storage"
)

const (
	BeatEvery = 5 * time.Second
	minGap    = 15 * time.Second
	minHold   = time.Minute
	maxHold   = 10 * time.Minute
)

type Beats interface {
	LastIngestBeat() (time.Time, bool, error)
	WriteIngestBeat(at time.Time) error
}

type Gap struct {
	Until time.Time
}

func (g Gap) Holds(now time.Time) bool {
	return now.Before(g.Until)
}

func Measure(last time.Time, beat bool, opened time.Time) Gap {
	gap := opened.Sub(last)
	if !beat || gap <= minGap {
		return Gap{}
	}
	return Gap{Until: opened.Add(min(max(gap, minHold), maxHold))}
}

func Open(beats Beats, clk clock.Clock) (gap Gap, stop func(), err error) {
	opened := clk.Now()
	last, beat, err := beats.LastIngestBeat()
	gap = Measure(last, beat, opened)
	if gap.Holds(opened) {
		logger.L.Info("Ingest was down before this start: Monitors that ask wait for the senders' kept Logs",
			"last_heartbeat", last.UTC(), "gap", opened.Sub(last).Round(time.Second).String(), "until", gap.Until.UTC())
	}
	write(beats, opened)
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				write(beats, clk.Now())
				return
			case now := <-clk.After(BeatEvery):
				write(beats, now)
			}
		}
	}()
	stop = sync.OnceFunc(func() {
		close(quit)
		<-done
	})
	return gap, stop, err
}

func write(beats Beats, at time.Time) {
	if err := beats.WriteIngestBeat(at); err != nil && !errors.Is(err, storage.ErrShuttingDown) {
		logger.L.Warn("Writing the ingest heartbeat failed", "error", err)
	}
}
