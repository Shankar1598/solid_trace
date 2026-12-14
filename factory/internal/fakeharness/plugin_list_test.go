package fakeharness_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/solidtrace/factory/internal/fakeharness"
)

// listKeys gives the keys of each plugin of a claude plugin list --json
// output, by plugin id.
func listKeys(t *testing.T, b []byte) map[string][]string {
	t.Helper()
	var listed []map[string]any
	if err := json.Unmarshal(b, &listed); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	keys := map[string][]string{}
	for _, p := range listed {
		id, _ := p["id"].(string)
		for k := range p {
			keys[id] = append(keys[id], k)
		}
		slices.Sort(keys[id])
	}
	return keys
}

// fakeList adds the marketplace source to a new configuration, installs
// hello@team-mkt and gives the fake's claude plugin list --json.
func fakeList(t *testing.T, source string) []byte {
	t.Helper()
	config := t.TempDir()
	getenv := func(name string) string {
		if name == "CLAUDE_CONFIG_DIR" {
			return config
		}
		return ""
	}
	var out bytes.Buffer
	for _, args := range [][]string{{"marketplace", "add", source}, {"install", "hello@team-mkt"}, {"list", "--json"}} {
		out.Reset()
		var stderr bytes.Buffer
		if code := fakeharness.Main(append([]string{"plugin"}, args...), strings.NewReader(""), &out, &stderr,
			getenv); code != 0 {
			t.Fatalf("the fake's claude plugin %v: exit %d: %s", args, code, stderr.String())
		}
	}
	return out.Bytes()
}

// The keys of the fake's plugin list are keys of the real claude's: a
// plugin of a directory marketplace has readFromFolder, a plugin of a git
// marketplace does not (as frontend-design@claude-plugins-official of a
// github marketplace).
func TestTheFakesPluginListHasTheKeysOfTheRealClaude(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "wrapper", "testdata", "claude-plugin-list.json"))
	if err != nil {
		t.Fatal(err)
	}
	real := listKeys(t, b)
	mkt := t.TempDir()
	if err := fakeharness.WriteMarketplace(mkt, "team-mkt", "OK", "hello"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ source, like string }{
		{mkt, "hello@local-mkt"},
		{"file://" + mkt + "#main", "frontend-design@claude-plugins-official"},
	} {
		fake := listKeys(t, fakeList(t, c.source))["hello@team-mkt"]
		for _, k := range fake {
			if !slices.Contains(real[c.like], k) {
				t.Errorf("the fake gives the key %s for the source %s; the real %s has only %v", k, c.source, c.like,
					real[c.like])
			}
		}
		if slices.Contains(fake, "readFromFolder") != slices.Contains(real[c.like], "readFromFolder") {
			t.Errorf("for the source %s, the fake gives the keys %v; readFromFolder must be there as in the real %s: %v",
				c.source, fake, c.like, real[c.like])
		}
	}
}
