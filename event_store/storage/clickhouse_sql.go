package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/chcol"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/solidtrace/event_store/pkg/chsql"
)

var sqlTables = []struct{ name, timeColumn string }{
	{"logs", "time"},
	{"events", "timestamp"},
	{"spans", "start"},
}

const (
	sqlFromSetting = "SQL_from"
	sqlToSetting   = "SQL_to"
)

type SQLLimits struct {
	Time        time.Duration
	MemoryBytes int64
	Threads     int
	ResultRows  int
}

func DefaultSQLLimits() SQLLimits {
	return SQLLimits{Time: 30 * time.Second, MemoryBytes: 1 << 30, Threads: max(1, runtime.NumCPU()/2), ResultRows: 100_000}
}

type SQLColumn struct {
	Name string
	Type string
}

type SQLResult struct {
	Columns   []SQLColumn
	Rows      [][]any
	Truncated bool
}

type SQLError struct {
	Err     error
	Stopped bool
}

func (e *SQLError) Error() string { return e.Err.Error() }
func (e *SQLError) Unwrap() error { return e.Err }

type ClickHouseSQL struct {
	ch     *ClickHouse
	limits SQLLimits

	mu          sync.Mutex
	profileMade bool
	passwords   map[uint32]string
}

func NewClickHouseSQL(ch *ClickHouse, limits SQLLimits) *ClickHouseSQL {
	return &ClickHouseSQL{ch: ch, limits: limits, passwords: map[uint32]string{}}
}

func (s *ClickHouseSQL) Limits() SQLLimits { return s.limits }

func (s *ClickHouseSQL) RunSQL(ctx context.Context, projectID uint32, from, to time.Time, query string, parameters map[string]string, limit int) (SQLResult, error) {
	from, to = from.UTC(), to.UTC()
	if !to.After(from) {
		to = from
	}
	result, err := s.run(ctx, projectID, from, to, query, parameters, limit)
	if exception, ok := clickHouseException(err); ok && (exception.Code == chAuthenticationFailed || exception.Code == chUnknownUser) {
		s.forget(projectID)
		result, err = s.run(ctx, projectID, from, to, query, parameters, limit)
	}
	return result, err
}

func (s *ClickHouseSQL) run(ctx context.Context, projectID uint32, from, to time.Time, query string, parameters map[string]string, limit int) (SQLResult, error) {
	user, password, err := s.user(ctx, projectID)
	if err != nil {
		return SQLResult{}, fmt.Errorf("making Project %d's SQL user: %w", projectID, err)
	}
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr:         []string{s.ch.address},
		Auth:         clickhouse.Auth{Database: s.ch.database, Username: user, Password: password},
		DialTimeout:  5 * time.Second,
		MaxOpenConns: 1,
	})
	if err != nil {
		return SQLResult{}, err
	}
	defer conn.Close()
	// The query's context ends with ctx, but has no deadline: clickhouse-go
	// would send one as max_execution_time, a setting the user can't
	// change. It is also cancelled once the rows wanted are read, so that
	// closing the rows doesn't wait for the rest.
	queryCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	queryCtx = clickhouse.Context(queryCtx, clickhouse.WithSettings(clickhouse.Settings{
		sqlFromSetting: clickhouse.CustomSetting{Value: chsql.TimeText(from)},
		sqlToSetting:   clickhouse.CustomSetting{Value: chsql.TimeText(to)},
	}), clickhouse.WithParameters(parameters))

	began := time.Now()
	result, err := readSQL(queryCtx, conn, query, limit)
	recordStatement(ctx, query, began, err)
	if exception, ok := clickHouseException(err); ok && exception.Code != chAuthenticationFailed && exception.Code != chUnknownUser {
		return SQLResult{}, &SQLError{Err: errors.New(exception.Message), Stopped: exception.Code == chTimeoutExceeded}
	}
	return result, err
}

func readSQL(ctx context.Context, conn clickhouse.Conn, query string, limit int) (SQLResult, error) {
	rows, err := conn.Query(ctx, query)
	if err != nil {
		return SQLResult{}, err
	}
	defer rows.Close()
	types := rows.ColumnTypes()
	result := SQLResult{Columns: make([]SQLColumn, len(types)), Rows: [][]any{}}
	for i, t := range types {
		result.Columns[i] = SQLColumn{Name: t.Name(), Type: t.DatabaseTypeName()}
	}
	for rows.Next() {
		if len(result.Rows) == limit {
			result.Truncated = true
			break
		}
		dest := make([]any, len(types))
		for i, t := range types {
			dest[i] = reflect.New(t.ScanType()).Interface()
		}
		if err := rows.Scan(dest...); err != nil {
			return SQLResult{}, err
		}
		row := make([]any, len(dest))
		for i, d := range dest {
			row[i] = sqlValue(reflect.ValueOf(d).Elem())
		}
		result.Rows = append(result.Rows, row)
	}
	if result.Truncated {
		return result, nil
	}
	return result, rows.Err()
}

func (s *ClickHouseSQL) user(ctx context.Context, projectID uint32) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := s.userName(projectID)
	if password, ok := s.passwords[projectID]; ok {
		return name, password, nil
	}
	if !s.profileMade {
		if err := s.ch.conn.Exec(ctx, s.profileStatement()); err != nil {
			return "", "", err
		}
		s.profileMade = true
	}
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return "", "", err
	}
	password := hex.EncodeToString(secret)
	if err := s.makeUser(ctx, projectID, name, password); err != nil {
		return "", "", err
	}
	s.passwords[projectID] = password
	return name, password, nil
}

func (s *ClickHouseSQL) forget(projectID uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.passwords, projectID)
}

// ClickHouse users are the server's, not a database's.
func (s *ClickHouseSQL) profileName() string { return s.ch.database + "_sql" }
func (s *ClickHouseSQL) userName(projectID uint32) string {
	return fmt.Sprintf("%s_sql_%d", s.ch.database, projectID)
}

func (s *ClickHouseSQL) DropProjectUser(projectID uint32) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	user, db := chsql.Identifier(s.userName(projectID)), chsql.Identifier(s.ch.database)
	policies := make([]string, len(sqlTables))
	for i, table := range sqlTables {
		policies[i] = fmt.Sprintf("%s ON %s.%s", user, db, table.name)
	}
	for _, statement := range []string{
		"DROP ROW POLICY IF EXISTS " + strings.Join(policies, ", "),
		fmt.Sprintf("DROP USER IF EXISTS %s", user),
	} {
		if err := s.ch.conn.Exec(ctx, statement); err != nil {
			return fmt.Errorf("drop Project %d's SQL user: %w", projectID, err)
		}
	}
	delete(s.passwords, projectID)
	return nil
}

// JSON and Dynamic columns are sent flattened: clickhouse-go 2.49 can't read
// the form 26.8 sends a JSON column in once a sort has merged blocks of
// several parts ("unsupported column type" naming a path).
func (s *ClickHouseSQL) profileStatement() string {
	empty := chsql.String(chsql.TimeText(time.Unix(0, 0)))
	return fmt.Sprintf(`CREATE SETTINGS PROFILE OR REPLACE %s SETTINGS
		readonly = 1 CONST,
		output_format_native_use_flattened_dynamic_and_json_serialization = 1 CONST,
		allow_calculating_subcolumns_sizes_for_merge_tree_reading = 0 CONST,
		max_execution_time = %s CONST,
		max_memory_usage = %d CONST,
		max_temporary_data_on_disk_size_for_query = %d CONST,
		max_threads = %d CONST,
		max_result_rows = %d CONST,
		result_overflow_mode = 'break' CONST,
		%s = %s CHANGEABLE_IN_READONLY,
		%s = %s CHANGEABLE_IN_READONLY`,
		chsql.Identifier(s.profileName()),
		strconv.FormatFloat(s.limits.Time.Seconds(), 'f', -1, 64),
		s.limits.MemoryBytes, s.limits.MemoryBytes, s.limits.Threads, s.limits.ResultRows,
		sqlFromSetting, empty, sqlToSetting, empty)
}

func (s *ClickHouseSQL) makeUser(ctx context.Context, projectID uint32, name, password string) error {
	user, db := chsql.Identifier(name), chsql.Identifier(s.ch.database)
	inRange := func(column string) string {
		return fmt.Sprintf("project_id = %d AND %s >= toDateTime64(getSetting('%s'), 6, 'UTC') AND %s < toDateTime64(getSetting('%s'), 6, 'UTC')",
			projectID, column, sqlFromSetting, column, sqlToSetting)
	}
	statements := []string{
		fmt.Sprintf("CREATE USER OR REPLACE %s IDENTIFIED WITH sha256_password BY %s HOST IP '127.0.0.1', IP '::1' DEFAULT DATABASE %s SETTINGS PROFILE %s",
			user, chsql.String(password), db, chsql.Identifier(s.profileName())),
	}
	for _, table := range sqlTables {
		statements = append(statements, fmt.Sprintf("CREATE ROW POLICY OR REPLACE %s ON %s.%s FOR SELECT USING %s TO %s",
			user, db, table.name, inRange(table.timeColumn), user))
	}
	for _, table := range sqlTables {
		statements = append(statements, fmt.Sprintf("GRANT SELECT ON %s.%s TO %s", db, table.name, user))
	}
	for _, statement := range statements {
		if err := s.ch.conn.Exec(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func sqlValue(v reflect.Value) any {
	for v.IsValid() && (v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface) {
		if v.IsNil() {
			return nil
		}
		if _, ok := v.Interface().(*big.Int); ok {
			break
		}
		if json, ok := v.Interface().(*chcol.JSON); ok {
			return sqlValue(reflect.ValueOf(json.NestedMap()))
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return nil
	}
	switch x := v.Interface().(type) {
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return x
	case float32:
		return sqlValue(reflect.ValueOf(float64(x)))
	case decimal.Decimal:
		return x.InexactFloat64()
	case uuid.UUID:
		return x.String()
	case net.IP:
		return x.String()
	case *big.Int:
		return x
	case chcol.JSON:
		return sqlValue(reflect.ValueOf(x.NestedMap()))
	case chcol.Variant:
		return sqlValue(reflect.ValueOf(x.Any()))
	case []byte:
		return string(x)
	}
	switch v.Kind() {
	case reflect.Map:
		object := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			object[fmt.Sprint(sqlValue(iter.Key()))] = sqlValue(iter.Value())
		}
		return object
	case reflect.Slice, reflect.Array:
		list := make([]any, v.Len())
		for i := range list {
			list[i] = sqlValue(v.Index(i))
		}
		return list
	}
	return v.Interface()
}
