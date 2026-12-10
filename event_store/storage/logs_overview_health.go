package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

func (s *ClickHouseLogs) WaitingLogBatches(projectIDs []uint32, now time.Time) ([]WaitingLogBatch, error) {
	var oldest []WaitingLogBatch
	for _, projectID := range projectIDs {
		batch, waiting, err := s.pebble.WaitingLogBatch(projectID, now)
		if err != nil {
			return nil, fmt.Errorf("find Project %d's oldest waiting Log batch: %w", projectID, err)
		}
		if waiting {
			oldest = append(oldest, batch)
		}
	}
	return oldest, nil
}

func (s *ClickHouseLogs) WaitingLogBatch(projectID uint32, now time.Time) (WaitingLogBatch, bool, error) {
	return s.pebble.WaitingLogBatch(projectID, now)
}

type ProjectReadTimes struct {
	ProjectID uint32
	Reads     int64
	MedianMs  float64
	P95Ms     float64
}

type LogRead struct {
	ProjectID  uint32
	Kind       string
	At         time.Time
	DurationMs float64
}

type LogReadTimes struct {
	Projects []ProjectReadTimes
	Slowest  []LogRead
}

const logReads = `
	WITH {prefix:String} AS prefix
	SELECT project_id, kind, min(started) AS at,
		(max(finished) - min(started)) / 1000 AS duration_ms
	FROM (
		SELECT
			if(log_comment != '', JSONExtractUInt(log_comment, 'project_id'),
				toUInt64OrZero(substring(user, length(prefix) + 1))) AS project_id,
			if(log_comment != '', JSONExtractString(log_comment, 'read'), {sql:String}) AS kind,
			if(log_comment != '', JSONExtractString(log_comment, 'run'), query_id) AS run,
			toUnixTimestamp64Micro(query_start_time_microseconds) AS started,
			toUnixTimestamp64Micro(event_time_microseconds) AS finished
		FROM system.query_log
		WHERE event_date >= yesterday() AND event_time >= now() - INTERVAL 1 DAY
			AND current_database = currentDatabase() AND is_initial_query
			AND type IN ('QueryFinish', 'ExceptionWhileProcessing')
			AND (JSONExtractString(log_comment, 'run') != '' OR startsWith(user, prefix))
	)
	WHERE project_id IN {projects:Array(UInt32)}
	GROUP BY project_id, kind, run`

func (s *ClickHouseLogs) LogReadTimes(ctx context.Context, projectIDs []uint32, limit int) (LogReadTimes, error) {
	var times LogReadTimes
	var database string
	if err := s.conn.QueryRow(ctx, "SELECT currentDatabase()").Scan(&database); err != nil {
		return times, err
	}
	args := []any{
		clickhouse.Named("prefix", database+"_sql_"), clickhouse.Named("sql", ReadSQLQuery),
		clickhouse.Named("projects", projectIDs),
	}

	rows, err := s.conn.Query(ctx, `
		SELECT toUInt32(project_id), toInt64(count()), quantileExact(0.5)(duration_ms), quantileExact(0.95)(duration_ms)
		FROM (`+logReads+`)
		GROUP BY project_id ORDER BY project_id`, args...)
	if err != nil {
		return times, fmt.Errorf("read the Log reads' times: %w", err)
	}
	for rows.Next() {
		var p ProjectReadTimes
		if err := rows.Scan(&p.ProjectID, &p.Reads, &p.MedianMs, &p.P95Ms); err != nil {
			rows.Close()
			return times, err
		}
		times.Projects = append(times.Projects, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return times, err
	}

	rows, err = s.conn.Query(ctx, `
		SELECT toUInt32(project_id), kind, fromUnixTimestamp64Micro(toInt64(at), 'UTC'), duration_ms
		FROM (`+logReads+`)
		ORDER BY duration_ms DESC, at DESC LIMIT {limit:UInt32}`, append(args, clickhouse.Named("limit", limit))...)
	if err != nil {
		return times, fmt.Errorf("read the slowest Log reads: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r LogRead
		if err := rows.Scan(&r.ProjectID, &r.Kind, &r.At, &r.DurationMs); err != nil {
			return times, err
		}
		r.At = r.At.UTC()
		times.Slowest = append(times.Slowest, r)
	}
	return times, rows.Err()
}

type ProjectEvents struct {
	ProjectID uint32
	Events    int64
}

func (s *ClickHouseLogs) CountEventsBetween(ctx context.Context, projectIDs []uint32, from, to time.Time) ([]ProjectEvents, error) {
	rows, err := s.conn.Query(ctx, `
		SELECT project_id, toInt64(count()) FROM events
		WHERE project_id IN ? AND timestamp >= ? AND timestamp < ?
		GROUP BY project_id ORDER BY project_id`, projectIDs, from, to)
	if err != nil {
		return nil, fmt.Errorf("count Events: %w", err)
	}
	defer rows.Close()
	var counts []ProjectEvents
	for rows.Next() {
		var c ProjectEvents
		if err := rows.Scan(&c.ProjectID, &c.Events); err != nil {
			return nil, err
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}
