package storage

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestShippedClickHouseStepsStayAsTheyShipped(t *testing.T) {
	const record = "testdata/clickhouse_migrations.sha256"
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	line := func(i int) string {
		step := clickHouseMigrations[i]
		return fmt.Sprintf("%d %x", step.version, sha256.Sum256([]byte(strings.Join(step.statements, "\x00"))))
	}
	recorded := strings.Split(strings.TrimSpace(string(data)), "\n")
	if recorded[0] == "" {
		recorded = nil
	}
	for i, got := range recorded {
		switch {
		case i >= len(clickHouseMigrations):
			t.Errorf("step %d (%s) is in %s but no longer in clickHouseMigrations (clickhouse.go): a database "+
				"can have it, so keep it", i+1, got, record)
		case got != line(i):
			t.Errorf("step %d of clickHouseMigrations (clickhouse.go) is not the step that %s records (%s): a "+
				"shipped step never changes or moves, so put the change in a new step at the end", i+1, record, got)
		}
	}
	for i := len(recorded); i < len(clickHouseMigrations); i++ {
		t.Errorf("step %d of clickHouseMigrations (clickhouse.go) is new: when it is final, add this line to %s:\n%s",
			i+1, record, line(i))
	}
}
