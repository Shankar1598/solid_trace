package logprocessing

import "sync"

type worker struct {
	stop     chan struct{}
	stopOnce sync.Once
	done     chan struct{}
	started  bool
}

func newWorker() *worker {
	return &worker{stop: make(chan struct{}), done: make(chan struct{})}
}

func (w *worker) start(run func()) {
	w.started = true
	go func() {
		defer close(w.done)
		run()
	}()
}

func (w *worker) halt() {
	w.stopOnce.Do(func() { close(w.stop) })
	if w.started {
		<-w.done
	}
}
