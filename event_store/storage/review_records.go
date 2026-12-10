package storage

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

var reviewRecordsMigration = clickHouseMigration{version: 11205, statements: []string{
	`CREATE TABLE IF NOT EXISTS review_records (
		project_id UInt32,
		day Date,
		stored_at DateTime64(6, 'UTC'),
		session_id UUID,
		path String,
		version UInt32,
		offset UInt64,
		id UUID,
		pr String,
		round UInt32,
		title String,
		findings UInt32,
		fixed UInt32,
		missed UInt32,
		confirmations_not_given UInt32,
		record String CODEC(ZSTD(1))
	) ENGINE = ReplacingMergeTree
	PARTITION BY (project_id, day)
	ORDER BY (project_id, session_id, path, version, offset)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `', non_replicated_deduplication_window = ` + fmt.Sprint(agentFilesDedupWindow),
}}

type ReviewRecord struct {
	ID        uuid.UUID
	SessionID uuid.UUID
	Path      string
	Version   uint32
	Offset    uint64
	StoredAt  time.Time
	PR        string
	Round     uint32
	Title     string
	Summary   ReviewSummary
	Record    string
}

type ReviewSummary struct {
	Findings uint32
	Fixed    uint32
	Missed   uint32
	NotGiven uint32
}

func (r ReviewRecord) Key() string {
	if r.PR != "" {
		return r.PR
	}
	return r.SessionID.String()
}

func compareRounds(a, b ReviewRecord) int {
	return cmp.Or(cmp.Compare(a.Round, b.Round), compareStores(a, b))
}

func compareStores(a, b ReviewRecord) int {
	return cmp.Or(a.StoredAt.Compare(b.StoredAt), cmp.Compare(a.SessionID.String(), b.SessionID.String()),
		cmp.Compare(a.Path, b.Path), cmp.Compare(a.Version, b.Version), cmp.Compare(a.Offset, b.Offset))
}

type ReviewRecordPR struct {
	Key     string
	Records []ReviewRecord
}

func ReviewRecordsByPR(records []ReviewRecord) []ReviewRecordPR {
	type file struct {
		session uuid.UUID
		path    string
	}
	type round struct {
		session uuid.UUID
		pr      string
		round   uint32
	}
	highest := map[file]uint32{}
	for _, r := range records {
		f := file{r.SessionID, r.Path}
		highest[f] = max(highest[f], r.Version)
	}
	last := map[round]ReviewRecord{}
	for _, r := range records {
		if r.Version != highest[file{r.SessionID, r.Path}] {
			continue
		}
		k := round{r.SessionID, r.PR, r.Round}
		if l, ok := last[k]; !ok || cmp.Or(cmp.Compare(r.Path, l.Path), cmp.Compare(r.Offset, l.Offset)) > 0 {
			last[k] = r
		}
	}
	index := map[string]int{}
	var prs []ReviewRecordPR
	for _, r := range records {
		if last[round{r.SessionID, r.PR, r.Round}].ID != r.ID {
			continue
		}
		i, ok := index[r.Key()]
		if !ok {
			i = len(prs)
			index[r.Key()] = i
			prs = append(prs, ReviewRecordPR{Key: r.Key()})
		}
		prs[i].Records = append(prs[i].Records, r)
	}
	for i := range prs {
		slices.SortFunc(prs[i].Records, func(a, b ReviewRecord) int { return compareRounds(b, a) })
	}
	slices.SortFunc(prs, func(a, b ReviewRecordPR) int { return compareStores(b.Records[0], a.Records[0]) })
	return prs
}

func LatestBySession(prs []ReviewRecordPR) map[uuid.UUID]ReviewRecord {
	latest := map[uuid.UUID]ReviewRecord{}
	for _, pr := range prs {
		for _, r := range pr.Records {
			if last, ok := latest[r.SessionID]; !ok || compareStores(r, last) > 0 {
				latest[r.SessionID] = r
			}
		}
	}
	return latest
}

func (s *ClickHouseLogs) insertReviewRecords(ctx context.Context, projectID uint32, records []ReviewRecord) error {
	block, err := s.conn.PrepareBatch(ctx, `INSERT INTO review_records (project_id, day, stored_at, session_id, path,
		version, offset, id, pr, round, title, findings, fixed, missed, confirmations_not_given, record)`)
	if err != nil {
		return err
	}
	defer block.Abort()
	for _, r := range records {
		stored := r.StoredAt.UTC()
		if err := block.Append(projectID, LogDay(stored), stored, r.SessionID, r.Path, r.Version, r.Offset, r.ID, r.PR,
			r.Round, r.Title, r.Summary.Findings, r.Summary.Fixed, r.Summary.Missed, r.Summary.NotGiven, r.Record); err != nil {
			return err
		}
	}
	return block.Send()
}

func (s *ClickHouseLogs) ReviewRecords(ctx context.Context, projectID uint32) ([]ReviewRecord, error) {
	return s.readReviewRecords(ctx, "", projectID)
}

func (s *ClickHouseLogs) ReviewRecordsOfSessions(ctx context.Context, projectID uint32, ids []uuid.UUID) ([]ReviewRecord, error) {
	return s.readReviewRecords(ctx, " AND session_id IN ?", projectID, ids)
}

func (s *ClickHouseLogs) readReviewRecords(ctx context.Context, and string, args ...any) ([]ReviewRecord, error) {
	rows, err := s.conn.Query(ctx, `SELECT id, session_id, path, version, offset, stored_at, pr, round, title,
		findings, fixed, missed, confirmations_not_given FROM review_records FINAL WHERE project_id = ?`+and, args...)
	if err != nil {
		return nil, fmt.Errorf("read review records: %w", err)
	}
	defer rows.Close()
	var records []ReviewRecord
	for rows.Next() {
		var r ReviewRecord
		if err := rows.Scan(&r.ID, &r.SessionID, &r.Path, &r.Version, &r.Offset, &r.StoredAt, &r.PR, &r.Round, &r.Title,
			&r.Summary.Findings, &r.Summary.Fixed, &r.Summary.Missed, &r.Summary.NotGiven); err != nil {
			return nil, fmt.Errorf("read review records: %w", err)
		}
		r.StoredAt = r.StoredAt.UTC()
		records = append(records, r)
	}
	return records, rows.Err()
}

func (s *ClickHouseLogs) ReviewRecordJSON(ctx context.Context, projectID uint32, id uuid.UUID) (string, bool, error) {
	rows, err := s.conn.Query(ctx, `SELECT record FROM review_records WHERE project_id = ? AND id = ? LIMIT 1`, projectID, id)
	if err != nil {
		return "", false, fmt.Errorf("read review record: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return "", false, rows.Err()
	}
	var record string
	if err := rows.Scan(&record); err != nil {
		return "", false, fmt.Errorf("read review record: %w", err)
	}
	return record, true, nil
}
