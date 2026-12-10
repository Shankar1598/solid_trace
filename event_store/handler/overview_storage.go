package handler

import (
	"context"
	"time"

	"github.com/solidtrace/event_store/storage"
)

const growthDays = 7

type RetentionReader interface {
	ProjectLogRetention() (map[uint32]int, error)
	ProjectTraceRetention() (map[uint32]int, error)
}

type overviewStorageData struct {
	install   storage.InstallStorage
	retention map[string]map[uint32]int
}

func (h *OverviewHandler) storageParts(q overviewQuery, d *overviewStorageData) []func(context.Context) error {
	if !q.storage {
		return nil
	}
	today := storage.LogDay(q.now)
	return []func(context.Context) error{
		func(ctx context.Context) (err error) {
			d.install, err = h.logs.InstallStorage(ctx, today.AddDate(0, 0, -growthDays), today)
			return err
		},
		func(context.Context) error {
			if h.retention == nil {
				return nil
			}
			logs, err := h.retention.ProjectLogRetention()
			if err != nil {
				return err
			}
			spans, err := h.retention.ProjectTraceRetention()
			d.retention = map[string]map[uint32]int{
				storage.LogDays.Name: logs, storage.SpanDays.Name: spans, storage.AgentDays.Name: logs,
			}
			return err
		},
	}
}

type (
	storageAnswer struct {
		DiskLimitBytes      int64            `json:"disk_limit_bytes"`
		LocalBytes          int64            `json:"local_bytes"`
		DiskBytes           int64            `json:"disk_bytes"`
		FreeBytes           int64            `json:"free_bytes"`
		Bucket              bool             `json:"bucket"`
		BucketBytes         int64            `json:"bucket_bytes"`
		GrowthBytesPerDay   float64          `json:"growth_bytes_per_day"`
		ProjectedLocalBytes int64            `json:"projected_local_bytes"`
		StaysUnderLimit     bool             `json:"stays_under_limit"`
		DaysUntilLimit      *float64         `json:"days_until_limit"`
		OldFiles            *oldFilesStorage `json:"old_files"`
	}
	oldFilesStorage struct {
		Files             int     `json:"files"`
		LocalBytes        int64   `json:"local_bytes"`
		NewestDay         string  `json:"newest_day"`
		PassesRetentionOn *string `json:"passes_retention_on"`
	}
)

func assembleStorage(q overviewQuery, limit storage.LogDiskLimit, localCacheHours int, d overviewStorageData) *storageAnswer {
	if !q.storage {
		return nil
	}
	in := d.install
	a := &storageAnswer{
		DiskLimitBytes: limit.Bytes, LocalBytes: in.LocalBytes, DiskBytes: in.DiskBytes, FreeBytes: in.FreeBytes,
		Bucket: in.Bucket, BucketBytes: in.BucketBytes,
		GrowthBytesPerDay: float64(in.RecentBytes) / growthDays,
	}
	var projected float64
	for family, byProject := range in.RecentBytesByProject {
		for projectID, bytes := range byProject {
			keptDays := float64(d.retention[family][projectID])
			if in.Bucket {
				keptDays = float64(localCacheHours) / 24
			}
			projected += float64(bytes) / growthDays * keptDays
		}
	}
	a.ProjectedLocalBytes = int64(projected)
	switch {
	case limit.Bytes <= 0:
	case in.LocalBytes <= limit.Bytes && a.ProjectedLocalBytes <= limit.Bytes:
		a.StaysUnderLimit = true
	case in.LocalBytes > limit.Bytes:
		past := 0.0
		a.DaysUntilLimit = &past
	case a.GrowthBytesPerDay > 0:
		days := float64(limit.Bytes-in.LocalBytes) / a.GrowthBytesPerDay
		a.DaysUntilLimit = &days
	}
	if old := in.OldFiles; old != nil {
		a.OldFiles = &oldFilesStorage{Files: old.Files, LocalBytes: old.LocalBytes}
		var newest, last time.Time
		for projectID, day := range old.NewestDays {
			if day.After(newest) {
				newest = day
			}
			if days := d.retention[storage.LogDays.Name][projectID]; days > 0 && storage.LogDayPassesRetention(day, days).After(last) {
				last = storage.LogDayPassesRetention(day, days)
			}
		}
		a.OldFiles.NewestDay = newest.Format(time.DateOnly)
		if !last.IsZero() {
			on := last.Format(time.DateOnly)
			a.OldFiles.PassesRetentionOn = &on
		}
	}
	return a
}
