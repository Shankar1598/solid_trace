package storage

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/google/uuid"
	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/chsql"
	"github.com/solidtrace/event_store/pkg/logger"
)

var oldLogFilesMigration = clickHouseMigration{version: 901, statements: []string{
	`CREATE TABLE IF NOT EXISTS old_log_files (
		project_id UInt32,
		day Date,
		hour UInt8,
		name String,
		key String,
		min_time Nullable(DateTime64(6, 'UTC')),
		max_time Nullable(DateTime64(6, 'UTC')),
		batch_max Nullable(UUID),
		local Bool,
		remote Bool
	) ENGINE = MergeTree
	ORDER BY (project_id, day, hour, name)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `'`,
	`CREATE TABLE IF NOT EXISTS old_log_promoted_sets (
		project_id UInt32,
		day Date,
		type LowCardinality(String),
		key String,
		column_name String,
		partway Bool
	) ENGINE = MergeTree
	ORDER BY (project_id, day, type, key)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `'`,
	`CREATE TABLE IF NOT EXISTS old_log_key_counts (
		project_id UInt32,
		day Date,
		type LowCardinality(String),
		key String,
		logs Int64
	) ENGINE = MergeTree
	ORDER BY (project_id, day, type, key)
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `'`,
	`CREATE TABLE IF NOT EXISTS old_log_marker (
		release String,
		prepared_at Nullable(DateTime64(6, 'UTC')),
		recorded_at DateTime64(6, 'UTC') DEFAULT now64(6)
	) ENGINE = MergeTree
	ORDER BY tuple()
	SETTINGS storage_policy = '` + ClickHouseStoragePolicy + `'`,
}}

type OldLogFiles struct {
	LogsDuckDB string
	LocalDir   string
	// ClickHouseDir is the same store as ClickHouse's file() reads it,
	// relative to its user_files_path: "" when the store is mounted there,
	// as in Compose and bin/clickhouse-dev.
	ClickHouseDir string
	Bucket        *config.ObjectStore
}

type oldLogFilesMarker struct {
	Release    string    `json:"release"`
	PreparedAt time.Time `json:"prepared_at"`
}

func (m oldLogFilesMarker) same(other oldLogFilesMarker) bool {
	return m.Release == other.Release && m.PreparedAt.Truncate(time.Microsecond).Equal(other.PreparedAt.Truncate(time.Microsecond))
}

func (cfg OldLogFiles) preparedDir() string {
	if cfg.LogsDuckDB == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(cfg.LogsDuckDB), "prepared")
}

const oldLogFilesMarkerFile = "marker.json"

var errUnprepared = errors.New("stop the stack and run `event_store prepare-clickhouse` from the last DuckDB release's image " +
	"(deploy/install does this when it upgrades), then start again")

func (s *ClickHouseLogs) UseOldLogFiles(cfg OldLogFiles) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	old := &oldLogFiles{conn: s.conn, cfg: cfg}
	if cfg.Bucket != nil {
		old.objects = NewObjectStore(cfg.Bucket)
	}

	marker, err := readOldLogFilesMarker(cfg.preparedDir())
	if err != nil {
		return err
	}
	loaded, recorded, err := old.loadedMarker(ctx)
	if err != nil {
		return err
	}
	duckDB, err := fileExists(cfg.LogsDuckDB)
	if err != nil {
		return err
	}
	switch {
	case marker != nil && (loaded == nil || !loaded.same(*marker)):
		if err := old.load(ctx, s.pebble, *marker); err != nil {
			return fmt.Errorf("load the Logs from before the switch, prepared in %s: %w", cfg.preparedDir(), err)
		}
	case marker == nil && duckDB:
		return fmt.Errorf("%s holds the DuckDB release's Logs, and %s has no marker that they were prepared for ClickHouse: %w",
			cfg.LogsDuckDB, cfg.preparedDir(), errUnprepared)
	case !recorded:
		if err := old.recordMarker(ctx, nil); err != nil {
			return err
		}
	}
	if old.state, err = old.readState(ctx); err != nil {
		return err
	}
	if unread := old.state.inBucket(); unread > 0 && cfg.Bucket == nil {
		logger.L.Warn("Old Log files in a bucket that is no longer configured aren't read", "files", unread)
	}
	if len(old.state.files) > 0 {
		s.old = old
	}
	return nil
}

func fileExists(path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func readOldLogFilesMarker(dir string) (*oldLogFilesMarker, error) {
	if dir == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, oldLogFilesMarkerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var marker oldLogFilesMarker
	if err := json.Unmarshal(raw, &marker); err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Join(dir, oldLogFilesMarkerFile), err)
	}
	marker.PreparedAt = marker.PreparedAt.UTC()
	return &marker, nil
}

type oldLogFiles struct {
	conn    driver.Conn
	cfg     OldLogFiles
	objects ObjectStore

	mu    sync.RWMutex
	state oldState
}

func (o *oldLogFiles) loadedMarker(ctx context.Context) (*oldLogFilesMarker, bool, error) {
	rows, err := o.conn.Query(ctx, "SELECT release, prepared_at FROM old_log_marker ORDER BY recorded_at DESC LIMIT 1")
	if err != nil {
		return nil, false, fmt.Errorf("read the marker of the Logs from before the switch: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, false, rows.Err()
	}
	var (
		release    string
		preparedAt *time.Time
	)
	if err := rows.Scan(&release, &preparedAt); err != nil {
		return nil, false, err
	}
	if preparedAt == nil {
		return nil, true, nil
	}
	return &oldLogFilesMarker{Release: release, PreparedAt: preparedAt.UTC()}, true, nil
}

func (o *oldLogFiles) recordMarker(ctx context.Context, marker *oldLogFilesMarker) error {
	if err := o.conn.Exec(ctx, "TRUNCATE TABLE old_log_marker"); err != nil {
		return err
	}
	if marker == nil {
		return o.conn.Exec(ctx, "INSERT INTO old_log_marker (release, prepared_at) VALUES ('', NULL)")
	}
	return o.conn.Exec(ctx, "INSERT INTO old_log_marker (release, prepared_at) VALUES (?, ?)", marker.Release, marker.PreparedAt)
}

var preparedTables = []struct{ file, table, columns, read string }{
	{"log_files.parquet", "old_log_files",
		"project_id, day, hour, name, key, min_time, max_time, batch_max, local, remote",
		"SELECT project_id, day, hour, name, key, min_time, max_time, toUUIDOrNull(batch_max), local, remote FROM %s"},
	{"log_promoted_sets.parquet", "old_log_promoted_sets",
		"project_id, day, type, key, column_name, partway",
		"SELECT project_id, day, type, key, `column`, partway FROM %s"},
	{"log_key_counts.parquet", "old_log_key_counts",
		"project_id, day, type, key, logs",
		"SELECT project_id, day, type, key, logs FROM %s"},
}

const preparedCursors = "log_processing_cursors.parquet"

const preparedData = "format(Parquet, base64Decode({prepared:String}))"

func (o *oldLogFiles) withPrepared(ctx context.Context, file string) (context.Context, error) {
	raw, err := os.ReadFile(filepath.Join(o.cfg.preparedDir(), file))
	if err != nil {
		return nil, err
	}
	return clickhouse.Context(ctx, clickhouse.WithParameters(clickhouse.Parameters{"prepared": base64.StdEncoding.EncodeToString(raw)})), nil
}

func (o *oldLogFiles) load(ctx context.Context, pebble *PebbleWriter, marker oldLogFilesMarker) error {
	for _, prepared := range preparedTables {
		withFile, err := o.withPrepared(ctx, prepared.file)
		if err != nil {
			return err
		}
		if err := o.conn.Exec(ctx, "TRUNCATE TABLE "+prepared.table); err != nil {
			return err
		}
		insert := fmt.Sprintf("INSERT INTO %s (%s) %s", prepared.table, prepared.columns, fmt.Sprintf(prepared.read, preparedData))
		if err := o.conn.Exec(withFile, insert); err != nil {
			return fmt.Errorf("load %s: %w", prepared.file, err)
		}
	}
	if err := o.loadCursors(ctx, pebble); err != nil {
		return fmt.Errorf("load %s: %w", preparedCursors, err)
	}
	if err := o.recordMarker(ctx, &marker); err != nil {
		return err
	}
	logger.L.Info("Loaded the Logs from before the switch to ClickHouse", "release", marker.Release, "prepared_at", marker.PreparedAt)
	return nil
}

func (o *oldLogFiles) loadCursors(ctx context.Context, pebble *PebbleWriter) error {
	withFile, err := o.withPrepared(ctx, preparedCursors)
	if err != nil {
		return err
	}
	rows, err := o.conn.Query(withFile, "SELECT CAST(project_id AS UInt32), CAST(batch_id AS String) FROM "+preparedData)
	if err != nil {
		return err
	}
	defer rows.Close()
	ahead := map[uint32]uuid.UUID{}
	for rows.Next() {
		var (
			projectID uint32
			batch     string
		)
		if err := rows.Scan(&projectID, &batch); err != nil {
			return err
		}
		prepared, err := uuid.Parse(batch)
		if err != nil {
			return fmt.Errorf("Project %d's cursor %q: %w", projectID, batch, err)
		}
		cursor, err := pebble.LogProcessingCursor(projectID)
		if err != nil {
			return err
		}
		if bytes.Compare(prepared[:], cursor[:]) > 0 {
			ahead[projectID] = prepared
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return pebble.SetLogProcessingCursors(ahead)
}

type oldLogFile struct {
	day      time.Time
	key      string
	from, to time.Time
	local    bool
	remote   bool
	batchMax *uuid.UUID
}

type oldPromotedKey struct {
	typ     AttributeType
	key     string
	column  string
	partway bool
}

var oldKeyPattern = regexp.MustCompile(`^project=[0-9]+/day=[0-9]{4}-[0-9]{2}-[0-9]{2}/hour=[0-9]{2}/[a-z0-9-]+\.parquet$`)

type oldState struct {
	files map[uint32][]oldLogFile
	sets  map[projectDay][]oldPromotedKey
}

func (state oldState) inBucket() int {
	n := 0
	for _, files := range state.files {
		for _, file := range files {
			if !file.local {
				n++
			}
		}
	}
	return n
}

func (o *oldLogFiles) readState(ctx context.Context) (oldState, error) {
	state := oldState{files: map[uint32][]oldLogFile{}, sets: map[projectDay][]oldPromotedKey{}}
	rows, err := o.conn.Query(ctx, `SELECT project_id, day, hour, key, min_time, max_time, local, remote, batch_max
		FROM old_log_files ORDER BY project_id, day, hour, name`)
	if err != nil {
		return state, fmt.Errorf("read the old Log files: %w", err)
	}
	defer rows.Close()
	lost := 0
	for rows.Next() {
		var (
			projectID  uint32
			file       oldLogFile
			hour       uint8
			minT, maxT *time.Time
		)
		if err := rows.Scan(&projectID, &file.day, &hour, &file.key, &minT, &maxT, &file.local, &file.remote, &file.batchMax); err != nil {
			return state, err
		}
		if !oldKeyPattern.MatchString(file.key) {
			return state, fmt.Errorf("old Log file %q isn't named as prepare-clickhouse names them", file.key)
		}
		if file.local && !o.hasLocalCopy(file.key) {
			// Read from the bucket, if it has the file: file() would skip
			// it.
			if file.local = false; !file.remote {
				lost++
			}
		}
		file.day = LogDay(file.day)
		file.from = file.day.Add(time.Duration(hour) * time.Hour)
		file.to = file.from.Add(time.Hour)
		if minT != nil && maxT != nil {
			file.from, file.to = minT.UTC(), maxT.UTC().Add(time.Microsecond)
		}
		state.files[projectID] = append(state.files[projectID], file)
	}
	if err := rows.Err(); err != nil {
		return state, err
	}
	if lost > 0 {
		logger.L.Warn("Old Log files with no local copy left and none in the bucket aren't read", "files", lost, "dir", o.cfg.LocalDir)
	}

	sets, err := o.conn.Query(ctx, `SELECT project_id, day, type, key, column_name, partway
		FROM old_log_promoted_sets ORDER BY project_id, day, type, key`)
	if err != nil {
		return state, fmt.Errorf("read the old promoted sets: %w", err)
	}
	defer sets.Close()
	for sets.Next() {
		var (
			day      projectDay
			promoted oldPromotedKey
			typ      string
		)
		if err := sets.Scan(&day.projectID, &day.day, &typ, &promoted.key, &promoted.column, &promoted.partway); err != nil {
			return state, err
		}
		promoted.typ = AttributeType(typ)
		day.day = LogDay(day.day)
		state.sets[day] = append(state.sets[day], promoted)
	}
	return state, sets.Err()
}

func (o *oldLogFiles) hasLocalCopy(key string) bool {
	if o.cfg.LocalDir == "" {
		return true
	}
	_, err := os.Stat(filepath.Join(o.cfg.LocalDir, filepath.FromSlash(key)))
	return !errors.Is(err, fs.ErrNotExist)
}

type oldSource struct {
	day   time.Time
	set   []oldPromotedKey
	local bool
	keys  []string
}

func (o *oldLogFiles) sources(projectID uint32, keep func(oldLogFile) bool) []oldSource {
	if o == nil {
		return nil
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	var files []oldLogFile
	for _, file := range o.state.files[projectID] {
		if keep(file) && (file.local || (file.remote && o.cfg.Bucket != nil)) {
			files = append(files, file)
		}
	}
	slices.SortStableFunc(files, func(a, b oldLogFile) int {
		return cmp.Or(a.day.Compare(b.day), compareBool(a.local, b.local))
	})
	var sources []oldSource
	for _, file := range files {
		if n := len(sources); n > 0 && sources[n-1].day.Equal(file.day) && sources[n-1].local == file.local {
			sources[n-1].keys = append(sources[n-1].keys, file.key)
			continue
		}
		set := o.state.sets[projectDay{projectID, file.day}]
		sources = append(sources, oldSource{day: file.day, set: set, local: file.local, keys: []string{file.key}})
	}
	return sources
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func inSpans(spans ...timeSpan) func(oldLogFile) bool {
	return func(file oldLogFile) bool {
		for _, span := range spans {
			if file.from.Before(span.to) && span.from.Before(file.to) {
				return true
			}
		}
		return false
	}
}

// Paths look hive-partitioned, but their parts aren't columns.
const oldFileSettings = " SETTINGS use_hive_partitioning = 0, s3_ignore_file_doesnt_exist = 1, input_format_parquet_allow_missing_columns = 1"

// DuckDB wrote UUID statistics in byte order, which ClickHouse's UUID order
// doesn't keep, so a filter on them as UUIDs fails the file's statistics
// check.
func (o *oldLogFiles) table(src oldSource) string {
	glob := "{" + strings.Join(src.keys, ",") + "}"
	structure := chsql.String(oldFileStructure(src.set))
	var files string
	if src.local {
		files = fmt.Sprintf("file(%s, 'Parquet', %s)", chsql.String(path.Join(o.cfg.ClickHouseDir, glob)), structure)
	} else {
		key := "NOSIGN"
		if o.cfg.Bucket.KeyID != "" {
			key = "{old_files_key_id:String}, {old_files_secret:String}"
		}
		files = fmt.Sprintf("s3(%s, %s, 'Parquet', %s)", chsql.String(oldBucketURL(o.cfg.Bucket)+glob), key, structure)
	}
	return "(SELECT * REPLACE (toUUID(UUIDNumToString(id)) AS id, toUUIDOrNull(UUIDNumToString(batch)) AS batch), _path FROM " + files + ")"
}

func (o *oldLogFiles) withBucketKey(ctx context.Context) context.Context {
	if o == nil || o.cfg.Bucket == nil || o.cfg.Bucket.KeyID == "" {
		return ctx
	}
	return clickhouse.Context(ctx, clickhouse.WithParameters(clickhouse.Parameters{
		"old_files_key_id": o.cfg.Bucket.KeyID,
		"old_files_secret": o.cfg.Bucket.Secret,
	}))
}

const logObjectPrefix = "logs/"

func oldBucketURL(bucket *config.ObjectStore) string {
	key := bucket.Prefix + logObjectPrefix
	if bucket.Endpoint == "" {
		return fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s", bucket.Bucket, bucket.Region, key)
	}
	return bucket.Endpoint + "/" + bucket.Bucket + "/" + key
}

func oldFileStructure(set []oldPromotedKey) string {
	columns := []string{
		"id FixedString(16)", "time DateTime64(6, 'UTC')",
		"level Nullable(String)", "message Nullable(String)", "service Nullable(String)",
		"environment Nullable(String)", "trace_id Nullable(String)", "span_id Nullable(String)",
		"batch Nullable(FixedString(16))",
		"attrs_string Map(String, String)", "attrs_number Map(String, Float64)",
		"attrs_bool Map(String, Bool)", "attrs_json Map(String, String)",
	}
	for _, promoted := range set {
		columns = append(columns, chsql.Identifier(promoted.column)+" Nullable("+attributeTypes[promoted.typ]+")")
	}
	return strings.Join(columns, ", ")
}

type oldDay struct {
	set []oldPromotedKey
}

func (d oldDay) Column(name string) string { return chsql.Identifier(name) }

func (d oldDay) StringColumn(string) (string, bool) { return "", false }

func (d oldDay) BuiltIn(name string) string {
	switch name {
	case "service", "message":
		return "ifNull(" + chsql.Identifier(name) + ", '')"
	}
	return chsql.Identifier(name)
}

func (d oldDay) Attribute(t AttributeType, key string) string {
	if t == JSONAttribute {
		return jsonAttribute("attrs_json", key)
	}
	m := "attrs_" + string(t)
	inMap := "if(mapContains(" + m + ", " + chsql.String(key) + "), " + m + "[" + chsql.String(key) + "], NULL)"
	for _, promoted := range d.set {
		if promoted.typ != t || promoted.key != key {
			continue
		}
		if promoted.partway {
			return "coalesce(" + chsql.Identifier(promoted.column) + ", " + inMap + ")"
		}
		return chsql.Identifier(promoted.column)
	}
	return inMap
}

func (d oldDay) SearchText() string {
	parts := []string{"arrayStringConcat(mapValues(attrs_string), '\\0')"}
	for _, promoted := range d.set {
		if promoted.typ == StringAttribute {
			parts = append(parts, "ifNull("+chsql.Identifier(promoted.column)+", '')")
		}
	}
	return "concatWithSeparator('\\0', " + strings.Join(parts, ", ") + ")"
}

func (src oldSource) columns() LogColumns {
	return oldDay{set: src.set}
}

func (src oldSource) where(conditions []string, where func(LogColumns) Filter) string {
	if where != nil {
		filter := where(src.columns())
		for _, part := range []string{filter.Rest, filter.Message} {
			if part != "" {
				conditions = append(conditions, "("+part+")")
			}
		}
	}
	return "WHERE " + strings.Join(conditions, " AND ")
}

func (o *oldLogFiles) span(projectID uint32, from, to time.Time) (oldest, newest time.Time, ok bool) {
	if o == nil {
		return
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	keep := inSpans(timeSpan{from, to})
	for _, file := range o.state.files[projectID] {
		if !keep(file) {
			continue
		}
		first, last := latestTime(file.from, from), earliestTime(file.to, to).Add(-time.Microsecond)
		if !ok || first.Before(oldest) {
			oldest = first
		}
		if !ok || last.After(newest) {
			newest = last
		}
		ok = true
	}
	return oldest, newest, ok
}

func (o *oldLogFiles) end(projectID uint32, from, to time.Time) (time.Time, bool) {
	_, newest, ok := o.span(projectID, from, to)
	return newest.Add(time.Microsecond), ok
}

func (src oldSource) logColumns() string {
	list := []string{"id", "time", "level", "ifNull(message, '')", "ifNull(service, '')", "environment", "trace_id", "span_id",
		"attrs_string", "attrs_number", "attrs_bool", "attrs_json"}
	for i, t := range []AttributeType{StringAttribute, NumberAttribute, BoolAttribute} {
		var keys, values []string
		for _, promoted := range src.set {
			if promoted.typ == t {
				keys = append(keys, chsql.String(promoted.key))
				values = append(values, chsql.Identifier(promoted.column))
			}
		}
		list = append(list,
			fmt.Sprintf("CAST([%s] AS Array(String)) AS promoted_keys_%d", strings.Join(keys, ", "), i),
			fmt.Sprintf("CAST([%s] AS Array(Nullable(%s))) AS promoted_values_%d", strings.Join(values, ", "), attributeTypes[t], i))
	}
	return strings.Join(list, ", ")
}

func (o *oldLogFiles) tableSources(scan TableScan, spans []timeSpan) string {
	var union strings.Builder
	for _, src := range o.sources(scan.ProjectID, inSpans(spans...)) {
		fmt.Fprintf(&union, "\nUNION ALL\n(SELECT %s FROM %s %s%s)",
			scan.Select(src.columns()), o.table(src), src.where([]string{timeSpans(spans)}, scan.Where), oldFileSettings)
	}
	return union.String()
}

func (o *oldLogFiles) scanLogs(ctx context.Context, projectID uint32, from, to time.Time, conditions []string, where func(LogColumns) Filter, limit int) ([]models.Log, error) {
	sources := o.sources(projectID, inSpans(timeSpan{from, to}))
	if len(sources) == 0 || limit <= 0 {
		return nil, nil
	}
	conditions = append(conditions, timeSpans([]timeSpan{{from, to}}))
	return o.newestLogs(ctx, sources, conditions, where, limit)
}

// ClickHouse reads lazily only from its own tables.
func (o *oldLogFiles) newestLogs(ctx context.Context, sources []oldSource, conditions []string, where func(LogColumns) Filter, limit int) (logs []models.Log, err error) {
	order := fmt.Sprintf("ORDER BY %s LIMIT %d", logsNewestFirst, limit)
	query := "SELECT time, id, _path FROM (" + o.union(sources, func(oldSource) string { return "time, id, _path" }, conditions, where) + ") " + order
	began := time.Now()
	rows, err := o.conn.Query(o.withBucketKey(ctx), query)
	if err != nil {
		recordStatement(ctx, query, began, err)
		return nil, err
	}
	var (
		ids        []string
		paths      []string
		first, end time.Time
	)
	for rows.Next() {
		var (
			at   time.Time
			id   uuid.UUID
			path string
		)
		if err = rows.Scan(&at, &id, &path); err != nil {
			break
		}
		ids, paths = append(ids, chsql.UUID(id)), append(paths, strings.ReplaceAll(path, "//", "/"))
		if first.IsZero() || at.Before(first) {
			first = at
		}
		end = latestTime(end, at.Add(time.Microsecond))
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	recordStatement(ctx, query, began, err)
	if err != nil || len(ids) == 0 {
		return nil, err
	}

	var holding []oldSource
	for _, src := range sources {
		src.keys = slices.DeleteFunc(slices.Clone(src.keys), func(key string) bool {
			return !slices.ContainsFunc(paths, func(path string) bool { return strings.HasSuffix(path, "/"+key) })
		})
		if len(src.keys) > 0 {
			holding = append(holding, src)
		}
	}
	conditions = append(slices.Clone(conditions), timeSpans([]timeSpan{{first, end}}), "id IN ("+strings.Join(ids, ", ")+")")
	return o.queryLogs(ctx, holding, conditions, where, order)
}

func (o *oldLogFiles) union(sources []oldSource, columns func(oldSource) string, conditions []string, where func(LogColumns) Filter) string {
	selects := make([]string, len(sources))
	for i, src := range sources {
		selects[i] = fmt.Sprintf("(SELECT %s FROM %s %s%s)", columns(src), o.table(src), src.where(conditions, where), oldFileSettings)
	}
	return strings.Join(selects, "\nUNION ALL\n")
}

func (o *oldLogFiles) queryLogs(ctx context.Context, sources []oldSource, conditions []string, where func(LogColumns) Filter, tail string) (logs []models.Log, err error) {
	query := "SELECT * FROM (" + o.union(sources, oldSource.logColumns, conditions, where) + ") " + tail
	began := time.Now()
	defer func() { recordStatement(ctx, query, began, err) }()
	rows, err := o.conn.Query(o.withBucketKey(ctx), query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		log, err := scanOldLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	return logs, rows.Err()
}

func scanOldLog(rows driver.Rows) (models.Log, error) {
	var (
		log                                 models.Log
		level, environment, traceID, spanID *string
		strs, jsons                         map[string]string
		nums                                map[string]float64
		bools                               map[string]bool
		strKeys, numKeys, boolKeys          []string
		strValues                           []*string
		numValues                           []*float64
		boolValues                          []*bool
	)
	if err := rows.Scan(&log.ID, &log.Time, &level, &log.Message, &log.Service, &environment, &traceID, &spanID,
		&strs, &nums, &bools, &jsons, &strKeys, &strValues, &numKeys, &numValues, &boolKeys, &boolValues); err != nil {
		return models.Log{}, err
	}
	log.Time = log.Time.UTC()
	log.Level, log.Environment, log.TraceID, log.SpanID = stringOf(level), stringOf(environment), stringOf(traceID), stringOf(spanID)
	log.Attributes = models.Attributes{String: orEmpty(strs), Number: orEmpty(nums), Bool: orEmpty(bools), JSON: orEmpty(jsons)}
	setPromoted(log.Attributes.String, strKeys, strValues)
	setPromoted(log.Attributes.Number, numKeys, numValues)
	setPromoted(log.Attributes.Bool, boolKeys, boolValues)
	return log, nil
}

func orEmpty[V any](m map[string]V) map[string]V {
	if m == nil {
		return map[string]V{}
	}
	return m
}

func setPromoted[V any](m map[string]V, keys []string, values []*V) {
	for i, key := range keys {
		if i < len(values) && values[i] != nil {
			m[key] = *values[i]
		}
	}
}

func (o *oldLogFiles) ingestedAfter(ctx context.Context, projectID uint32, after, upTo uuid.UUID, where func(LogColumns) Filter, limit int) ([]models.Log, int, error) {
	sources := o.sources(projectID, func(file oldLogFile) bool {
		return file.batchMax != nil && bytes.Compare(file.batchMax[:], after[:]) > 0
	})
	if len(sources) == 0 {
		return nil, 0, nil
	}
	conditions := []string{
		chsql.UUIDOrder("batch") + " > " + chsql.UUIDOrder(chsql.UUID(after)),
		chsql.UUIDOrder("batch") + " <= " + chsql.UUIDOrder(chsql.UUID(upTo)),
	}
	var logs []models.Log
	if limit > 0 {
		var err error
		if logs, err = o.newestLogs(ctx, sources, conditions, where, limit); err != nil {
			return nil, 0, err
		}
	}
	if len(logs) < limit {
		return logs, len(logs), nil
	}
	var total uint64
	query := "SELECT count() FROM (" + o.union(sources, func(oldSource) string { return "1" }, conditions, where) + ")"
	err := queryRow(o.withBucketKey(ctx), o.conn, query, &total)
	return logs, int(total), err
}

func (o *oldLogFiles) logByID(ctx context.Context, projectID uint32, id uuid.UUID, at *time.Time) (models.Log, bool, error) {
	onDays := func(from, to time.Time) func(oldLogFile) bool {
		return func(file oldLogFile) bool { return !file.day.Before(LogDay(from)) && !file.day.After(LogDay(to)) }
	}
	var tries []func(oldLogFile) bool
	if at != nil {
		tries = append(tries, onDays(*at, *at))
	} else {
		arrived := time.Unix(id.Time().UnixTime()).UTC()
		around := onDays(arrived.Add(-time.Hour), arrived.Add(time.Hour))
		tries = append(tries, around, func(file oldLogFile) bool { return file.local && !around(file) })
	}
	match := []string{"id = " + chsql.UUID(id)}
	for _, keep := range tries {
		sources := o.sources(projectID, keep)
		if len(sources) == 0 {
			continue
		}
		logs, err := o.queryLogs(ctx, sources, match, nil, "LIMIT 1")
		if err != nil || len(logs) > 0 {
			return firstLog(logs), len(logs) > 0, err
		}
	}
	return models.Log{}, false, nil
}

func (o *oldLogFiles) keyCounts(projectID uint32, first, last time.Time) (string, []any) {
	if o == nil {
		return "", nil
	}
	return `
			UNION ALL
			SELECT key, type, logs FROM old_log_key_counts
			WHERE project_id = ? AND day >= toDate(?) AND day <= toDate(?)`, []any{projectID, dayString(first), dayString(last)}
}

func (o *oldLogFiles) projects(ctx context.Context) ([]uint32, error) {
	if o == nil {
		return nil, nil
	}
	rows, err := o.conn.Query(ctx, "SELECT DISTINCT project_id FROM old_log_files")
	if err != nil {
		return nil, fmt.Errorf("list the Projects with old Log files: %w", err)
	}
	defer rows.Close()
	var projects []uint32
	for rows.Next() {
		var projectID uint32
		if err := rows.Scan(&projectID); err != nil {
			return nil, err
		}
		projects = append(projects, projectID)
	}
	return projects, rows.Err()
}

var oldTables = []string{"old_log_files", "old_log_promoted_sets", "old_log_key_counts"}

func (s *ClickHouseLogs) deleteOldDays(projectID uint32, drop func(day time.Time) bool) error {
	o := s.old
	if o == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	rows, err := o.conn.Query(ctx, "SELECT day, key, remote FROM old_log_files WHERE project_id = ?", projectID)
	if err != nil {
		return fmt.Errorf("list Project %d's old Log files: %w", projectID, err)
	}
	type file struct {
		key    string
		remote bool
	}
	var files []file
	days := map[time.Time]bool{}
	for rows.Next() {
		var (
			day time.Time
			f   file
		)
		if err := rows.Scan(&day, &f.key, &f.remote); err != nil {
			rows.Close()
			return err
		}
		if day = LogDay(day); drop(day) {
			files = append(files, f)
			days[day] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(days) == 0 {
		return nil
	}

	o.forget(projectID, days)
	for day := range days {
		s.generations.bumpDay(projectID, day)
	}

	var failed []error
	for _, f := range files {
		if f.remote {
			if o.objects == nil {
				logger.L.Warn("An old Log file is in a bucket that is no longer configured, and stays there", "project_id", projectID, "key", f.key)
			} else if err := o.objects.Delete(ctx, logObjectPrefix+f.key); err != nil {
				failed = append(failed, err)
			}
		}
		if err := o.deleteLocalCopy(f.key); err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("delete Project %d's old Log files: %w", projectID, errors.Join(failed...))
	}

	dayList := make([]string, 0, len(days))
	for _, day := range slices.SortedFunc(maps.Keys(days), time.Time.Compare) {
		dayList = append(dayList, "toDate('"+dayString(day)+"')")
	}
	for _, table := range oldTables {
		query := fmt.Sprintf("DELETE FROM %s WHERE project_id = %d AND day IN (%s)", table, projectID, strings.Join(dayList, ", "))
		if err := o.conn.Exec(ctx, query); err != nil {
			return fmt.Errorf("delete Project %d's rows of old days from %s: %w", projectID, table, err)
		}
	}
	logger.L.Info("Deleted old Log files", "project_id", projectID, "days", len(days), "files", len(files))
	return nil
}

func (o *oldLogFiles) forget(projectID uint32, days map[time.Time]bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.state.files[projectID] = slices.DeleteFunc(slices.Clone(o.state.files[projectID]), func(f oldLogFile) bool { return days[f.day] })
	for day := range days {
		delete(o.state.sets, projectDay{projectID, day})
	}
}

func (o *oldLogFiles) deleteLocalCopy(key string) error {
	if o.cfg.LocalDir == "" {
		return nil
	}
	path := filepath.Join(o.cfg.LocalDir, filepath.FromSlash(key))
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for dir, up := filepath.Dir(path), 0; up < 3; dir, up = filepath.Dir(dir), up+1 {
		if os.Remove(dir) != nil {
			break
		}
	}
	return nil
}

func (o *oldLogFiles) storage() *OldLogFilesStorage {
	if o == nil {
		return nil
	}
	_, local := o.localDays()
	o.mu.RLock()
	defer o.mu.RUnlock()
	got := OldLogFilesStorage{LocalBytes: local, NewestDays: map[uint32]time.Time{}}
	for projectID, files := range o.state.files {
		for _, file := range files {
			got.Files++
			if file.day.After(got.NewestDays[projectID]) {
				got.NewestDays[projectID] = file.day
			}
		}
	}
	if got.Files == 0 {
		return nil
	}
	return &got
}

type oldLocalDay struct {
	projectDay
	bytes  int64
	copies []oldLocalCopy
}

type oldLocalCopy struct {
	key    string
	bytes  int64
	remote bool
}

func (o *oldLogFiles) localDays() ([]oldLocalDay, int64) {
	if o == nil || o.cfg.LocalDir == "" {
		return nil, 0
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	byDay := map[projectDay]*oldLocalDay{}
	var total int64
	for projectID, files := range o.state.files {
		for _, file := range files {
			if !file.local {
				continue
			}
			info, err := os.Stat(filepath.Join(o.cfg.LocalDir, filepath.FromSlash(file.key)))
			if err != nil {
				continue
			}
			key := projectDay{projectID, file.day}
			if byDay[key] == nil {
				byDay[key] = &oldLocalDay{projectDay: key}
			}
			byDay[key].bytes += info.Size()
			byDay[key].copies = append(byDay[key].copies, oldLocalCopy{key: file.key, bytes: info.Size(), remote: file.remote})
			total += info.Size()
		}
	}
	days := make([]oldLocalDay, 0, len(byDay))
	for _, day := range byDay {
		days = append(days, *day)
	}
	slices.SortFunc(days, func(a, b oldLocalDay) int {
		return cmp.Or(a.day.Compare(b.day), cmp.Compare(a.projectID, b.projectID))
	})
	return days, total
}

func (o *oldLogFiles) freeLocalCopies(days []oldLocalDay, total, maxBytes int64) int64 {
	if o == nil || o.objects == nil {
		return total
	}
	freed, failed := 0, 0
	for _, day := range days {
		for _, local := range day.copies {
			if total <= maxBytes {
				break
			}
			if !local.remote {
				continue
			}
			o.readFromBucket(day.projectID, local.key)
			if err := o.deleteLocalCopy(local.key); err != nil {
				failed++
				logger.L.Error("Deleting the local copy of an old Log file for the disk limit failed", "project_id", day.projectID, "key", local.key, "error", err)
				continue
			}
			total -= local.bytes
			freed++
		}
	}
	if freed > 0 || failed > 0 {
		logger.L.Info("Deleted the local copies of the oldest old Log files, which the bucket has, for the disk limit", "files", freed, "failed", failed, "limit", maxBytes)
	}
	return total
}

func (o *oldLogFiles) readFromBucket(projectID uint32, key string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	files := slices.Clone(o.state.files[projectID])
	for i := range files {
		if files[i].key == key {
			files[i].local = false
		}
	}
	o.state.files[projectID] = files
}

func mergeNewestFirst(a, b []models.Log, limit int) []models.Log {
	merged := make([]models.Log, 0, min(len(a)+len(b), limit))
	for len(merged) < limit && (len(a) > 0 || len(b) > 0) {
		if len(b) == 0 || (len(a) > 0 && newerFirst(a[0], b[0]) <= 0) {
			merged, a = append(merged, a[0]), a[1:]
		} else {
			merged, b = append(merged, b[0]), b[1:]
		}
	}
	return merged
}

func newerFirst(a, b models.Log) int {
	return cmp.Or(b.Time.Compare(a.Time), bytes.Compare(b.ID[:], a.ID[:]))
}
