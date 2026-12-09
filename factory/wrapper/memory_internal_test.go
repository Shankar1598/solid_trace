package wrapper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	// lose is how many save calls get a 502 in place of their answer, after
	// the fake stored them.
	lose int
	// tryAgain gives each refusal TryAgain.
	tryAgain bool
	// limit is the most files: as the Dispatcher, the fake refuses an add
	// above it with TryAgain (0 for no limit).
	limit int
	// requests is the number of calls that the fake got.
	requests int
}

func (f *fakeMemory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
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
				result.Error, result.TryAgain = f.refuse[c.Name], f.tryAgain
			case f.limit > 0 && !c.Delete && f.files[c.Name].Version == 0 && len(f.files) >= f.limit:
				result.Error, result.TryAgain = fileLimit, true
			case c.Delete:
				result.Version = f.files[c.Name].Version + 1
				delete(f.files, c.Name)
			case f.files[c.Name].Hash == dispatcherapi.TextSHA256(c.Text):
				// The text of the current version: as the Dispatcher, no new
				// version.
				result.Version, result.Hash = f.files[c.Name].Version, f.files[c.Name].Hash
			default:
				result.Version, result.Hash = f.files[c.Name].Version+1, dispatcherapi.TextSHA256(c.Text)
				f.files[c.Name] = dispatcherapi.MemoryFile{Name: c.Name, Text: c.Text, Version: result.Version,
					Hash: result.Hash}
			}
			saved.Files = append(saved.Files, result)
		}
		saved.ProjectFiles = len(f.files)
		if f.lose > 0 {
			f.lose--
			writeProblem(w, http.StatusBadGateway, "the answer is lost")
			return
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

// file is the fake's current file name.
func (f *fakeMemory) file(name string) dispatcherapi.MemoryFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[name]
}

// tries is the number of calls that the fake got, also the refused ones.
func (f *fakeMemory) tries() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests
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

func readMemoryFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeMemoryFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func changeNames(changes []dispatcherapi.MemoryChange) []string {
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
	writeMemoryFile(t, filepath.Join(dir, "old.md"), "old")

	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := readMemoryFile(t, filepath.Join(dir, "db.md")); got != "Run make dbz first.\n" {
		t.Errorf("db.md is %q", got)
	}
	if got := readMemoryFile(t, filepath.Join(dir, "MEMORY.md")); got != "- [db.md](db.md)\n" {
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
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "two")
	writeMemoryFile(t, filepath.Join(dir, "new.md"), "new")

	m.save(context.Background(), memoryTries)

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

	m.save(context.Background(), memoryTries)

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
	writeMemoryFile(t, filepath.Join(dir, "MEMORY.md"), "- [db](db.md) — changed by Claude Code\n- [x](x.md)\n")
	writeMemoryFile(t, filepath.Join(dir, "x.md"), "x")

	m.save(context.Background(), memoryTries)
	if err := os.Remove(filepath.Join(dir, "MEMORY.md")); err != nil {
		t.Fatal(err)
	}
	m.save(context.Background(), memoryTries)

	for _, save := range fake.saves {
		if slices.Contains(changeNames(save), "MEMORY.md") {
			t.Errorf("a save sent MEMORY.md: %+v", save)
		}
	}
	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"x.md"}) {
		t.Errorf("the saves sent %v, want x.md once", got)
	}
}

func TestALinkInTheFolderIsNotFollowed(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(t.TempDir(), "secret")
	writeMemoryFile(t, secret, "a file of root's")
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

	m.save(context.Background(), memoryTries)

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
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "one")
	m.save(context.Background(), memoryTries)
	if fake.calls() != 1 {
		t.Fatalf("%d save calls, want 1", fake.calls())
	}

	m.save(context.Background(), memoryTries)
	m.save(context.Background(), memoryTries)

	if fake.calls() != 1 {
		t.Errorf("%d save calls after two passes with no change, want 1: %+v", fake.calls(), fake.saves)
	}
	// The next change goes from the version that the save made.
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "two")
	m.save(context.Background(), memoryTries)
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
	writeMemoryFile(t, filepath.Join(dir, "big.md"), strings.Repeat("x", dispatcherapi.MaxMemoryFileSize+1))
	writeMemoryFile(t, filepath.Join(dir, "notes.txt"), "not markdown")
	writeMemoryFile(t, filepath.Join(dir, "binary.md"), "\xff\xfe")
	writeMemoryFile(t, filepath.Join(dir, "ok.md"), "ok")

	m.save(context.Background(), memoryTries)

	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"ok.md"}) {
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
	writeMemoryFile(t, filepath.Join(dir, "big.md"), "small now")
	m.save(context.Background(), memoryTries)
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
	writeMemoryFile(t, filepath.Join(dir, "bad name!.md"), "one")

	m.save(context.Background(), memoryTries)
	m.save(context.Background(), memoryTries)

	if fake.calls() != 1 {
		t.Errorf("%d save calls, want 1: the same refused change went again", fake.calls())
	}
	if got := m.problems(); !slices.Equal(got, []string{"bad name!.md: not saved: " + fake.refuse["bad name!.md"]}) {
		t.Errorf("problems %q", got)
	}
	writeMemoryFile(t, filepath.Join(dir, "bad name!.md"), "two")
	m.save(context.Background(), memoryTries)
	if fake.calls() != 2 {
		t.Errorf("%d save calls, want 2: a changed file goes again", fake.calls())
	}
}

// With no download, the folder has only a MEMORY.md that says so: the
// agent can tell it from a Project with no memory. The save never sends
// that MEMORY.md.
func TestAFailedDownloadLeavesAMemoryMdThatSaysSoAndTheEndCallSaysSo(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 1})
	fake.status = http.StatusBadGateway

	if err := m.restore(context.Background()); err != nil {
		t.Fatalf("a failed download stopped the restore: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != dispatcherapi.MemoryIndex {
		t.Errorf("the folder has %v (%v), want only MEMORY.md", entries, err)
	}
	if got := readMemoryFile(t, filepath.Join(dir, dispatcherapi.MemoryIndex)); !strings.Contains(got,
		"The Factory memory did not load in this Execution") {
		t.Errorf("MEMORY.md is %q, want the line that the memory did not load", got)
	}
	problems := m.problems()
	if len(problems) != 1 || !strings.Contains(problems[0], "the download of the Factory memory failed") ||
		!strings.Contains(problems[0], "502") {
		t.Errorf("problems %q", problems)
	}
	// The saves work when the Dispatcher answers again.
	fake.status = 0
	writeMemoryFile(t, filepath.Join(dir, "new.md"), "new")
	m.save(context.Background(), memoryTries)
	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"new.md"}) {
		t.Errorf("the save sent %v, want new.md", got)
	}
}

func TestAfterA409NoSaveGoes(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "one")
	fake.status = http.StatusConflict

	m.save(context.Background(), memoryTries)
	fake.status = 0
	m.save(context.Background(), memoryTries)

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
		writeMemoryFile(t, filepath.Join(dir, "f"+string(rune('a'+i/26))+string(rune('a'+i%26))+".md"), text)
	}

	m.save(context.Background(), memoryTries)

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

// The temporary file of a write has a short name, so that a name at the
// file system's limit of 255 bytes is restored.
func TestTheRestoreWritesAFileWithANameAtTheFileSystemsLimit(t *testing.T) {
	name := strings.Repeat("a", 255-len(".md")) + ".md"
	m, _, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: name, Text: "long", Version: 1})

	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := readMemoryFile(t, filepath.Join(dir, name)); got != "long" {
		t.Errorf("the file is %q", got)
	}
	if got := m.problems(); got != nil {
		t.Errorf("problems %q, want none", got)
	}
}

// The agent can put a link in place of the memory folder before a
// take-over's restore. The restore removes the link, and does not write
// through it.
func TestARestoreRemovesALinkInPlaceOfTheFolder(t *testing.T) {
	m, _, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}

	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}

	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		t.Fatalf("the memory folder is %v (%v), want a folder", info.Mode(), err)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("the restore wrote %d files through the link", len(entries))
	}
	if got := readMemoryFile(t, filepath.Join(dir, "db.md")); got != "one" {
		t.Errorf("db.md is %q", got)
	}
}

// The Dispatcher stored a save whose answer the wrapper did not get. The
// next change of the file goes from the version that the save made, so it
// gets no mark of two writers, and a delete is not refused as stale.
func TestAfterALostSaveAnswerTheNextChangeGoesFromTheStoredVersion(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, dir string)
		want   dispatcherapi.MemoryChange
	}{
		{"change", func(t *testing.T, dir string) { writeMemoryFile(t, filepath.Join(dir, "db.md"), "three") },
			dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 3, Text: "three"}},
		{"delete", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "db.md")); err != nil {
				t.Fatal(err)
			}
		}, dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 3, Delete: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 2})
			if err := m.restore(context.Background()); err != nil {
				t.Fatal(err)
			}
			writeMemoryFile(t, filepath.Join(dir, "db.md"), "two")
			fake.lose = memoryTries
			m.save(context.Background(), memoryTries)
			if got := fake.file("db.md"); got.Version != 3 || got.Text != "two" {
				t.Fatalf("the fake has %+v, want version 3", got)
			}
			if got := strings.Join(m.problems(), "\n"); !strings.Contains(got, "a save of the Factory memory failed") {
				t.Fatalf("problems %q, want the failed save", got)
			}

			c.change(t, dir)
			m.save(context.Background(), memoryTries)

			if got := fake.lastSave(); !slices.Equal(got, []dispatcherapi.MemoryChange{c.want}) {
				t.Errorf("the save sent %+v, want %+v", got, c.want)
			}
			// The note of the failed save goes after a good save.
			if got := m.problems(); got != nil {
				t.Errorf("problems %q, want none", got)
			}
		})
	}
}

// A memory file that holds the value of a Run secret: the Dispatcher
// stores it masked. After a lost answer of its save, the wrapper finds the
// stored version, so the next save sends nothing, and a change goes from
// that version.
func TestAfterALostSaveAnswerOfAMaskedFileTheWrapperFindsTheStoredVersion(t *testing.T) {
	const value = "lin_api_memory-value"
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 2})
	m.client.mask = newMask([]string{value})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "the token is "+value)
	fake.lose = memoryTries
	m.save(context.Background(), memoryTries)
	masked := "the token is " + strings.Repeat("*", len(value))
	if got := fake.file("db.md"); got.Version != 3 || got.Text != masked {
		t.Fatalf("the fake has %+v, want version 3 with the value masked", got)
	}

	calls := fake.calls()
	m.save(context.Background(), memoryTries)
	if got := fake.calls(); got != calls {
		t.Errorf("a save with no change after the lost answer sent %+v", fake.lastSave())
	}
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "three "+value)
	m.save(context.Background(), memoryTries)
	want := dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 3, Text: "three " + strings.Repeat("*", len(value))}
	if got := fake.lastSave(); !slices.Equal(got, []dispatcherapi.MemoryChange{want}) {
		t.Errorf("the save sent %+v, want %+v", got, want)
	}
}

func TestARefusedDeleteGoesAgainOnlyWhenTheFileComesBack(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 2})
	fake.refuse["db.md"] = "db.md changed after the base version 2"
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "db.md")); err != nil {
		t.Fatal(err)
	}

	m.save(context.Background(), memoryTries)
	m.save(context.Background(), memoryTries)

	if fake.calls() != 1 {
		t.Errorf("%d save calls, want 1: the refused delete went again", fake.calls())
	}
	if got := m.problems(); !slices.Equal(got, []string{"db.md: not saved: " + fake.refuse["db.md"]}) {
		t.Errorf("problems %q", got)
	}
}

// An add after a delete goes from the version of the delete, so the
// Dispatcher does not take it as a repeat of the add before the delete.
func TestAnAddAfterADeleteGoesFromTheVersionOfTheDelete(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "db.md", Text: "one", Version: 2})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "db.md")); err != nil {
		t.Fatal(err)
	}
	m.save(context.Background(), memoryTries)
	m.save(context.Background(), memoryTries)
	if fake.calls() != 1 {
		t.Fatalf("%d save calls, want 1 delete", fake.calls())
	}

	writeMemoryFile(t, filepath.Join(dir, "db.md"), "back")
	m.save(context.Background(), memoryTries)

	want := []dispatcherapi.MemoryChange{{Name: "db.md", BaseVersion: 3, Text: "back"}}
	if got := fake.lastSave(); !slices.Equal(got, want) {
		t.Errorf("the save sent %+v, want %+v", got, want)
	}
}

func TestTheEndCallListsAtMostMaxMemoryNotesProblems(t *testing.T) {
	m, _, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := range maxMemoryNotes + 5 {
		writeMemoryFile(t, filepath.Join(dir, fmt.Sprintf("f%02d.txt", i)), "not markdown")
	}

	m.save(context.Background(), memoryTries)

	got := m.problems()
	if len(got) != maxMemoryNotes || got[0] != "f00.txt: not saved: a memory file is a .md file" ||
		got[maxMemoryNotes-1] != "6 more memory files were not saved" {
		t.Errorf("problems %q, want %d: the first %d, and the count of the others", got, maxMemoryNotes,
			maxMemoryNotes-1)
	}
}

// An uploads with no memory sync, as some tests make, saves no memory.
func TestAPassWithNoMemorySyncSavesNothing(t *testing.T) {
	(&uploads{}).finish(context.Background())
}

// At the limit of files, the agent deletes z.md and adds a.md in one pass.
// The delete goes first. An add that the Dispatcher refuses at the limit
// goes again at the next save, with no change.
func TestAtTheLimitOfFilesTheDeleteGoesFirstAndARefusedAddGoesAgain(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "z.md", Text: "old", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "z.md")); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "a.md"), "new fact")
	fake.refuse["a.md"] = "the Project has 200 memory files, the most that it can have"
	fake.tryAgain = true

	m.save(context.Background(), memoryTries)

	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"z.md", "a.md"}) {
		t.Errorf("the save sent %v, want the delete of z.md first", got)
	}
	if got := m.problems(); !slices.Equal(got, []string{"a.md: not saved: " + fake.refuse["a.md"]}) {
		t.Errorf("problems %q, want the refusal of a.md", got)
	}
	delete(fake.refuse, "a.md")
	m.save(context.Background(), memoryTries)
	if got := fake.file("a.md"); got.Text != "new fact" {
		t.Errorf("the fake has a.md %+v, want it saved at the next save", got)
	}
	if got := m.problems(); got != nil {
		t.Errorf("problems %q, want none", got)
	}
}

// The Project has 195 files, and another writer adds 5 after the
// restore. A hostile agent deletes 2 files and writes 1,000 new files of
// 64 KB. Each save sends at most one call, with at most the adds that the
// Project has room for as the wrapper knows it, and at least one add as a
// probe. The Dispatcher applies the deletes before the adds, so after
// the adds that it refuses at the limit, the Project has no room.
func TestAtTheLimitOfFilesASaveSendsOnlyTheAddsThatTheProjectHasRoomFor(t *testing.T) {
	var files []dispatcherapi.MemoryFile
	for i := range dispatcherapi.MaxMemoryFiles - 5 {
		files = append(files, dispatcherapi.MemoryFile{Name: fmt.Sprintf("f%03d.md", i), Text: "x", Version: 1})
	}
	m, fake, dir, _ := memoryOf(t, files...)
	fake.limit = dispatcherapi.MaxMemoryFiles
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	for i := range 5 {
		name := fmt.Sprintf("other%d.md", i)
		fake.files[name] = dispatcherapi.MemoryFile{Name: name, Text: "y", Version: 1, Hash: dispatcherapi.TextSHA256("y")}
	}
	fake.mu.Unlock()
	for _, name := range []string{"f000.md", "f001.md"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	text := strings.Repeat("x", dispatcherapi.MaxMemoryFileSize)
	for i := range 1000 {
		writeMemoryFile(t, filepath.Join(dir, fmt.Sprintf("n%04d.md", i)), text)
	}

	m.save(context.Background(), memoryTries)

	if got := changeNames(fake.lastSave()); fake.calls() != 1 || len(got) != 9 || fake.sizes[0] > dispatcherapi.MaxMemorySave {
		t.Fatalf("the first save sent %d calls, the last with %d changes, want one call with the 2 deletes and "+
			"the 7 adds that the Project has room for", fake.calls(), len(got))
	}
	problems := m.problems()
	if len(problems) != maxMemoryNotes || problems[0] != "n0002.md: not saved: "+fileLimit ||
		problems[maxMemoryNotes-1] != fmt.Sprintf("%d more memory files were not saved", 998-maxMemoryNotes+1) {
		t.Errorf("problems %q, want the limit of files for each new file that the Project has no room for", problems)
	}
	m.save(context.Background(), memoryTries)
	if got := changeNames(fake.lastSave()); fake.calls() != 2 || !slices.Equal(got, []string{"n0002.md"}) {
		t.Errorf("the second save sent %d calls, the last with %v, want one call with one add: the probe",
			fake.calls(), got)
	}
	if err := os.Remove(filepath.Join(dir, "f002.md")); err != nil {
		t.Fatal(err)
	}
	m.save(context.Background(), memoryTries)
	if got := changeNames(fake.lastSave()); fake.calls() != 3 || !slices.Equal(got, []string{"f002.md", "n0002.md"}) {
		t.Errorf("after the delete, %d calls, the last with %v, want a call with the delete and one add",
			fake.calls(), got)
	}
	if got := fake.file("n0002.md"); got.Text != text {
		t.Errorf("the fake has n0002.md of %d bytes, want it saved", len(got.Text))
	}
	m.save(context.Background(), memoryTries)
	if got := changeNames(fake.lastSave()); fake.calls() != 4 || !slices.Equal(got, []string{"n0003.md"}) {
		t.Errorf("a save after the add sent %d calls, the last with %v, want one call with the probe",
			fake.calls(), got)
	}
}

// The Project has the most files, and the agent writes 3 new files. Ana
// deletes 3 files in Console during the Run. The probe finds the room,
// and the answer's number of files lets the next save send the other
// adds.
func TestWhenAPersonDeletesFilesDuringTheRunTheAgentsAddsAreSaved(t *testing.T) {
	var files []dispatcherapi.MemoryFile
	for i := range dispatcherapi.MaxMemoryFiles {
		files = append(files, dispatcherapi.MemoryFile{Name: fmt.Sprintf("f%03d.md", i), Text: "x", Version: 1})
	}
	m, fake, dir, _ := memoryOf(t, files...)
	fake.limit = dispatcherapi.MaxMemoryFiles
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.md", "b.md", "c.md"} {
		writeMemoryFile(t, filepath.Join(dir, name), "fact of "+name)
	}
	m.save(context.Background(), memoryTries)
	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"a.md"}) || fake.file("a.md").Version != 0 {
		t.Fatalf("the first save sent %v, want the probe a.md, which the full Project refuses", got)
	}

	fake.mu.Lock()
	for _, name := range []string{"f000.md", "f001.md", "f002.md"} {
		delete(fake.files, name)
	}
	fake.mu.Unlock()
	m.save(context.Background(), memoryTries)
	m.save(context.Background(), memoryTries)

	if got := changeNames(fake.lastSave()); fake.calls() != 3 || !slices.Equal(got, []string{"b.md", "c.md"}) {
		t.Errorf("%d calls, the last with %v, want the probe a.md, then b.md and c.md in one call", fake.calls(), got)
	}
	for _, name := range []string{"a.md", "b.md", "c.md"} {
		if got := fake.file(name); got.Text != "fact of "+name {
			t.Errorf("the fake has %s %+v, want it saved", name, got)
		}
	}
	if got := m.problems(); got != nil {
		t.Errorf("problems %q, want none", got)
	}
}

// Another writer adds x.md, and the wrapper learns of it from a download
// after a lost answer. The agent's add of x.md with the same text makes
// no file, so the Project keeps its room for 2 more adds.
func TestAnAddThatMakesNoFileDoesNotTakeRoom(t *testing.T) {
	var files []dispatcherapi.MemoryFile
	for i := range dispatcherapi.MaxMemoryFiles - 4 {
		files = append(files, dispatcherapi.MemoryFile{Name: fmt.Sprintf("f%03d.md", i), Text: "x", Version: 1})
	}
	m, fake, dir, _ := memoryOf(t, files...)
	fake.limit = dispatcherapi.MaxMemoryFiles
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "a.md"), "fact")
	fake.lose = memoryTries
	m.save(context.Background(), memoryTries)
	fake.mu.Lock()
	fake.files["x.md"] = dispatcherapi.MemoryFile{Name: "x.md", Text: "same", Version: 1,
		Hash: dispatcherapi.TextSHA256("same")}
	fake.mu.Unlock()
	writeMemoryFile(t, filepath.Join(dir, "x.md"), "same")
	m.save(context.Background(), memoryTries)
	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"x.md"}) || fake.file("x.md").Version != 1 {
		t.Fatalf("the save sent %v, want x.md, which makes no new version", got)
	}

	writeMemoryFile(t, filepath.Join(dir, "b.md"), "fact b")
	writeMemoryFile(t, filepath.Join(dir, "c.md"), "fact c")
	m.save(context.Background(), memoryTries)

	if got := changeNames(fake.lastSave()); !slices.Equal(got, []string{"b.md", "c.md"}) {
		t.Errorf("the save sent %v, want b.md and c.md: the Project has room for 2", got)
	}
	if got := m.problems(); got != nil {
		t.Errorf("problems %q, want none", got)
	}
}

// The save of the end gets a context that ended (the upload took the
// time). It sends nothing, and the end call lists each changed file.
func TestEachFileThatASaveHasNoTimeForIsInTheEndCall(t *testing.T) {
	m, fake, dir, _ := memoryOf(t, dispatcherapi.MemoryFile{Name: "old.md", Text: "one", Version: 1})
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "Run make dbz first.")
	if err := os.Remove(filepath.Join(dir, "old.md")); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()

	m.save(ended, memoryTries)

	want := []string{"db.md: not saved: the time for the save of the Factory memory ended",
		"old.md: not saved: the time for the save of the Factory memory ended"}
	if got := m.problems(); fake.calls() != 0 || !slices.Equal(got, want) {
		t.Errorf("%d save calls and problems %q, want no call and %q", fake.calls(), got, want)
	}
	m.save(context.Background(), memoryTries)
	if got := m.problems(); got != nil {
		t.Errorf("after a save with time, problems %q, want none", got)
	}
}

// The agent writes notes.txt, which the wrapper does not save, then
// renames it to notes.md. The end call does not list notes.txt, a file
// that is gone.
func TestTheNoteOfAFileGoesWhenTheFileLeavesTheFolder(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "notes.txt"), "Run make dbz first.")
	m.save(context.Background(), memoryTries)
	if got := m.problems(); len(got) != 1 || !strings.HasPrefix(got[0], "notes.txt: not saved") {
		t.Fatalf("problems %q, want the note of notes.txt", got)
	}
	if err := os.Rename(filepath.Join(dir, "notes.txt"), filepath.Join(dir, "notes.md")); err != nil {
		t.Fatal(err)
	}
	m.save(context.Background(), memoryTries)
	if got := m.problems(); fake.file("notes.md").Text != "Run make dbz first." || got != nil {
		t.Errorf("notes.md is %+v and problems %q, want notes.md saved and no problem", fake.file("notes.md"), got)
	}
}

// A Dispatcher that does not answer stops a pass of the uploads for at
// most passMemoryWait: the save of a pass has one try.
func TestTheSaveOfAPassHasOneTry(t *testing.T) {
	m, fake, dir, _ := memoryOf(t)
	if err := m.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeMemoryFile(t, filepath.Join(dir, "db.md"), "one")
	fake.status = http.StatusBadGateway
	before := fake.tries()
	(&uploads{memory: m}).pass(context.Background())
	if got := fake.tries() - before; got != 1 {
		t.Errorf("the pass sent %d calls, want 1", got)
	}
}
