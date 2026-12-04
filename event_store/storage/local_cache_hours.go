package storage

import (
	"context"
	"time"

	"github.com/solidtrace/event_store/pkg/logger"
)

const LocalCacheHoursInterval = time.Minute

const localCacheHoursTimeout = 30 * time.Second

type LocalCacheHoursSetting interface {
	LocalCacheHours() (int, error)
}

type LocalCacheFollower struct {
	ch      *ClickHouse
	setting LocalCacheHoursSetting
	every   time.Duration
	stop    chan struct{}
	done    chan struct{}
}

func FollowLocalCacheHours(ch *ClickHouse, setting LocalCacheHoursSetting, every time.Duration) *LocalCacheFollower {
	f := &LocalCacheFollower{ch: ch, setting: setting, every: every, stop: make(chan struct{}), done: make(chan struct{})}
	if !ch.bucket {
		close(f.done)
		return f
	}
	f.apply()
	go f.run()
	return f
}

func (f *LocalCacheFollower) run() {
	defer close(f.done)
	ticker := time.NewTicker(f.every)
	defer ticker.Stop()
	for {
		select {
		case <-f.stop:
			return
		case <-ticker.C:
			f.apply()
		}
	}
}

func (f *LocalCacheFollower) apply() {
	hours, err := f.setting.LocalCacheHours()
	if err != nil {
		logger.L.Error("Reading the hours Logs stay on local disk failed, so they stay as they were",
			"hours", f.ch.LocalCacheHours(), "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), localCacheHoursTimeout)
	defer cancel()
	if err := f.ch.UseLocalCacheHours(ctx, hours); err != nil {
		logger.L.Error("Setting the hours Logs stay on local disk failed, so they stay as they were",
			"hours", f.ch.LocalCacheHours(), "wanted", hours, "error", err)
	}
}

func (f *LocalCacheFollower) Stop() {
	select {
	case <-f.done:
		return
	default:
	}
	close(f.stop)
	<-f.done
}
