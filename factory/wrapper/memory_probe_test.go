package wrapper_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

// TestProbeWrapperStartToHarnessStart measures the time from the start of
// the wrapper to the start of the harness, through the real Dispatcher
// and the real wrapper, with PROBE_MEMORY_FILES memory files of 64 KB in
// the Project (0 by default). It runs only with WRAPPER_START_PROBE=1:
//
//	WRAPPER_START_PROBE=1 PROBE_MEMORY_FILES=200 go test -p 1 -count=1 -v -run TestProbeWrapperStartToHarnessStart ./wrapper
func TestProbeWrapperStartToHarnessStart(t *testing.T) {
	if os.Getenv("WRAPPER_START_PROBE") == "" {
		t.Skip("a probe: set WRAPPER_START_PROBE=1")
	}
	files, _ := strconv.Atoi(os.Getenv("PROBE_MEMORY_FILES"))
	const runs = 7
	env, ana := newEnv(t)
	text := "---\nname: probe\ndescription: a memory file at the size limit\n---\n"
	text += strings.Repeat("x", dispatcherapi.MaxMemoryFileSize-len(text))
	for i := range files {
		body := map[string]string{"name": fmt.Sprintf("f%03d.md", i), "text": text}
		if got := ana.API("POST", "/api/v1/projects/shop/memory", body); got.Status != 201 {
			t.Fatalf("add a memory file: %d %s", got.Status, got.Body)
		}
	}

	var took []time.Duration
	for i := range runs {
		stamp := filepath.Join(env.Runner.SharedDir(fmt.Sprintf("probe-%d-%d", time.Now().UnixNano(), i)), "started")
		var dispatched atomic.Int64
		env.Runner.BeforeDispatch(func(string) { dispatched.Store(time.Now().UnixNano()) })
		env.Runner.Agent(shell("date +%s%N > "+stamp), takeTask, initLine(t),
			reportStep("--outcome", "done", "--summary", "Probe"), reply, result, waitForEnd)
		id := start(t, env, ana, "Probe the start")
		waitFor(t, env, ana, id, dispatcherapi.StateDone)
		b, err := os.ReadFile(stamp)
		if err != nil {
			t.Fatal(err)
		}
		started, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Duration(started-dispatched.Load()))
	}
	slices.Sort(took)
	t.Logf("wrapper start to harness start with %d memory files of 64 KB, %d runs: min %s, median %s, max %s",
		files, runs, took[0].Round(time.Millisecond), took[runs/2].Round(time.Millisecond), took[runs-1].Round(time.Millisecond))
}
