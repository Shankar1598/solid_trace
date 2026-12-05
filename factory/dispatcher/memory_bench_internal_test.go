package dispatcher

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

// The perf check of the memory call: the answer time at the limit (200
// files of 64 KiB) on the real SQLite store, against the task call on the
// same store. The memory call fails above memoryCallLimit.
//
//	go test -p 1 -run '^$' -bench 'TaskCall|MemoryCall' -benchtime 2s ./dispatcher/

const memoryCallLimit = 200 * time.Millisecond

// benchExecution opens a Dispatcher with the Project shop (id 42), its
// Factory settings, and the running Execution e-1 of the Run r1.
func benchExecution(b *testing.B) (*Dispatcher, storedExecution) {
	b.Helper()
	solidTrace := recorder.New(adminCallerToken)
	b.Cleanup(solidTrace.Close)
	solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	d, err := Open(Config{SolidTraceURL: solidTrace.URL(), SolidTraceToken: adminCallerToken,
		Database: filepath.Join(b.TempDir(), "dispatcher.sqlite3"), EncryptionKey: testEncryptionKey}, Options{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { d.Close() })
	now := time.Now()
	if _, err := d.store.addAccount("pool-1", "sk-ant-oat01-test-pool-1", now); err != nil {
		b.Fatal(err)
	}
	if err := d.store.saveSettings("7", "42", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop", BaseBranch: "main"}, "", nil, person{id: "1", email: "ana@example.com"}, now); err != nil {
		b.Fatal(err)
	}
	if err := d.store.insertRun(storedRun{Run: dispatcherapi.Run{ID: "r1", Organization: "example", Project: "shop",
		Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: now}, organizationID: "7",
		projectID: "42", repository: "bitbucket.org/example/shop", baseBranch: "main"}); err != nil {
		b.Fatal(err)
	}
	if ok, err := d.store.addExecution("r1", "e-1", now); !ok || err != nil {
		b.Fatalf("add the Execution: %v %v", ok, err)
	}
	e, err := d.store.execution("e-1")
	if err != nil {
		b.Fatal(err)
	}
	return d, e
}

func BenchmarkTaskCall(b *testing.B) {
	d, e := benchExecution(b)
	for b.Loop() {
		rec := httptest.NewRecorder()
		d.task(rec, httptest.NewRequest("POST", "/task", nil), e)
		if rec.Code != http.StatusOK {
			b.Fatalf("the task call: %d %s", rec.Code, rec.Body)
		}
	}
}

func BenchmarkMemoryCallAt200FilesOf64KiB(b *testing.B) {
	d, e := benchExecution(b)
	line := "Run `make dbz` before the tests, and `make t42` for the integration tests.\n"
	var writes []memoryWrite
	for i := range dispatcherapi.MaxMemoryFiles {
		head := fmt.Sprintf("---\nname: Memory %03d\ndescription: what Run %03d learned\n---\n", i, i)
		text := head + strings.Repeat(line, (dispatcherapi.MaxMemoryFileSize-len(head))/len(line))
		text += strings.Repeat("x", dispatcherapi.MaxMemoryFileSize-len(text))
		writes = append(writes, memoryWrite{name: fmt.Sprintf("memory-%03d.md", i), text: text,
			writer: dispatcherapi.MemoryWriter{Kind: dispatcherapi.MemoryWriterRun, RunID: "r1", ExecutionID: "e-1"}})
	}
	results, _, err := d.store.saveMemory("7", "42", writes, time.Now())
	if err != nil || results[len(results)-1].version != 1 {
		b.Fatalf("fill the memory: %v %+v", err, results[len(results)-1])
	}
	var size int
	for b.Loop() {
		rec := httptest.NewRecorder()
		d.downloadMemory(rec, httptest.NewRequest("POST", "/memory", nil), e)
		if rec.Code != http.StatusOK {
			b.Fatalf("the memory call: %d %s", rec.Code, rec.Body)
		}
		size = rec.Body.Len()
	}
	b.ReportMetric(float64(size)/(1<<20), "MiB/answer")
	if per := b.Elapsed() / time.Duration(b.N); per > memoryCallLimit {
		b.Fatalf("the memory call takes %s at the limit, more than %s", per, memoryCallLimit)
	}
}
