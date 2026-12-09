package handler

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/solidtrace/event_store/storage"
)

// maxSources is how many sources each of the Overview's rankings lists.
const maxSources = 10

// The Overview's Source counts: what Log processing kept and the Log
// transform dropped, in the band and each Project, and the biggest sources.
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

// assembleSources adds the Source counts to the answer: the band's and each
// Project's kept and dropped, the kept and stored bytes of the Project days
// that have Source counts and are still stored, when Source counts begin,
// and the sources ranked by Logs sent and by bytes kept. A day's kept bytes
// count in the part of its kept Logs that it still stores, as the disk
// limit can delete a day's Logs and keep its Source counts.
func assembleSources(a *overviewAnswer, byProject map[uint32]int, d overviewData) {
	if d.hasSourcesSince {
		since := d.sourcesSince.Format(time.DateOnly)
		a.SourceCountsSince = &since
	}
	kept := map[storage.LogProjectDay]storage.SourceCountDay{}
	for _, day := range d.sourceDays {
		kept[day.LogProjectDay] = day
	}
	for _, stored := range d.stored {
		day, counted := kept[storage.LogProjectDay{ProjectID: stored.ProjectID, Day: stored.Day}]
		if !counted || day.KeptLogs == 0 {
			continue
		}
		keptBytes := int64(math.Round(float64(day.KeptBytes) * min(1, float64(stored.Logs)/float64(day.KeptLogs))))
		bytes := stored.LocalBytes + stored.BucketBytes
		p := &a.Projects[byProject[stored.ProjectID]]
		a.Band.KeptCountedBytes += keptBytes
		a.Band.StoredCountedBytes += bytes
		p.KeptCountedBytes += keptBytes
		p.StoredCountedBytes += bytes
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
	// Of equals, the order is by Project, Service and file, so it holds
	// from one answer to the next.
	tie := func(a, b overviewSource) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Service, b.Service), cmp.Compare(a.File, b.File))
	}
	top := func(by func(overviewSource) int64) []overviewSource {
		ranked := slices.Clone(sources)
		slices.SortFunc(ranked, func(a, b overviewSource) int { return cmp.Or(cmp.Compare(by(b), by(a)), tie(a, b)) })
		return ranked[:min(len(ranked), maxSources)]
	}
	a.Sources = overviewSources{
		// Sent: what reached Log processing, kept or dropped.
		ByLogs:  top(func(s overviewSource) int64 { return s.Logs + s.DroppedByTransform }),
		ByBytes: top(func(s overviewSource) int64 { return s.Bytes }),
	}
}
