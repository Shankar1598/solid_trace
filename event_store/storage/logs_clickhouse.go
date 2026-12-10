package storage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
)

const logsDedupWindow = 10000

var logsTableMigration = clickHouseMigration{version: 301, statements: []string{
	// MATERIALIZED keeps search_text out of SELECT *. ClickHouse's order of
	// UUIDs is not the order of their bytes.
	`CREATE TABLE IF NOT EXISTS logs (
		project_id UInt32,
		id UUID,
		time DateTime64(6, 'UTC'),
		level LowCardinality(Nullable(String)),
		service LowCardinality(String),
		environment LowCardinality(Nullable(String)),
		message String CODEC(ZSTD(1)),
		trace_id Nullable(String),
		span_id Nullable(String),
		batch UUID,
		file LowCardinality(String),
		attributes JSON,
		attrs_json Map(LowCardinality(String), String),
		search_text String MATERIALIZED '' CODEC(ZSTD(1)),
		INDEX batch_order toUInt128(batch) TYPE minmax GRANULARITY 1
	) ENGINE = MergeTree
	PARTITION BY (project_id, toDate(time))
	ORDER BY (project_id, service, file, time)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `', non_replicated_deduplication_window = ` + fmt.Sprint(logsDedupWindow),
	// SummingMergeTree drops a row whose sum is 0.
	`CREATE TABLE IF NOT EXISTS log_key_counts (
		project_id UInt32,
		day Date,
		type LowCardinality(String),
		key String,
		logs Int64
	) ENGINE = SummingMergeTree(logs)
	PARTITION BY (project_id, day)
	ORDER BY (project_id, day, type, key)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `', non_replicated_deduplication_window = ` + fmt.Sprint(logsDedupWindow),
	`CREATE TABLE IF NOT EXISTS logs_try AS logs ENGINE = Null`,
}}

const logsColumnList = "project_id, id, time, level, service, environment, message, trace_id, span_id, batch, file, attributes, attrs_json, search_text"

type ClickHouseLogs struct {
	conn   driver.Conn
	pebble *PebbleWriter
	bucket bool

	countsMu sync.Mutex
	counts   map[projectDay]map[typedKey]int64

	bins        atomic.Pointer[binCache]
	generations generations

	old *oldLogFiles
}

type projectDay struct {
	projectID uint32
	day       time.Time
}

const keptCountDays = 64

func NewClickHouseLogs(ch *ClickHouse, pebble *PebbleWriter) *ClickHouseLogs {
	return &ClickHouseLogs{conn: ch.Conn(), pebble: pebble, bucket: ch.HasBucket(), counts: map[projectDay]map[typedKey]int64{}}
}

func (s *ClickHouseLogs) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), clickHousePingTimeout)
	defer cancel()
	return s.conn.Ping(ctx)
}

func (s *ClickHouseLogs) LogIngestCursor(projectID uint32) (uuid.UUID, error) {
	return s.pebble.LogIngestCursor(projectID)
}

type LogInsert struct {
	After, UpTo   uuid.UUID
	Batches       []LogBatch
	Again         bool
	Dropped       map[LogSource]int64
	Range         string
	AgentSessions []AgentSessionDay
	ReviewRecords []ReviewRecord
}

func (i LogInsert) token(projectID uint32) string {
	if i.Range != "" {
		return fmt.Sprintf("logs-%s-%d-%s-%s", i.Range, projectID, i.After, i.UpTo)
	}
	return fmt.Sprintf("logs-%d-%s-%s", projectID, i.After, i.UpTo)
}

var ErrUnstorableLog = errors.New("log can't be stored")

// Logs' times must lie in the days a partition can name: a Date holds days
// from 1970 to 2149.
var (
	firstStorableTime = time.Unix(0, 0).UTC()
	endOfStorableTime = time.Date(2149, 6, 1, 0, 0, 0, 0, time.UTC)
)

func checkStorable(batches []LogBatch) error {
	for _, batch := range batches {
		for _, log := range batch.Logs {
			if log.Time.Before(firstStorableTime) || !log.Time.Before(endOfStorableTime) {
				return fmt.Errorf("%w: its time %s is outside %s to %s", ErrUnstorableLog,
					log.Time.Format(time.RFC3339), firstStorableTime.Format(time.DateOnly), endOfStorableTime.Format(time.DateOnly))
			}
		}
	}
	return nil
}

func (s *ClickHouseLogs) InsertLogBatches(projectID uint32, insert LogInsert) error {
	if err := checkStorable(insert.Batches); err != nil {
		return err
	}
	ctx := insertContext(insert.token(projectID))
	rows := 0
	for _, batch := range insert.Batches {
		rows += len(batch.Logs)
	}
	if rows > 0 {
		err := s.insertLogs(ctx, "logs", projectID, insert.Batches)
		s.generations.bump(projectID, insert.Batches)
		if err != nil {
			return fmt.Errorf("insert logs: %w", err)
		}
		if err := s.insertKeyCounts(ctx, projectID, insert); err != nil {
			return fmt.Errorf("insert key counts: %w", err)
		}
	}
	if err := s.insertSourceCounts(ctx, projectID, insert); err != nil {
		return fmt.Errorf("insert Source counts: %w", err)
	}
	if len(insert.AgentSessions) > 0 {
		if err := s.insertAgentSessions(ctx, projectID, insert.AgentSessions); err != nil {
			return fmt.Errorf("insert agent sessions: %w", err)
		}
	}
	if len(insert.ReviewRecords) > 0 {
		if err := s.insertReviewRecords(ctx, projectID, insert.ReviewRecords); err != nil {
			return fmt.Errorf("insert review records: %w", err)
		}
	}
	return nil
}

func (s *ClickHouseLogs) TryLogBatches(projectID uint32, batches []LogBatch) error {
	if err := checkStorable(batches); err != nil {
		return err
	}
	return s.insertLogs(insertContext(""), "logs_try", projectID, batches)
}

// insertContext carries an insert's settings: synchronous, so that a Log is
// in ClickHouse once the insert returns; one thread, so that the insert's
// blocks, and their dedup tokens, are the same each time; and the dedup
// token, if any.
func insertContext(token string) context.Context {
	settings := clickhouse.Settings{
		"async_insert":                      0,
		"max_insert_threads":                1,
		"insert_allow_materialized_columns": 1,
	}
	if token != "" {
		settings["insert_deduplication_token"] = token
	}
	return clickhouse.Context(context.Background(), clickhouse.WithSettings(settings))
}

func (s *ClickHouseLogs) insertLogs(ctx context.Context, table string, projectID uint32, batches []LogBatch) error {
	block, err := s.conn.PrepareBatch(ctx, "INSERT INTO "+table+" ("+logsColumnList+")")
	if err != nil {
		return err
	}
	defer block.Abort()
	for _, batch := range batches {
		for _, log := range batch.Logs {
			if err := block.Append(logRow(projectID, batch.ID, log)...); err != nil {
				return err
			}
		}
	}
	return block.Send()
}

// ClickHouse reads JSON text as Int64 or dates.
func logRow(projectID uint32, batch uuid.UUID, log models.Log) []any {
	attributes := chcol.NewJSON()
	strs := make([]string, 0, len(log.Attributes.String))
	for _, key := range slices.Sorted(maps.Keys(log.Attributes.String)) {
		value := log.Attributes.String[key]
		attributes.SetValueAtPath(key, chcol.NewDynamicWithType(value, "String"))
		strs = append(strs, value)
	}
	for key, value := range log.Attributes.Number {
		attributes.SetValueAtPath(key, chcol.NewDynamicWithType(value, "Float64"))
	}
	for key, value := range log.Attributes.Bool {
		attributes.SetValueAtPath(key, chcol.NewDynamicWithType(value, "Bool"))
	}
	json := log.Attributes.JSON
	if json == nil {
		json = map[string]string{}
	}
	return []any{
		projectID,
		log.ID,
		log.Time,
		nullIfEmptyString(log.Level),
		log.Service,
		nullIfEmptyString(log.Environment),
		log.Message,
		nullIfEmptyString(log.TraceID),
		nullIfEmptyString(log.SpanID),
		batch,
		log.Attributes.String["file"],
		attributes,
		json,
		strings.Join(strs, "\x00"),
	}
}

func nullIfEmptyString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *ClickHouseLogs) insertKeyCounts(ctx context.Context, projectID uint32, insert LogInsert) error {
	byDay := map[time.Time]map[typedKey]int64{}
	for _, batch := range insert.Batches {
		for _, log := range batch.Logs {
			day := LogDay(log.Time)
			for _, key := range logKeys(log) {
				if byDay[day] == nil {
					byDay[day] = map[typedKey]int64{}
				}
				byDay[day][key]++
			}
		}
	}
	if len(byDay) == 0 {
		return nil
	}

	s.countsMu.Lock()
	defer s.countsMu.Unlock()
	merged := map[time.Time]map[typedKey]int64{}
	block, err := s.conn.PrepareBatch(ctx, "INSERT INTO log_key_counts (project_id, day, type, key, logs)")
	if err != nil {
		return err
	}
	defer block.Abort()
	for _, day := range slices.SortedFunc(maps.Keys(byDay), time.Time.Compare) {
		counts, err := s.dayCounts(ctx, projectID, day)
		if err != nil {
			return err
		}
		before := maps.Clone(counts)
		changed, evicted := mergeKeyCounts(counts, byDay[day], keyCountsKept)
		merged[day] = counts
		slices.SortFunc(changed, typedKey.compare)
		for _, key := range changed {
			if err := block.Append(projectID, day, string(key.Type), key.Key, counts[key]-before[key]); err != nil {
				return err
			}
		}
		slices.SortFunc(evicted, typedKey.compare)
		for _, key := range evicted {
			if n := before[key]; n != 0 {
				if err := block.Append(projectID, day, string(key.Type), key.Key, -n); err != nil {
					return err
				}
			}
		}
	}
	if err := block.Send(); err != nil {
		return err
	}
	for day, counts := range merged {
		if insert.Again {
			delete(s.counts, projectDay{projectID, day})
		} else {
			s.counts[projectDay{projectID, day}] = counts
		}
	}
	if len(s.counts) > keptCountDays {
		for kept := range s.counts {
			if _, touched := merged[kept.day]; !touched || kept.projectID != projectID {
				delete(s.counts, kept)
			}
		}
	}
	return nil
}

func (s *ClickHouseLogs) dayCounts(ctx context.Context, projectID uint32, day time.Time) (map[typedKey]int64, error) {
	if counts, ok := s.counts[projectDay{projectID, day}]; ok {
		return maps.Clone(counts), nil
	}
	rows, err := s.conn.Query(ctx, `
		SELECT type, key, sum(logs) AS logs FROM log_key_counts
		WHERE project_id = ? AND day = toDate(?)
		GROUP BY type, key
		HAVING logs != 0`, projectID, dayString(day))
	if err != nil {
		return nil, fmt.Errorf("read key counts: %w", err)
	}
	defer rows.Close()
	counts := map[typedKey]int64{}
	for rows.Next() {
		var (
			kind, key string
			logs      int64
		)
		if err := rows.Scan(&kind, &key, &logs); err != nil {
			return nil, err
		}
		counts[typedKey{AttributeType(kind), key}] = logs
	}
	return counts, rows.Err()
}

var clickHouseStoreFailureCodes = map[int32]bool{
	chTimeoutExceeded:            true,
	chTooManySimultaneousQueries: true,
	chSocketTimeout:              true,
	chNetworkError:               true,
	chAborted:                    true,
	chMemoryLimitExceeded:        true,
	chNotEnoughSpace:             true,
	chTooManyParts:               true,
	chQueryWasCancelled:          true,
}

func StoreFailure(err error) bool {
	exception, ok := clickHouseException(err)
	return ok && clickHouseStoreFailureCodes[exception.Code]
}
