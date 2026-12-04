package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/pkg/logger"
)

type ClickHouse struct {
	conn         driver.Conn
	database     string
	address      string
	bucket       bool
	localCache   localCache
	cfg          config.ClickHouse
	bucketConfig *config.ObjectStore
}

type clickHouseMigration struct {
	version    uint32
	statements []string
}

var clickHouseMigrations = []clickHouseMigration{
	logsTableMigration,
	eventsTableMigration,
	logMinuteCountsMigration,
	oldLogFilesMigration,
	logIngestCountsMigration,
	logSourceCountsMigration,
	spansTablesMigration,
	traceLinksMigration,
	spanIngestCountsMigration,
	agentSessionFilesMigration,
	agentSessionsMigration,
	agentSessionTitlesMigration,
	agentSessionEffortMigration,
	filteredIngestCountsMigration,
	reviewRecordsMigration,
	agentSessionCurrentStepMigration,
	agentSessionTaskListMigration,
}

const clickHousePingTimeout = 3 * time.Second

func NewClickHouse(cfg config.ClickHouse, bucket *config.ObjectStore) (*ClickHouse, error) {
	conn, err := openClickHouseConn(cfg, cfg.Database)
	if err != nil {
		return nil, err
	}
	return &ClickHouse{conn: conn, database: cfg.Database, address: cfg.Address, bucket: bucket != nil,
		cfg: cfg, bucketConfig: bucket}, nil
}

func (ch *ClickHouse) Prepare(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	server, err := openClickHouseConn(ch.cfg, "")
	if err != nil {
		return err
	}
	err = server.Exec(ctx, "CREATE DATABASE IF NOT EXISTS "+ch.cfg.Database)
	server.Close()
	if err != nil {
		return fmt.Errorf("making database %s on ClickHouse at %s: %w", ch.cfg.Database, ch.cfg.Address, err)
	}

	if ch.cfg.ConfigDir != "" {
		if err := ch.useStoragePolicy(ctx, ch.cfg.ConfigDir, ch.bucketConfig); err != nil {
			return err
		}
	}
	steps := clickHouseMigrations
	if ch.cfg.StoragePolicy != "" {
		steps = onStoragePolicy(steps, ch.cfg.StoragePolicy)
	}
	if err := ch.migrate(ctx, steps); err != nil {
		return err
	}
	return ch.useBucket(ctx, ch.bucketConfig)
}

func onStoragePolicy(steps []clickHouseMigration, policy string) []clickHouseMigration {
	from := "storage_policy = '" + ClickHouseStoragePolicy + "'"
	to := "storage_policy = '" + policy + "'"
	var moved []clickHouseMigration
	for _, step := range steps {
		statements := make([]string, len(step.statements))
		for i, statement := range step.statements {
			statements[i] = strings.ReplaceAll(statement, from, to)
		}
		moved = append(moved, clickHouseMigration{version: step.version, statements: statements})
	}
	return moved
}

// JSON and Dynamic columns are sent flattened: clickhouse-go 2.49 can't read
// the form 26.8 sends a JSON column in once a sort has merged blocks of
// several parts.
//
// To order a read's conditions, 26.8 sizes each Attribute it names in every
// part of the table, reading the part's JSON structure without the
// filesystem cache: a few GETs per part in the bucket, one after another.
func openClickHouseConn(cfg config.ClickHouse, database string) (driver.Conn, error) {
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr: []string{cfg.Address},
		Auth: clickhouse.Auth{
			Database: database,
			Username: cfg.User,
			Password: cfg.Password,
		},
		Settings: clickhouse.Settings{
			"output_format_native_use_flattened_dynamic_and_json_serialization": 1,
			"allow_calculating_subcolumns_sizes_for_merge_tree_reading":         0,
		},
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("connecting to ClickHouse at %s: %w", cfg.Address, err)
	}
	return conn, nil
}

func (ch *ClickHouse) migrate(ctx context.Context, steps []clickHouseMigration) error {
	if err := ch.conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version UInt32,
		applied_at DateTime64(3, 'UTC') DEFAULT now64(3)
	) ENGINE = MergeTree ORDER BY version`); err != nil {
		return fmt.Errorf("making ClickHouse's schema_migrations: %w", err)
	}
	done, err := ch.appliedMigrations(ctx)
	if err != nil {
		return fmt.Errorf("reading ClickHouse's schema_migrations: %w", err)
	}
	for _, step := range steps {
		if done[step.version] {
			continue
		}
		for _, statement := range step.statements {
			if err := ch.conn.Exec(ctx, statement); err != nil {
				return fmt.Errorf("ClickHouse migration %d: %w", step.version, err)
			}
		}
		if err := ch.conn.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES (?)", step.version); err != nil {
			return fmt.Errorf("recording ClickHouse migration %d: %w", step.version, err)
		}
		logger.L.Info("ClickHouse migration done", "version", step.version)
	}
	return nil
}

func (ch *ClickHouse) appliedMigrations(ctx context.Context) (map[uint32]bool, error) {
	rows, err := ch.conn.Query(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	done := map[uint32]bool{}
	for rows.Next() {
		var version uint32
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		done[version] = true
	}
	return done, rows.Err()
}

func (ch *ClickHouse) Ping() error {
	ctx, cancel := context.WithTimeout(context.Background(), clickHousePingTimeout)
	defer cancel()
	return ch.conn.Ping(ctx)
}

func (ch *ClickHouse) Conn() driver.Conn { return ch.conn }

func (ch *ClickHouse) HasBucket() bool { return ch.bucket }

func (ch *ClickHouse) Database() string { return ch.database }

func (ch *ClickHouse) Close() error { return ch.conn.Close() }

const (
	chTimeoutExceeded            = 159
	chUnknownUser                = 192
	chTooManySimultaneousQueries = 202
	chSocketTimeout              = 209
	chNetworkError               = 210
	chAborted                    = 236
	chMemoryLimitExceeded        = 241
	chNotEnoughSpace             = 243
	chTooManyParts               = 252
	chQueryWasCancelled          = 394
	chAuthenticationFailed       = 516
)

func clickHouseException(err error) (*clickhouse.Exception, bool) {
	var exception *clickhouse.Exception
	ok := errors.As(err, &exception)
	return exception, ok
}
