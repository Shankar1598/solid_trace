package storage

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/chsql"
)

type LogColumns interface {
	Column(name string) string
	BuiltIn(name string) string
	Attribute(t AttributeType, key string) string
	SearchText() string
	StringColumn(key string) (string, bool)
}

type ClickHouseColumns struct {
	// ClickHouse lets an alias in a SELECT stand for a column of the same
	// name.
	Table string
}

func (c ClickHouseColumns) Column(name string) string {
	return c.qualify(chsql.Identifier(name))
}

func (c ClickHouseColumns) qualify(column string) string {
	if c.Table == "" {
		return column
	}
	return c.Table + "." + column
}

func (c ClickHouseColumns) BuiltIn(name string) string {
	return c.Column(name)
}

// A path's Dynamic value throws on a path that holds values of more than one
// type.
func (c ClickHouseColumns) Attribute(t AttributeType, key string) string {
	if t == JSONAttribute {
		return jsonAttribute(c.qualify("attrs_json"), key)
	}
	if key == "" {
		return "dynamicElement(getSubcolumn(" + c.qualify("attributes") + ", ''), '" + attributeTypes[t] + "')"
	}
	return c.qualify("attributes") + "." + chsql.Identifier(key) + ".:" + attributeTypes[t]
}

var attributeTypes = map[AttributeType]string{StringAttribute: "String", NumberAttribute: "Float64", BoolAttribute: "Bool"}

func jsonAttribute(m, key string) string {
	name := chsql.String(key)
	return "if(mapContains(" + m + ", " + name + "), " + m + "[" + name + "], NULL)"
}

func (c ClickHouseColumns) SearchText() string {
	return c.qualify("search_text")
}

func (c ClickHouseColumns) StringColumn(key string) (string, bool) {
	if key == "file" {
		return c.qualify("file"), true
	}
	return "", false
}

type Filter struct {
	Rest, Message string
}

// 26.8's own order of PREWHERE tests may read all of message first.
func whereClause(conditions []string, filter Filter) string {
	if filter.Rest != "" {
		conditions = append(conditions, "("+filter.Rest+")")
	}
	switch {
	case filter.Message == "":
		return "WHERE " + strings.Join(conditions, " AND ")
	case filter.Rest == "":
		return "WHERE " + strings.Join(append(conditions, "("+filter.Message+")"), " AND ")
	}
	return "PREWHERE " + strings.Join(conditions, " AND ") + " WHERE " + filter.Message
}

func filterOf(where func(LogColumns) Filter) Filter {
	if where == nil {
		return Filter{}
	}
	return where(ClickHouseColumns{})
}

const logSelectList = "id, time, level, message, service, environment, trace_id, span_id, attributes, attrs_json"

var logsNewestFirst = "time DESC, " + chsql.UUIDOrder("id") + " DESC"

type LogPosition struct {
	Time time.Time
	ID   uuid.UUID
}

type LogScan struct {
	ProjectID uint32
	From, To  time.Time
	After     *LogPosition
	Where     func(LogColumns) Filter
	Limit     int
	Budget    time.Duration
}

type LogScanPage struct {
	Logs []models.Log
	Next *LogPosition
}

func (s *ClickHouseLogs) ScanLogs(ctx context.Context, scan LogScan) (LogScanPage, error) {
	started := time.Now()
	from, to := storableRange(scan.From, scan.To)
	page := LogScanPage{Logs: []models.Log{}}
	if scan.After != nil && scan.After.Time.Before(to) {
		to = scan.After.Time.UTC()
		if scan.After.ID != uuid.Nil {
			to = to.Add(time.Microsecond)
		}
	}
	if !from.Before(to) || scan.Limit <= 0 {
		return page, nil
	}
	oldest, newest, ok, err := s.timeSpan(ctx, scan.ProjectID, from, to)
	if err != nil {
		return page, err
	}
	if oldOldest, oldNewest, oldOK := s.old.span(scan.ProjectID, from, to); oldOK {
		if !ok {
			oldest, newest = oldOldest, oldNewest
		}
		oldest, newest, ok = earliestTime(oldest, oldOldest), latestTime(newest, oldNewest), true
	}
	if !ok {
		return page, nil
	}
	from = latestTime(from, oldest)
	to = earliestTime(to, newest.Add(time.Microsecond))

	filter := filterOf(scan.Where)
	var after []string
	if scan.After != nil && scan.After.ID != uuid.Nil {
		at := chsql.Time(scan.After.Time)
		after = append(after, fmt.Sprintf("(time < %s OR %s < %s)",
			at, chsql.UUIDOrder("id"), chsql.UUIDOrder(chsql.UUID(scan.After.ID))))
	}
	clauses := func(spanFrom, spanTo time.Time) string {
		conditions := append([]string{
			fmt.Sprintf("project_id = %d", scan.ProjectID),
			"time >= " + chsql.Time(spanFrom), "time < " + chsql.Time(spanTo),
		}, after...)
		return whereClause(conditions, filter)
	}
	var span time.Duration
	for spanTo := to; spanTo.After(from); {
		spanFrom := spanTo.Add(-time.Microsecond).Truncate(time.Hour)
		if span > 0 {
			spanFrom = spanTo.Add(-span)
		}
		span = min(max(2*span, time.Hour), maxScanSpan)
		spanFrom = latestTime(spanFrom, from)
		found, err := s.queryLogs(ctx, fmt.Sprintf("SELECT %s FROM logs %s ORDER BY %s LIMIT %d",
			logSelectList, clauses(spanFrom, spanTo), logsNewestFirst, scan.Limit-len(page.Logs)))
		if err != nil {
			return LogScanPage{}, err
		}
		old, err := s.old.scanLogs(ctx, scan.ProjectID, spanFrom, spanTo, after, scan.Where, scan.Limit-len(page.Logs))
		if err != nil {
			return LogScanPage{}, err
		}
		page.Logs = append(page.Logs, mergeNewestFirst(found, old, scan.Limit-len(page.Logs))...)
		if len(page.Logs) >= scan.Limit {
			last := page.Logs[len(page.Logs)-1]
			page.Next = &LogPosition{Time: last.Time, ID: last.ID}
			return page, nil
		}
		if scan.Budget > 0 && time.Since(started) > scan.Budget && spanFrom.After(from) {
			page.Next = &LogPosition{Time: spanFrom}
			return page, nil
		}
		spanTo = spanFrom
	}
	return page, nil
}

const maxScanSpan = 24 * time.Hour

func storableRange(from, to time.Time) (time.Time, time.Time) {
	return latestTime(from.UTC(), firstStorableTime), earliestTime(to.UTC(), endOfStorableTime)
}

func (s *ClickHouseLogs) timeSpan(ctx context.Context, projectID uint32, from, to time.Time) (oldest, newest time.Time, ok bool, err error) {
	var count uint64
	err = queryRow(ctx, s.conn, fmt.Sprintf(`SELECT count(), min(time), max(time) FROM logs
		WHERE project_id = %d AND toDate(time) >= toDate(%s) AND toDate(time) <= toDate(%s)`,
		projectID, chsql.Time(from), chsql.Time(to.Add(-time.Microsecond))), &count, &oldest, &newest)
	return oldest.UTC(), newest.UTC(), count > 0, err
}

func (s *ClickHouseLogs) queryLogs(ctx context.Context, query string) (logs []models.Log, err error) {
	began := time.Now()
	defer func() { recordStatement(ctx, query, began, err) }()
	rows, err := s.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		log, err := scanLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	return logs, rows.Err()
}

func queryRow(ctx context.Context, conn driver.Conn, query string, dest ...any) error {
	began := time.Now()
	err := conn.QueryRow(ctx, query).Scan(dest...)
	recordStatement(ctx, query, began, err)
	return err
}

func scanLog(rows driver.Rows, before ...any) (models.Log, error) {
	var (
		log                                 models.Log
		level, environment, traceID, spanID *string
		attributes                          chcol.JSON
		attrsJSON                           map[string]string
	)
	if err := rows.Scan(append(before, &log.ID, &log.Time, &level, &log.Message, &log.Service, &environment, &traceID, &spanID, &attributes, &attrsJSON)...); err != nil {
		return models.Log{}, err
	}
	log.Time = log.Time.UTC()
	log.Level, log.Environment, log.TraceID, log.SpanID = stringOf(level), stringOf(environment), stringOf(traceID), stringOf(spanID)
	log.Attributes = models.Attributes{String: map[string]string{}, Number: map[string]float64{}, Bool: map[string]bool{}, JSON: attrsJSON}
	if log.Attributes.JSON == nil {
		log.Attributes.JSON = map[string]string{}
	}
	for path, value := range attributes.ValuesByPath() {
		if dynamic, ok := value.(chcol.Dynamic); ok {
			value = dynamic.Any()
		}
		switch v := value.(type) {
		case string:
			log.Attributes.String[path] = v
		case float64:
			log.Attributes.Number[path] = v
		case bool:
			log.Attributes.Bool[path] = v
		}
	}
	return log, nil
}

func stringOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

type IngestedLogScan struct {
	ProjectID uint32
	After     uuid.UUID
	Where     func(LogColumns) Filter
	Limit     int
}

type IngestedLogs struct {
	Logs   []models.Log
	Total  int
	Cursor uuid.UUID
}

func (s *ClickHouseLogs) ScanLogsIngestedAfter(ctx context.Context, scan IngestedLogScan) (IngestedLogs, error) {
	cursor, err := s.pebble.LogIngestCursor(scan.ProjectID)
	if err != nil {
		return IngestedLogs{}, err
	}
	found := IngestedLogs{Logs: []models.Log{}, Cursor: cursor}
	if bytes.Compare(scan.After[:], cursor[:]) >= 0 {
		found.Cursor = scan.After
		return found, nil
	}
	conditions := []string{
		fmt.Sprintf("project_id = %d", scan.ProjectID),
		chsql.UUIDOrder("batch") + " > " + chsql.UUIDOrder(chsql.UUID(scan.After)),
		chsql.UUIDOrder("batch") + " <= " + chsql.UUIDOrder(chsql.UUID(cursor)),
	}
	where := whereClause(conditions, filterOf(scan.Where))
	old, oldTotal, err := s.old.ingestedAfter(ctx, scan.ProjectID, scan.After, cursor, scan.Where, scan.Limit)
	if err != nil {
		return IngestedLogs{}, err
	}
	if scan.Limit > 0 {
		logs, err := s.queryLogs(ctx, fmt.Sprintf("SELECT %s FROM logs %s ORDER BY %s LIMIT %d",
			logSelectList, where, logsNewestFirst, scan.Limit))
		if err != nil {
			return IngestedLogs{}, err
		}
		found.Logs = mergeNewestFirst(logs, old, scan.Limit)
	}
	if found.Total = len(found.Logs); found.Total < scan.Limit {
		return found, nil
	}
	var total uint64
	if err := queryRow(ctx, s.conn, "SELECT count() FROM logs "+where, &total); err != nil {
		return IngestedLogs{}, err
	}
	found.Total = int(total) + oldTotal
	return found, nil
}

func (s *ClickHouseLogs) LogByID(ctx context.Context, projectID uint32, id uuid.UUID, at *time.Time) (models.Log, bool, error) {
	match := fmt.Sprintf("project_id = %d AND id = %s", projectID, chsql.UUID(id))
	days := func(from, to time.Time) string {
		from, to = storableRange(from, to)
		return fmt.Sprintf(" AND toDate(time) >= toDate(%s) AND toDate(time) <= toDate(%s)", chsql.Time(from), chsql.Time(to))
	}
	var tries []string
	if at != nil {
		tries = []string{match + days(*at, *at)}
	} else {
		arrived := time.Unix(id.Time().UnixTime()).UTC()
		tries = []string{match + days(arrived.Add(-time.Hour), arrived.Add(time.Hour)), match}
	}
	for _, where := range tries {
		logs, err := s.queryLogs(ctx, fmt.Sprintf("SELECT %s FROM logs WHERE %s LIMIT 1", logSelectList, where))
		if err != nil || len(logs) > 0 {
			return firstLog(logs), len(logs) > 0, err
		}
	}
	return s.old.logByID(ctx, projectID, id, at)
}

func firstLog(logs []models.Log) models.Log {
	if len(logs) == 0 {
		return models.Log{}
	}
	return logs[0]
}

func (s *ClickHouseLogs) AttributeCounts(ctx context.Context, projectID uint32, from, to time.Time, limit int) ([]AttributeCount, bool, error) {
	first, last := LogDay(from), LogDay(from)
	if to.After(from) {
		last = LogDay(to.Add(-time.Nanosecond))
	}
	oldCounts, oldArgs := s.old.keyCounts(projectID, first, last)
	rows, err := s.conn.Query(ctx, `
		SELECT key, type, sum(logs) AS total FROM (
			SELECT key, type, logs FROM log_key_counts
			WHERE project_id = ? AND day >= toDate(?) AND day <= toDate(?)`+oldCounts+`
		)
		GROUP BY key, type
		HAVING total > 0
		ORDER BY total DESC, key, type
		LIMIT ?`,
		append(append([]any{projectID, dayString(first), dayString(last)}, oldArgs...), limit+1)...)
	if err != nil {
		return nil, false, fmt.Errorf("count Attributes: %w", err)
	}
	defer rows.Close()
	counts := []AttributeCount{}
	for rows.Next() {
		var count AttributeCount
		var kind string
		if err := rows.Scan(&count.Name, &kind, &count.Logs); err != nil {
			return nil, false, err
		}
		count.Type = AttributeType(kind)
		counts = append(counts, count)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(counts) > limit {
		return counts[:limit], true, nil
	}
	return counts, false, nil
}
