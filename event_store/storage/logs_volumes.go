package storage

import (
	"context"
	"fmt"
	"time"
)

func (s *ClickHouseLogs) CountedLogs(ctx context.Context, projectIDs []uint32, from, to time.Time) (map[uint32]int64, error) {
	rows, err := s.conn.Query(ctx, `
		SELECT project_id, toInt64(sum(logs))
		FROM log_minute_counts
		WHERE project_id IN ? AND minute >= ? AND minute < ?
		GROUP BY project_id`, projectIDs, from, to)
	if err != nil {
		return nil, fmt.Errorf("count Logs by minute: %w", err)
	}
	defer rows.Close()
	counts := map[uint32]int64{}
	for rows.Next() {
		var projectID uint32
		var logs int64
		if err := rows.Scan(&projectID, &logs); err != nil {
			return nil, err
		}
		counts[projectID] = logs
	}
	return counts, rows.Err()
}
