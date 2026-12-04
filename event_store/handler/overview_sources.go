package handler

import (
	"cmp"
	"slices"
	"time"

	"github.com/solidtrace/event_store/storage"
)

const maxSources = 10

type (
	overviewKept struct {
		Logs  int64 `json:"logs"`
		Bytes int64 `json:"bytes"`
	}
	overviewSources struct {
		ByLogs  []overviewSource `json:"by_logs"`
		ByBytes []overviewSource `json:"by_bytes"`
	}
	overviewSource struct {
		ProjectID          uint32 `json:"project_id"`
		Service            string `json:"service"`
		File               string `json:"file"`
		Logs               int64  `json:"logs"`
		Bytes              int64  `json:"bytes"`
		DroppedByTransform int64  `json:"dropped_by_transform"`
	}
)

func assembleSources(a *overviewAnswer, byProject map[uint32]int, d overviewData) {
	if d.hasSourcesSince {
		since := d.sourcesSince.Format(time.DateOnly)
		a.SourceCountsSince = &since
	}
	counted := map[storage.LogProjectDay]bool{}
	for _, day := range d.sourceDays {
		counted[day] = true
	}
	for _, stored := range d.stored {
		if counted[storage.LogProjectDay{ProjectID: stored.ProjectID, Day: stored.Day}] {
			bytes := stored.LocalBytes + stored.BucketBytes
			a.Band.StoredCountedBytes += bytes
			a.Projects[byProject[stored.ProjectID]].StoredCountedBytes += bytes
		}
	}
	sources := make([]overviewSource, 0, len(d.sources))
	for _, c := range d.sources {
		a.Band.Kept.Logs += c.Logs
		a.Band.Kept.Bytes += c.Bytes
		a.Band.DroppedByTransform += c.DroppedByTransform
		p := &a.Projects[byProject[c.ProjectID]]
		p.Kept.Logs += c.Logs
		p.Kept.Bytes += c.Bytes
		p.DroppedByTransform += c.DroppedByTransform
		sources = append(sources, overviewSource(c))
	}
	tie := func(a, b overviewSource) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Service, b.Service), cmp.Compare(a.File, b.File))
	}
	top := func(by func(overviewSource) int64) []overviewSource {
		ranked := slices.Clone(sources)
		slices.SortFunc(ranked, func(a, b overviewSource) int { return cmp.Or(cmp.Compare(by(b), by(a)), tie(a, b)) })
		return ranked[:min(len(ranked), maxSources)]
	}
	a.Sources = overviewSources{
		ByLogs:  top(func(s overviewSource) int64 { return s.Logs + s.DroppedByTransform }),
		ByBytes: top(func(s overviewSource) int64 { return s.Bytes }),
	}
}
