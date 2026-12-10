package storage

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func copiedValue(t *testing.T, path, pattern string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(pattern).FindSubmatch(data)
	if m == nil {
		t.Fatalf("%s has no match for %s: point this test at where the value is now", path, pattern)
	}
	return string(m[1])
}

func copiedNumber(t *testing.T, path, pattern string) int {
	t.Helper()
	n, err := strconv.Atoi(strings.ReplaceAll(copiedValue(t, path, pattern), "_", ""))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestConsoleWaitsForLogProcessingAsLongAsEventStoreTakes(t *testing.T) {
	const logMonitor = "../../console/app/models/log_monitor.rb"
	lag := time.Duration(copiedNumber(t, logMonitor, `PROCESSING_LAG = (\d+)\.seconds`)) * time.Second
	if lag != LogProcessingLag {
		t.Fatalf("LogMonitor::PROCESSING_LAG (%s) is %s, but LogProcessingLag (event_store/storage/pebble_logs.go) "+
			"is %s: keep them equal", logMonitor, lag, LogProcessingLag)
	}
}

func TestTheTransactionsToolKnowsHowManyNamesEventStoreAnswers(t *testing.T) {
	const tool = "../../console/app/mcp/mcp_tools/list_transactions.rb"
	if most := copiedNumber(t, tool, `MOST = ([\d_]+)`); most != maxTransactionNames {
		t.Fatalf("McpTools::ListTransactions::MOST (%s) is %d, but maxTransactionNames "+
			"(event_store/storage/spans_performance.go) is %d: keep them equal", tool, most, maxTransactionNames)
	}
}

func TestTheDevStackRunsTheClickHouseThatAnInstallRuns(t *testing.T) {
	const install, dev = "../../deploy/docker-compose.yml", "../../docker-compose.dev.yml"
	const image = `image: (clickhouse/clickhouse-server:\S+)`
	if a, b := copiedValue(t, install, image), copiedValue(t, dev, image); a != b {
		t.Fatalf("%s runs %s, but %s runs %s: keep the two pins equal", install, a, dev, b)
	}
}

func TestEventStoreFallsBackToConsolesInstanceSettingDefaults(t *testing.T) {
	const schema = "../../console/db/schema.rb"
	table := copiedValue(t, schema, `(?s)(create_table "instance_settings".*?\n  end\n)`)
	defaults := map[string]string{}
	for _, m := range regexp.MustCompile(`t\.\w+ "(\w+)", default: (.+?), null:`).FindAllStringSubmatch(table, -1) {
		defaults[m[1]] = m[2]
	}
	number := func(column string) int {
		n, err := strconv.Atoi(defaults[column])
		if err != nil {
			t.Fatalf("the default of instance_settings.%s in %s is %q, not a number", column, schema, defaults[column])
		}
		return n
	}

	path, console := newConsoleDB(t)
	consoleExec(t, console, `ALTER TABLE instance_settings ADD COLUMN default_trace_retention_days INTEGER DEFAULT 14 NOT NULL`)
	consoleExec(t, console, `ALTER TABLE instance_settings ADD COLUMN redaction_patterns JSON DEFAULT '[]' NOT NULL`)
	consoleExec(t, console, `ALTER TABLE projects ADD COLUMN trace_retention_days INTEGER`)
	addProject(t, console, 1, nil)
	settings := openConsoleSettings(t, path)

	instance, err := settings.Instance()
	if err != nil {
		t.Fatal(err)
	}
	budget, err := settings.TextMatchBudgetBytes()
	if err != nil {
		t.Fatal(err)
	}
	threads, err := settings.LogReadThreads()
	if err != nil {
		t.Fatal(err)
	}
	hours, err := settings.LocalCacheHours()
	if err != nil {
		t.Fatal(err)
	}
	patterns, err := settings.RedactionPatterns()
	if err != nil {
		t.Fatal(err)
	}
	traceRetention, err := settings.ProjectTraceRetention()
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		column   string
		fallback string
		want     string
	}{
		{"sql_queries_enabled", strconv.FormatBool(instance.SQLQueriesEnabled), defaults["sql_queries_enabled"]},
		{"default_log_retention_days", strconv.Itoa(instance.DefaultLogRetentionDays), strconv.Itoa(number("default_log_retention_days"))},
		{"default_trace_retention_days", strconv.Itoa(traceRetention[1]), strconv.Itoa(number("default_trace_retention_days"))},
		{"logs_text_match_budget_mb", strconv.FormatInt(budget>>20, 10), strconv.Itoa(number("logs_text_match_budget_mb"))},
		{"logs_read_threads", strconv.Itoa(threads), strconv.Itoa(number("logs_read_threads"))},
		{"local_cache_hours", strconv.Itoa(hours), strconv.Itoa(number("local_cache_hours"))},
		{"redaction_patterns", "[" + strings.Join(patterns, ",") + "]", defaults["redaction_patterns"]},
	} {
		if c.fallback != c.want {
			t.Errorf("with no instance_settings row, EventStore (event_store/storage/console_settings.go) takes %s "+
				"for %s, but its column default in %s is %s: keep them equal", c.fallback, c.column, schema, c.want)
		}
	}
}
