package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/solidtrace/event_store/pkg/chsql"
)

var logMinuteCountsMigration = clickHouseMigration{version: 401, statements: []string{
	`CREATE TABLE IF NOT EXISTS log_minute_counts (
		project_id UInt32,
		minute DateTime64(6, 'UTC'),
		level LowCardinality(String),
		logs UInt64
	) ENGINE = SummingMergeTree(logs)
	PARTITION BY (project_id, toDate(minute))
	ORDER BY (project_id, minute, level)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `', non_replicated_deduplication_window = ` + fmt.Sprint(logsDedupWindow),
	`CREATE MATERIALIZED VIEW IF NOT EXISTS log_minute_counts_mv TO log_minute_counts AS ` + logMinuteCountsSelect,
	`TRUNCATE TABLE log_minute_counts`,
	`INSERT INTO log_minute_counts ` + logMinuteCountsSelect,
}}

const logMinuteCountsSelect = `SELECT project_id, toStartOfMinute(time) AS minute, ifNull(level, '') AS level, count() AS logs
	FROM logs GROUP BY project_id, minute, level`

type LevelCount struct {
	Bucket time.Time
	Level  string
	Logs   uint64
}

func (s *ClickHouseLogs) CountLogsByLevel(ctx context.Context, projectID uint32, from, to time.Time, size time.Duration) ([]LevelCount, error) {
	if size <= 0 || size%time.Minute != 0 {
		return nil, fmt.Errorf("count Logs by Level: buckets of %s aren't whole minutes", size)
	}
	from, to = storableRange(from, to)
	if !from.Before(to) {
		return []LevelCount{}, nil
	}
	bucket := func(column string) string {
		return fmt.Sprintf("toStartOfInterval(%s, toIntervalMicrosecond(%d))", column, size.Microseconds())
	}
	inLogs := func(conditions string) string {
		return fmt.Sprintf(`SELECT %s AS bucket, ifNull(level, '') AS level, count() AS logs FROM logs
			WHERE project_id = %d AND (%s) GROUP BY bucket, level`, bucket("time"), projectID, conditions)
	}
	timeIn := func(a, b time.Time) string {
		return fmt.Sprintf("time >= %s AND time < %s", chsql.Time(a), chsql.Time(b))
	}
	first, last := from.Truncate(time.Minute), to.Truncate(time.Minute)
	if first.Before(from) {
		first = first.Add(time.Minute)
	}
	query := inLogs(timeIn(from, to))
	if first.Before(last) {
		query = fmt.Sprintf(`SELECT %s AS bucket, level, sum(logs) AS logs FROM log_minute_counts
			WHERE project_id = %d AND minute >= %s AND minute < %s GROUP BY bucket, level`,
			bucket("minute"), projectID, chsql.Time(first), chsql.Time(last))
		if from.Before(first) || last.Before(to) {
			query += "\nUNION ALL\n" + inLogs("("+timeIn(from, first)+") OR ("+timeIn(last, to)+")")
		}
	}

	began := time.Now()
	counts, err := s.scanLevelCounts(ctx, query)
	recordStatement(ctx, query, began, err)
	return counts, err
}

func (s *ClickHouseLogs) CountedByMinuteFrom(projectID uint32, from, to time.Time, size time.Duration) time.Time {
	first, last := storableRange(from, to)
	end, ok := s.old.end(projectID, first, last)
	if !ok {
		return from
	}
	return earliestTime(bucketEnd(end, size), to)
}

func bucketEnd(t time.Time, size time.Duration) time.Time {
	length, at := size.Microseconds(), t.UnixMicro()
	end := at - ((at%length)+length)%length
	if end < at {
		end += length
	}
	return time.UnixMicro(end).UTC()
}

func (s *ClickHouseLogs) scanLevelCounts(ctx context.Context, query string) ([]LevelCount, error) {
	rows, err := s.conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := []LevelCount{}
	for rows.Next() {
		var count LevelCount
		if err := rows.Scan(&count.Bucket, &count.Level, &count.Logs); err != nil {
			return nil, err
		}
		count.Bucket = count.Bucket.UTC()
		counts = append(counts, count)
	}
	return counts, rows.Err()
}
