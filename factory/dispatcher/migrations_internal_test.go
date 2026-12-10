package dispatcher

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestShippedSchemaStepsStayAsTheyShipped(t *testing.T) {
	const record = "testdata/migrations.sha256"
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	line := func(i int) string { return fmt.Sprintf("%d %x", i+1, sha256.Sum256([]byte(migrations[i]))) }
	recorded := strings.Split(strings.TrimSpace(string(data)), "\n")
	if recorded[0] == "" {
		recorded = nil
	}
	for i, got := range recorded {
		switch {
		case i >= len(migrations):
			t.Errorf("schema step %d is in %s but no longer in migrations (store.go): a database can have it, "+
				"so keep it", i+1, record)
		case got != line(i):
			t.Errorf("schema step %d of migrations (store.go) is not the step that %s records: a shipped step "+
				"never changes or moves, so put the change in a new step at the end", i+1, record)
		}
	}
	for i := len(recorded); i < len(migrations); i++ {
		t.Errorf("schema step %d of migrations (store.go) is new: when it is final, add this line to %s:\n%s",
			i+1, record, line(i))
	}
}
