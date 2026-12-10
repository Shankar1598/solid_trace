package storage

import (
	"container/list"
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/solidtrace/event_store/pkg/chsql"
	"github.com/solidtrace/event_store/pkg/logger"
)

type TableScan struct {
	ProjectID uint32
	From, To  time.Time
	Where     func(LogColumns) Filter
	Select    func(LogColumns) string
	Query     func(logs string) string
	Bins      *TableBins
	Now       time.Time
}

func (s *ClickHouseLogs) ScanLogTable(ctx context.Context, scan TableScan) ([][]any, error) {
	from, to := storableRange(scan.From, scan.To)
	if !to.After(from) {
		to = from
	}
	ctx = s.old.withBucketKey(ctx)
	if cache := s.bins.Load(); cache != nil && scan.Bins != nil && from.Before(to) {
		return s.scanBinnedTable(ctx, scan, cache, from, to)
	}
	return s.queryTable(ctx, scan.Query(s.tableSource(scan, []timeSpan{{from, to}})))
}

type timeSpan struct {
	from, to time.Time
}

func (s *ClickHouseLogs) tableSource(scan TableScan, spans []timeSpan) string {
	conditions := []string{fmt.Sprintf("project_id = %d", scan.ProjectID), timeSpans(spans)}
	source := fmt.Sprintf("SELECT %s FROM logs %s", scan.Select(ClickHouseColumns{}), whereClause(conditions, filterOf(scan.Where)))
	return source + s.old.tableSources(scan, spans)
}

func timeSpans(spans []timeSpan) string {
	inSpans := make([]string, len(spans))
	for i, span := range spans {
		inSpans[i] = fmt.Sprintf("(time >= %s AND time < %s)", chsql.Time(span.from), chsql.Time(span.to))
	}
	return "(" + strings.Join(inSpans, " OR ") + ")"
}

func (s *ClickHouseLogs) queryTable(ctx context.Context, query string) (table [][]any, err error) {
	began := time.Now()
	defer func() { recordStatement(ctx, query, began, err) }()
	rows, err := s.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	types := rows.ColumnTypes()
	table = [][]any{}
	for rows.Next() {
		dest := make([]any, len(types))
		for i, t := range types {
			dest[i] = reflect.New(t.ScanType()).Interface()
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make([]any, len(dest))
		for i, d := range dest {
			row[i] = plainValue(reflect.ValueOf(d).Elem())
		}
		table = append(table, row)
	}
	return table, rows.Err()
}

func plainValue(v reflect.Value) any {
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return nil
	}
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Interface {
		values := make([]any, v.Len())
		for i := range values {
			values[i] = plainValue(v.Index(i))
		}
		return values
	}
	return v.Interface()
}

const maxCachedBins = 20_000

type TableBins struct {
	Size  time.Duration
	Query string
	Limit int
}

func (s *ClickHouseLogs) UseBinCache(maxBytes int64) {
	if maxBytes <= 0 {
		s.bins.Store(nil)
		return
	}
	s.bins.Store(newBinCache(maxBytes))
}

func (s *ClickHouseLogs) BinCacheStats() (hits, misses int64) {
	cache := s.bins.Load()
	if cache == nil {
		return 0, 0
	}
	return cache.hits.Load(), cache.misses.Load()
}

type projectHour struct {
	projectID uint32
	hour      int64
}

type generations struct {
	mu   sync.Mutex
	byID map[projectHour]uint64
}

func (g *generations) bump(projectID uint32, batches []LogBatch) {
	hours := map[projectHour]bool{}
	for _, batch := range batches {
		for _, log := range batch.Logs {
			hours[projectHour{projectID, log.Time.Truncate(time.Hour).Unix()}] = true
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.byID == nil {
		g.byID = map[projectHour]uint64{}
	}
	for hour := range hours {
		g.byID[hour]++
	}
}

func (g *generations) bumpDay(projectID uint32, day time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.byID == nil {
		g.byID = map[projectHour]uint64{}
	}
	for hour := LogDay(day); hour.Before(LogDay(day).AddDate(0, 0, 1)); hour = hour.Add(time.Hour) {
		g.byID[projectHour{projectID, hour.Unix()}]++
	}
}

func (g *generations) key(key *strings.Builder, projectID uint32, start, end time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for hour := start.Truncate(time.Hour); hour.Before(end); hour = hour.Add(time.Hour) {
		key.WriteString(strconv.FormatUint(g.byID[projectHour{projectID, hour.Unix()}], 10))
		key.WriteByte(',')
	}
}

func (s *ClickHouseLogs) scanBinnedTable(ctx context.Context, scan TableScan, cache *binCache, from, to time.Time) ([][]any, error) {
	size := scan.Bins.Size
	whole := []timeSpan{{from, to}}
	first := binStart(from, size)
	if first.Before(from) {
		first = first.Add(size)
	}
	if to.Sub(from)/size > maxCachedBins {
		return s.queryTable(ctx, scan.Query(s.tableSource(scan, whole)))
	}
	var bins []timeBin
	for start := first; !start.Add(size).After(to); start = start.Add(size) {
		end := start.Add(size)
		if lastHour := end.Add(-time.Microsecond).Truncate(time.Hour); lastHour.Add(time.Hour).After(scan.Now) {
			break
		}
		var key strings.Builder
		fmt.Fprintf(&key, "%d/%s/%d/%d/", scan.ProjectID, scan.Bins.Query, size.Microseconds(), start.UnixMicro())
		s.generations.key(&key, scan.ProjectID, start, end)
		bin := timeBin{start: start, end: end, key: key.String()}
		bin.rows, bin.hit = cache.get(bin.key)
		bins = append(bins, bin)
	}
	if len(bins) == 0 {
		return s.queryTable(ctx, scan.Query(s.tableSource(scan, whole)))
	}

	var spans []timeSpan
	at := from
	for _, bin := range bins {
		if !bin.hit {
			continue
		}
		if at.Before(bin.start) {
			spans = append(spans, timeSpan{at, bin.start})
		}
		at = bin.end
	}
	if at.Before(to) {
		spans = append(spans, timeSpan{at, to})
	}
	var rows [][]any
	if len(spans) > 0 {
		var err error
		if rows, err = s.queryTable(ctx, scan.Query(s.tableSource(scan, spans))); err != nil {
			return nil, err
		}
	}

	byStart := map[int64][][]any{}
	for _, row := range rows {
		start, err := rowBin(row)
		if err != nil {
			return nil, err
		}
		byStart[start] = append(byStart[start], row)
	}
	complete := func(time.Time) bool { return true }
	if len(rows) >= scan.Bins.Limit && len(rows) > 0 {
		last, _ := rowBin(rows[len(rows)-1])
		complete = func(start time.Time) bool { return start.UnixMicro() < last }
	}
	hits, misses := 0, 0
	for _, bin := range bins {
		if bin.hit {
			hits++
			continue
		}
		misses++
		if complete(bin.start) {
			cache.put(bin.key, byStart[bin.start.UnixMicro()])
		}
	}
	cache.hits.Add(int64(hits))
	cache.misses.Add(int64(misses))
	logger.L.Debug("Bin cache", "project_id", scan.ProjectID, "hits", hits, "misses", misses, "spans", len(spans))

	table := make([][]any, 0, min(len(rows)+hits, scan.Bins.Limit))
	next := 0
	for _, bin := range bins {
		if !bin.hit {
			continue
		}
		for next < len(rows) && mustRowBin(rows[next]) < bin.start.UnixMicro() {
			table = append(table, rows[next])
			next++
		}
		table = append(table, bin.rows...)
	}
	table = append(table, rows[next:]...)
	return table[:min(len(table), scan.Bins.Limit)], nil
}

type binCache struct {
	mu       sync.Mutex
	maxBytes int64
	bytes    int64
	recent   *list.List
	entries  map[string]*list.Element

	hits, misses atomic.Int64
}

type binEntry struct {
	key   string
	rows  [][]any
	bytes int64
}

func newBinCache(maxBytes int64) *binCache {
	return &binCache{maxBytes: maxBytes, recent: list.New(), entries: map[string]*list.Element{}}
}

func (c *binCache) get(key string) ([][]any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.recent.MoveToFront(element)
	return element.Value.(*binEntry).rows, true
}

func (c *binCache) put(key string, rows [][]any) {
	entry := &binEntry{key: key, rows: rows, bytes: binEntryBytes(key, rows)}
	if entry.bytes > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.entries[key]; ok {
		c.bytes -= element.Value.(*binEntry).bytes
		c.recent.Remove(element)
	}
	c.entries[key] = c.recent.PushFront(entry)
	c.bytes += entry.bytes
	for c.bytes > c.maxBytes {
		oldest := c.recent.Back()
		evicted := oldest.Value.(*binEntry)
		c.recent.Remove(oldest)
		delete(c.entries, evicted.key)
		c.bytes -= evicted.bytes
	}
}

func binEntryBytes(key string, rows [][]any) int64 {
	n := int64(160 + len(key))
	for _, row := range rows {
		n += 24 + 16*int64(len(row))
		for _, v := range row {
			n += valueBytes(v)
		}
	}
	return n
}

func valueBytes(v any) int64 {
	switch v := v.(type) {
	case nil:
		return 0
	case string:
		return int64(len(v))
	case []byte:
		return int64(len(v))
	case time.Time:
		return 24
	case []any:
		n := int64(24)
		for _, part := range v {
			n += 16 + valueBytes(part)
		}
		return n
	case map[string]any:
		n := int64(48)
		for key, part := range v {
			n += 32 + int64(len(key)) + valueBytes(part)
		}
		return n
	}
	return 8
}

type timeBin struct {
	start, end time.Time
	key        string
	rows       [][]any
	hit        bool
}

func binStart(t time.Time, size time.Duration) time.Time {
	us, step := t.UnixMicro(), size.Microseconds()
	start := us / step * step
	if start > us {
		start -= step
	}
	return time.UnixMicro(start).UTC()
}

func rowBin(row []any) (int64, error) {
	if len(row) > 0 {
		if start, ok := row[0].(time.Time); ok {
			return start.UnixMicro(), nil
		}
	}
	return 0, fmt.Errorf("a binned table's row starts with %v, not its bin's time", row)
}

func mustRowBin(row []any) int64 {
	start, _ := rowBin(row)
	return start
}
