package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/solidtrace/cli/dispatcherapi"
)

// fakeMemory is the Dispatcher's memory calls of one Execution: its
// current files, and each save call that it got.
type fakeMemory struct {
	mu    sync.Mutex
	files map[string]dispatcherapi.MemoryFile
	index string
	// saves are the changes of each save call, and sizes the size of each
	// body.
	saves [][]dispatcherapi.MemoryChange
	sizes []int
	// refuse gives the error of a change of the name.
	refuse map[string]string
	// status is the answer of each call when it is not 0.
	status int
}

func (f *fakeMemory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status != 0 {
		writeProblem(w, f.status, "the fake Dispatcher refuses")
		return
	}
	switch r.URL.Path {
	case dispatcherapi.Path + "/executions/x/memory":
		download := dispatcherapi.MemoryDownload{Index: f.index}
		for _, file := range f.files {
			download.Files = append(download.Files, file)
		}
		_ = json.NewEncoder(w).Encode(download)
	case dispatcherapi.Path + "/executions/x/memory/save":
		body, _ := io.ReadAll(r.Body)
		var save dispatcherapi.MemorySave
		if err := json.Unmarshal(body, &save); err != nil || len(body) > dispatcherapi.MaxMemorySave {
			writeProblem(w, http.StatusBadRequest, "not a save")
			return
		}
		f.saves, f.sizes = append(f.saves, save.Files), append(f.sizes, len(body))
		var saved dispatcherapi.MemorySaved
		for _, c := range save.Files {
			result := dispatcherapi.MemorySaveResult{Name: c.Name}
			switch {
			case f.refuse[c.Name] != "":
				result.Error = f.refuse[c.Name]
			case c.Delete:
				result.Version = f.files[c.Name].Version + 1
				delete(f.files, c.Name)
			default:
				result.Version, result.Hash = f.files[c.Name].Version+1, dispatcherapi.TextSHA256(c.Text)
				f.files[c.Name] = dispatcherapi.MemoryFile{Name: c.Name, Text: c.Text, Version: result.Version,
					Hash: result.Hash}
			}
			saved.Files = append(saved.Files, result)
		}
		_ = json.NewEncoder(w).Encode(saved)
	default:
		http.NotFound(w, r)
	}
}

// lastSave is the changes of the last save call (nil: none).
func (f *fakeMemory) lastSave() []dispatcherapi.MemoryChange {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.saves) == 0 {
		return nil
	}
	return f.saves[len(f.saves)-1]
}

func (f *fakeMemory) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saves)
}

// memoryOf is a memory sync of the Execution x with the fake Dispatcher,
// which has the files. It gives the sync, the fake, the memory folder
// and the wrapper's log.
func memoryOf(t *testing.T, files ...dispatcherapi.MemoryFile) (*memorySync, *fakeMemory, string, *bytes.Buffer) {
	t.Helper()
	fake := &fakeMemory{files: map[string]dispatcherapi.MemoryFile{}, refuse: map[string]string{}}
	for _, f := range files {
		f.Hash = dispatcherapi.TextSHA256(f.Text)
		fake.files[f.Name] = f
		fake.index += "- [" + f.Name + "](" + f.Name + ")\n"
	}
	cfg := config{home: t.TempDir()}
	var log bytes.Buffer
	return syncWith(t, fake, cfg, &log), fake, cfg.memoryDir(), &log
}

// emptyMemory is the memory sync of an Execution whose Project has no
// memory yet, in the folder of cfg.
func emptyMemory(t *testing.T, cfg config, log io.Writer) *memorySync {
	t.Helper()
	return syncWith(t, &fakeMemory{files: map[string]dispatcherapi.MemoryFile{}}, cfg, log)
}

// syncWith is the memory sync of the Execution x, in the folder of cfg,
// with the fake Dispatcher.
func syncWith(t *testing.T, fake *fakeMemory, cfg config, log io.Writer) *memorySync {
	t.Helper()
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	identity := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(identity, []byte("jwt"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.dispatcherURL, cfg.execution, cfg.identityFile = server.URL, "x", identity
	m := newMemorySync(cfg, newClient(cfg), runUser{}, log)
	t.Cleanup(m.close)
	return m
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func names(changes []dispatcherapi.MemoryChange) []string {
	var list []string
	for _, c := range changes {
		list = append(list, c.Name)
	}
	return list
}

func TestTheRestoreWritesTheFilesAndMemoryMdOfTheProject(t *testing.T) {
	m, _, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "Run make dbz first.\n", Version: 3})
	// What an Execution before left in the folder goes.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "old.md"), "old")

	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, filepath.Join(dir, "db.md")); got != "Run make dbz first.\n" {
		t.Errorf("db.md is %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "MEMORY.md")); got != "- [db.md](db.md)\n" {
		t.Errorf("MEMORY.md is %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Errorf("the folder has %d files, want db.md and MEMORY.md only", len(entries))
	}
	if got := m.problems(); got != nil {
		t.Errorf("problems %q, want none", got)
	}
}

func TestAChangedFileIsSentWithItsBaseAndANewFileWithBase0(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 3},
		dispatcherapi.MemoryFile{Name: "same.md", Text: "same", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "db.md"), "two")
	writeFile(t, filepath.Join(dir, "new.md"), "new")

	m.save(context.Background())

	got := fake.lastSave()
	want := []dispatcherapi.MemoryChange{{Name: "db.md", BaseVersion: 3, Text: "two"}, {Name: "new.md", Text: "new"}}
	if !slices.Equal(got, want) {
		t.Errorf("the save sent %+v, want %+v", got, want)
	}
}

func TestADeletedFileIsSentAsADeleteFromItsBase(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 2})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "db.md")); err != nil {
		t.Fatal(err)
	}

	m.save(context.Background())

	want := []dispatcherapi.MemoryChange{{Name: "db.md", BaseVersion: 2, Delete: true}}
	if got := fake.lastSave(); !slices.Equal(got, want) {
		t.Errorf("the save sent %+v, want %+v", got, want)
	}
}

func TestMemoryMdIsNeverSent(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Claude Code writes the index after each memory write.
	writeFile(t, filepath.Join(dir, "MEMORY.md"), "- [db](db.md) — changed by Claude Code\n- [x](x.md)\n")
	writeFile(t, filepath.Join(dir, "x.md"), "x")

	m.save(context.Background())
	if err := os.Remove(filepath.Join(dir, "MEMORY.md")); err != nil {
		t.Fatal(err)
	}
	m.save(context.Background())

	for _, save := range fake.saves {
		if slices.Contains(names(save), "MEMORY.md") {
			t.Errorf("a save sent MEMORY.md: %+v", save)
		}
	}
	if got := names(fake.lastSave()); !slices.Equal(got, []string{"x.md"}) {
		t.Errorf("the saves sent %v, want x.md once", got)
	}
}

func TestALinkInTheFolderIsNotFollowed(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	writeFile(t, secret, "a file of root's")
	// A link in place of a known file, a new link, and a second link of a
	// file outside the folder.
	if err := os.Remove(filepath.Join(dir, "db.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db.md", "steal.md"} {
		if err := os.Symlink(secret, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(secret, filepath.Join(dir, "hard.md")); err != nil {
		t.Fatal(err)
	}

	m.save(context.Background())

	for _, save := range fake.saves {
		for _, c := range save {
			if strings.Contains(c.Text, "root's") || c.Delete {
				t.Errorf("the save sent %+v", c)
			}
		}
	}
	problems := strings.Join(m.problems(), "\n")
	for _, name := range []string{"db.md", "steal.md", "hard.md"} {
		if !strings.Contains(problems, name+": not saved") {
			t.Errorf("no problem for the link %s in %q", name, problems)
		}
	}
}

func TestASecondEndPassSendsNothingNew(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "db.md"), "one")
	m.save(context.Background())
	if fake.calls() != 1 {
		t.Fatalf("%d save calls, want 1", fake.calls())
	}

	m.save(context.Background())
	m.save(context.Background())

	if fake.calls() != 1 {
		t.Errorf("%d save calls after two passes with no change, want 1: %+v", fake.calls(), fake.saves)
	}
	// The next change goes from the version that the save made.
	writeFile(t, filepath.Join(dir, "db.md"), "two")
	m.save(context.Background())
	want := []dispatcherapi.MemoryChange{{Name: "db.md", BaseVersion: 1, Text: "two"}}
	if got := fake.lastSave(); !slices.Equal(got, want) {
		t.Errorf("the save sent %+v, want %+v", got, want)
	}
}

func TestAFileOverTheLimitsIsNotSentAndTheEndCallSaysSo(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "big.md"), strings.Repeat("x", dispatcherapi.MaxMemoryFileSize+1))
	writeFile(t, filepath.Join(dir, "notes.txt"), "not markdown")
	writeFile(t, filepath.Join(dir, "binary.md"), "\xff\xfe")
	writeFile(t, filepath.Join(dir, "ok.md"), "ok")

	m.save(context.Background())

	if got := names(fake.lastSave()); !slices.Equal(got, []string{"ok.md"}) {
		t.Errorf("the save sent %v, want ok.md only", got)
	}
	problems := strings.Join(m.problems(), "\n")
	for _, want := range []string{"big.md: not saved: it has 65537 bytes, more than the limit of 65536",
		"notes.txt: not saved: a memory file is a .md file", "binary.md: not saved: it is not UTF-8 text"} {
		if !strings.Contains(problems, want) {
			t.Errorf("the problems %q do not say %q", problems, want)
		}
	}
	// A file that gets under the limit is saved, and its problem goes.
	writeFile(t, filepath.Join(dir, "big.md"), "small now")
	m.save(context.Background())
	if strings.Contains(strings.Join(m.problems(), "\n"), "big.md") {
		t.Errorf("the problem of big.md stays after its save: %q", m.problems())
	}
}

func TestARefusedChangeIsReportedAndGoesAgainOnlyWhenItChanges(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	fake.refuse["bad name!.md"] = "the name of a memory file must be one plain file name"
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "bad name!.md"), "one")

	m.save(context.Background())
	m.save(context.Background())

	if fake.calls() != 1 {
		t.Errorf("%d save calls, want 1: the same refused change went again", fake.calls())
	}
	if got := m.problems(); !slices.Equal(got, []string{"bad name!.md: not saved: " + fake.refuse["bad name!.md"]}) {
		t.Errorf("problems %q", got)
	}
	writeFile(t, filepath.Join(dir, "bad name!.md"), "two")
	m.save(context.Background())
	if fake.calls() != 2 {
		t.Errorf("%d save calls, want 2: a changed file goes again", fake.calls())
	}
}

func TestAFailedDownloadLeavesTheFolderEmptyAndTheEndCallSaysSo(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 1})
	fake.status = http.StatusBadGateway

	if err := m.restore(context.Background()); err != nil {
		t.Fatalf("a failed download stopped the restore: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("the folder has %d files (%v), want an empty folder", len(entries), err)
	}
	problems := m.problems()
	if len(problems) != 1 || !strings.Contains(problems[0], "the download of the Factory memory failed") ||
		!strings.Contains(problems[0], "502") {
		t.Errorf("problems %q", problems)
	}
	// The saves work when the Dispatcher answers again.
	fake.status = 0
	writeFile(t, filepath.Join(dir, "new.md"), "new")
	m.save(context.Background())
	if got := names(fake.lastSave()); !slices.Equal(got, []string{"new.md"}) {
		t.Errorf("the save sent %v, want new.md", got)
	}
}

func TestAfterA409NoSaveGoes(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "db.md"), "one")
	fake.status = http.StatusConflict

	m.save(context.Background())
	fake.status = 0
	m.save(context.Background())

	if fake.calls() != 0 {
		t.Errorf("%d save calls after the 409, want 0", fake.calls())
	}
	if got := strings.Join(m.problems(), "\n"); !strings.Contains(got, "a save of the Factory memory failed") {
		t.Errorf("problems %q", got)
	}
}

// Go's JSON writes < > & as 6 bytes, so a save of files at their limit
// is larger than its text. Each call stays in the Dispatcher's limit.
func TestASaveAtTheLimitGoesInCallsUnderTheBodyLimit(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("<", dispatcherapi.MaxMemoryFileSize)
	for i := range dispatcherapi.MaxMemoryFiles {
		writeFile(t, filepath.Join(dir, "f"+string(rune('a'+i/26))+string(rune('a'+i%26))+".md"), text)
	}

	m.save(context.Background())

	if fake.calls() < 2 {
		t.Fatalf("%d save calls, want more than 1 for %d bytes of JSON", fake.calls(), 6*dispatcherapi.MaxMemoryFiles*len(text))
	}
	sent := 0
	for i, size := range fake.sizes {
		if size > dispatcherapi.MaxMemorySave {
			t.Errorf("save call %d has %d bytes, more than the limit of %d", i, size, dispatcherapi.MaxMemorySave)
		}
		sent += len(fake.saves[i])
	}
	if sent != dispatcherapi.MaxMemoryFiles {
		t.Errorf("the saves sent %d files, want %d", sent, dispatcherapi.MaxMemoryFiles)
	}
}

// A download at the limit is larger than the other answers of the
// Dispatcher: 200 files of 64 KB, which JSON can make 6 times larger.
func TestARestoreAtTheLimitWritesEachFile(t *testing.T) {
	var files []dispatcherapi.MemoryFile
	text := strings.Repeat("<", dispatcherapi.MaxMemoryFileSize)
	for i := range dispatcherapi.MaxMemoryFiles {
		files = append(files, dispatcherapi.MemoryFile{Name: "f" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + ".md",
			Text: text, Version: 1})
	}
	m, _, dir, _ := memoryOf(t, files...)

	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := m.problems(); got != nil {
		t.Fatalf("problems %q", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != dispatcherapi.MaxMemoryFiles+1 {
		t.Errorf("the folder has %d files, want %d and MEMORY.md", len(entries), dispatcherapi.MaxMemoryFiles)
	}
}

func TestABatchHasAtMostTheChangesOfOneCall(t *testing.T) {
	changes := make([]memoryChange, dispatcherapi.MaxMemoryChanges+1)
	for i := range changes {
		changes[i].Name, changes[i].Delete = "f.md", true
	}
	batches := memoryBatches(changes)
	if len(batches) != 2 || len(batches[0]) != dispatcherapi.MaxMemoryChanges || len(batches[1]) != 1 {
		t.Errorf("batches of %d changes: %d", len(changes), len(batches))
	}
}
