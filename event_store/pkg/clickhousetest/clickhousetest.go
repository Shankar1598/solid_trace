package clickhousetest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/solidtrace/event_store/config"
)

var database string

func Main(m *testing.M) int {
	_, file, _, ok := runtime.Caller(1)
	if !ok {
		fmt.Fprintln(os.Stderr, "clickhousetest: can't find the calling test package")
		return 1
	}
	database = databaseName(file)
	if err := drop(database, true); err != nil {
		fmt.Fprintf(os.Stderr, "clickhousetest: %v\nIs the dev ClickHouse running? Start it with bin/clickhouse-dev.\n", err)
		return 1
	}
	code := m.Run()
	if err := drop(database, false); err != nil {
		fmt.Fprintf(os.Stderr, "clickhousetest: %v\n", err)
	}
	return code
}

func Config() config.ClickHouse {
	if database == "" {
		panic("clickhousetest: call clickhousetest.Main from the package's TestMain")
	}
	return config.ClickHouse{
		Address:  devAddress,
		Database: database,
		User:     devUser,
		Password: os.Getenv("SOLIDTRACE_CLICKHOUSE_PASSWORD"),
	}
}

func Empty(t testing.TB) {
	t.Helper()
	schema = nil
	if err := drop(Config().Database, true); err != nil {
		t.Fatalf("Failed to empty the test database: %v", err)
	}
}

func drop(db string, again bool) error {
	conn, err := open()
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	statements, err := dropSQLUsers(ctx, conn, db)
	if err != nil {
		return err
	}
	statements = append(statements, "DROP DATABASE IF EXISTS "+db+" SYNC")
	if again {
		statements = append(statements, "CREATE DATABASE "+db)
	}
	for _, statement := range statements {
		if err := conn.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s on %s: %w", statement, devAddress, err)
		}
	}
	return nil
}

func dropSQLUsers(ctx context.Context, conn driver.Conn, db string) ([]string, error) {
	var statements []string
	rows, err := conn.Query(ctx, `
		SELECT concat('DROP ROW POLICY IF EXISTS ', short_name, ' ON ', database, '.', table)
		FROM system.row_policies WHERE database = {db:String}
		UNION ALL
		SELECT concat('DROP USER IF EXISTS ', name) FROM system.users WHERE startsWith(name, {db:String} || '_sql_')
		UNION ALL
		SELECT concat('DROP SETTINGS PROFILE IF EXISTS ', name) FROM system.settings_profiles WHERE name = {db:String} || '_sql'`,
		clickhouse.Named("db", db))
	if err != nil {
		return nil, fmt.Errorf("listing %s's SQL users on %s: %w", db, devAddress, err)
	}
	defer rows.Close()
	for rows.Next() {
		var statement string
		if err := rows.Scan(&statement); err != nil {
			return nil, err
		}
		statements = append(statements, statement)
	}
	return statements, rows.Err()
}

const (
	devAddress = "127.0.0.1:4200"
	devUser    = "solidtrace"
)

var notPlain = regexp.MustCompile(`[^a-z0-9_]+`)

func databaseName(file string) string {
	_, self, _, _ := runtime.Caller(0)
	eventStore := filepath.Dir(filepath.Dir(filepath.Dir(self)))
	worktree := filepath.Base(filepath.Dir(eventStore))
	pkg, err := filepath.Rel(eventStore, filepath.Dir(file))
	if err != nil || pkg == "." {
		pkg = "main"
	}
	name := "test_" + worktree + "_" + pkg
	return strings.Trim(notPlain.ReplaceAllString(strings.ToLower(name), "_"), "_")
}

func open() (driver.Conn, error) {
	return clickhouse.Open(&clickhouse.Options{
		Addr:        []string{devAddress},
		Auth:        clickhouse.Auth{Username: devUser, Password: os.Getenv("SOLIDTRACE_CLICKHOUSE_PASSWORD")},
		DialTimeout: 5 * time.Second,
	})
}
