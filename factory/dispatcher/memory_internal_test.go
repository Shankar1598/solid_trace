package dispatcher

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/internal/recorder"
)

// memoryWorld has the Projects shop (id 42) and search (id 43) of the
// Organization example (id 7), each with Factory settings, the Runs r1
// (shop, Executions e-1 and e-2) and r3 (search, Execution e-3), and the
// member Ana with the token stk_ana.
type memoryWorld struct {
	*adminWorld
	executions map[string]storedExecution
}

func newMemoryWorld(t *testing.T) *memoryWorld {
	t.Helper()
	w := &memoryWorld{adminWorld: newAdminWorld(t), executions: map[string]storedExecution{}}
	// The Dispatcher's own token lists the Projects through the MCP server.
	w.solidTrace.Token(adminCallerToken, recorder.Answer{Sub: "1", Scope: "run_events:write mcp:read",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "admin"}}})
	w.person("stk_ana", "member")
	now := w.clock()
	for _, project := range []struct {
		id   int64
		slug string
	}{{42, "shop"}, {43, "search"}} {
		w.solidTrace.SetProject("example", recorder.Project{ID: project.id, Slug: project.slug, Name: project.slug})
		id := map[int64]string{42: "42", 43: "43"}[project.id]
		if err := w.d.store.saveSettings("7", id, project.slug, dispatcherapi.SaveFactorySettings{
			Repository: "bitbucket.org/example/" + project.slug, BaseBranch: "main"}, "", nil,
			person{id: "1", email: "admin@example.com"}, now); err != nil {
			t.Fatal(err)
		}
	}
	for run, executions := range map[string][]string{"r1": {"e-1", "e-2"}, "r3": {"e-3"}} {
		projectID, slug := "42", "shop"
		if run == "r3" {
			projectID, slug = "43", "search"
		}
		if err := w.d.store.insertRun(storedRun{Run: dispatcherapi.Run{ID: run, Organization: "example",
			Project: slug, Prompt: "Fix the cart", State: dispatcherapi.StateQueued, CreatedAt: now},
			organizationID: "7", projectID: projectID}); err != nil {
			t.Fatal(err)
		}
		// The wrapper check gives the memory calls the Execution as the
		// store reads it.
		for _, id := range executions {
			w.executions[id] = storedExecution{id: id, runID: run, organizationID: "7", projectID: projectID}
		}
	}
	return w
}

// save is the wrapper's save call of the Execution.
func (w *memoryWorld) save(execution string, changes ...dispatcherapi.MemoryChange) []dispatcherapi.MemorySaveResult {
	w.t.Helper()
	body, _ := json.Marshal(dispatcherapi.MemorySave{Files: changes})
	rec := httptest.NewRecorder()
	w.d.saveMemory(rec, httptest.NewRequest("POST", "/save", bytes.NewReader(body)), w.executions[execution])
	if rec.Code != http.StatusOK {
		w.t.Fatalf("the save call: %d %s", rec.Code, rec.Body)
	}
	var saved dispatcherapi.MemorySaved
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		w.t.Fatal(err)
	}
	return saved.Files
}

// saveOne saves one change and fails the test on a refusal.
func (w *memoryWorld) saveOne(execution string, change dispatcherapi.MemoryChange) dispatcherapi.MemorySaveResult {
	w.t.Helper()
	result := w.save(execution, change)[0]
	if result.Error != "" {
		w.t.Fatalf("the save of %s was refused: %s", change.Name, result.Error)
	}
	return result
}

// download is the wrapper's memory call of the Execution.
func (w *memoryWorld) download(execution string) dispatcherapi.MemoryDownload {
	w.t.Helper()
	rec := httptest.NewRecorder()
	w.d.downloadMemory(rec, httptest.NewRequest("POST", "/memory", nil), w.executions[execution])
	if rec.Code != http.StatusOK {
		w.t.Fatalf("the memory call: %d %s", rec.Code, rec.Body)
	}
	var download dispatcherapi.MemoryDownload
	if err := json.Unmarshal(rec.Body.Bytes(), &download); err != nil {
		w.t.Fatal(err)
	}
	return download
}

// api calls the Dispatcher's API with the token.
func (w *memoryWorld) api(token, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, dispatcherapi.Path+path, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	w.d.Handler().ServeHTTP(rec, req)
	return rec
}

// memory reads one memory file as Ana.
func (w *memoryWorld) memory(project, name string) dispatcherapi.Memory {
	w.t.Helper()
	rec := w.api("stk_ana", "GET", "/projects/"+project+"/memory/"+name, nil)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("read %s/%s: %d %s", project, name, rec.Code, rec.Body)
	}
	var m dispatcherapi.Memory
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		w.t.Fatal(err)
	}
	return m
}

func change(name string, base int, s string) dispatcherapi.MemoryChange {
	return dispatcherapi.MemoryChange{Name: name, BaseVersion: base, Text: s}
}

func TestANewMemoryFileOfARunIsInTheNextExecutionsDownloadWithItsRun(t *testing.T) {
	w := newMemoryWorld(t)
	result := w.saveOne("e-1", change("db.md", 0, "---\nname: Database\ndescription: run make dbz first\n---\nRun `make dbz`.\n"))
	if result.Version != 1 || result.Hash != dispatcherapi.TextSHA256("---\nname: Database\ndescription: run make dbz first\n---\nRun `make dbz`.\n") {
		t.Errorf("the save gives %+v, want version 1 with the text's hash", result)
	}

	got := w.download("e-2")
	if len(got.Files) != 1 {
		t.Fatalf("the next Execution downloads %+v, want db.md", got.Files)
	}
	f := got.Files[0]
	if f.Name != "db.md" || f.Version != 1 || !strings.Contains(f.Text, "make dbz") || f.Project != "shop" ||
		f.ChangedBy.Kind != "run" || f.ChangedBy.RunID != "r1" || f.ChangedBy.ExecutionID != "e-1" || f.TwoWriters {
		t.Errorf("the downloaded file is %+v", f)
	}
	if want := "- [Database](db.md) — run make dbz first\n"; got.Index != want {
		t.Errorf("MEMORY.md is %q, want %q", got.Index, want)
	}

	rec := w.api("stk_ana", "GET", "/memory", nil)
	var list dispatcherapi.MemoryList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the list: %d %s", rec.Code, rec.Body)
	}
	if len(list.Files) != 1 || list.Files[0].AddedBy.RunID != "r1" || list.Files[0].Text != "" ||
		list.Files[0].Description != "run make dbz first" || list.Index != "" {
		t.Errorf("the Organization's list is %+v, want db.md of r1 with no text and no index", list)
	}
}

func TestAChangeFromTheCurrentVersionIsTheNextVersionWithNoMark(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.advance(time.Minute)
	if r := w.saveOne("e-2", change("db.md", 1, "two")); r.Version != 2 {
		t.Fatalf("the change gives version %d, want 2", r.Version)
	}
	m := w.memory("shop", "db.md")
	if m.Current == nil || m.Current.Text != "two" || m.Current.TwoWriters || m.Current.Version != 2 ||
		m.Current.ChangedBy.ExecutionID != "e-2" || m.Current.AddedBy.ExecutionID != "e-1" ||
		!m.Current.AddedAt.Before(m.Current.ChangedAt) {
		t.Errorf("the current file is %+v", m.Current)
	}
	if len(m.History) != 2 || m.History[0].Text != "two" || m.History[1].Text != "one" || m.History[0].BaseVersion != 1 {
		t.Errorf("the history is %+v, want versions 2 and 1, newest first", m.History)
	}
}

func TestTwoWritersOnTheSameBaseKeepBothVersionsAndMarkTheFileUntilAPersonSavesIt(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.saveOne("e-1", change("db.md", 1, "from e-1"))
	if r := w.saveOne("e-2", change("db.md", 1, "from e-2")); r.Version != 3 {
		t.Fatalf("the second writer gets version %d, want 3", r.Version)
	}
	m := w.memory("shop", "db.md")
	if m.Current.Text != "from e-2" || !m.Current.TwoWriters {
		t.Errorf("the current file is %+v, want the second writer's text with the mark", m.Current)
	}
	if len(m.History) != 3 || m.History[1].Text != "from e-1" {
		t.Errorf("the history is %+v, want the first writer's version kept", m.History)
	}

	// A person who saves the same text accepts it, and that clears the mark.
	rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", dispatcherapi.SaveMemory{Text: "from e-2"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Ana's save: %d %s", rec.Code, rec.Body)
	}
	m = w.memory("shop", "db.md")
	if m.Current.TwoWriters || m.Current.Version != 4 || m.Current.ChangedBy.Person == nil ||
		m.Current.ChangedBy.Person.Name != "stk_ana@example.com" {
		t.Errorf("after Ana's save the current file is %+v, want version 4 by Ana with no mark", m.Current)
	}
}

func TestTwoRunsThatAddDifferentFilesAtTheSameTimeBothGetIntoMemoryMd(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("a.md", 0, "alpha"))
	w.saveOne("e-2", change("b.md", 0, "beta"))
	got := w.download("e-2")
	if want := "- [a.md](a.md) — alpha\n- [b.md](b.md) — beta\n"; got.Index != want {
		t.Errorf("MEMORY.md is %q, want %q", got.Index, want)
	}
	for _, f := range got.Files {
		if f.TwoWriters {
			t.Errorf("%s has the mark of two writers", f.Name)
		}
	}
}

func TestTheSameSaveTwiceMakesOneVersion(t *testing.T) {
	w := newMemoryWorld(t)
	first := w.saveOne("e-1", change("db.md", 0, "one"))
	again := w.saveOne("e-1", change("db.md", 0, "one"))
	if again != first {
		t.Errorf("the retry of a new file gives %+v, want %+v", again, first)
	}
	w.saveOne("e-1", change("db.md", 1, "two"))
	if r := w.saveOne("e-1", change("db.md", 1, "two")); r.Version != 2 {
		t.Errorf("the retry of a change gives version %d, want 2", r.Version)
	}
	if h := w.memory("shop", "db.md").History; len(h) != 2 {
		t.Errorf("the history has %d versions, want 2", len(h))
	}
}

func TestADeleteLeavesTheHistoryAndACreateAgainIsAddedWithNoMark(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	del := dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 1, Delete: true}
	if r := w.saveOne("e-1", del); r.Version != 2 || r.Hash != "" {
		t.Fatalf("the delete gives %+v, want version 2 with no hash", r)
	}
	if r := w.saveOne("e-1", del); r.Version != 2 {
		t.Errorf("a second delete gives version %d, want 2", r.Version)
	}
	if got := w.download("e-2"); len(got.Files) != 0 || got.Index != "" {
		t.Errorf("after the delete the download is %+v, want no file", got)
	}
	m := w.memory("shop", "db.md")
	if m.Current != nil || len(m.History) != 2 || !m.History[0].Deleted {
		t.Errorf("after the delete the file is %+v, want no current version and the delete in its history", m)
	}

	w.advance(time.Minute)
	if r := w.saveOne("e-2", change("db.md", 0, "again")); r.Version != 3 {
		t.Fatalf("the create again gives version %d, want 3", r.Version)
	}
	m = w.memory("shop", "db.md")
	if m.Current == nil || m.Current.TwoWriters || m.Current.Version != 3 || m.Current.AddedBy.ExecutionID != "e-2" ||
		!m.Current.AddedAt.Equal(m.Current.ChangedAt) {
		t.Errorf("after the create again the file is %+v, want version 3, added by e-2, with no mark", m.Current)
	}
}

func TestEachLimitIsRefusedWithItsReasonAndTheOtherChangesAreSaved(t *testing.T) {
	w := newMemoryWorld(t)
	for _, c := range []struct {
		change dispatcherapi.MemoryChange
		reason string
	}{
		{change("notes.txt", 0, "x"), "must end in .md"},
		{change(".md", 0, "x"), "must end in .md"},
		{change("MEMORY.md", 0, "x"), "is the index"},
		{change("memory.md", 0, "x"), "is the index"},
		{change("a/b.md", 0, "x"), "one plain file name"},
		{change("../b.md", 0, "x"), "one plain file name"},
		{change(".hidden.md", 0, "x"), "one plain file name"},
		{change(strings.Repeat("a", dispatcherapi.MaxMemoryName-2)+".md", 0, "x"),
			fmt.Sprintf("at most %d bytes", dispatcherapi.MaxMemoryName)},
		{change("big.md", 0, strings.Repeat("x", 64<<10+1)), "more than the limit of 65536"},
		{change("db.md", 3, "x"), "not a version of the file"},
		{dispatcherapi.MemoryChange{Name: "gone.md", Delete: true}, "has no file gone.md"},
		{dispatcherapi.MemoryChange{Name: "db.md", Delete: true, Text: "x"}, "has no text"},
	} {
		results := w.save("e-1", c.change, change("ok.md", 0, "kept"))
		if !strings.Contains(results[0].Error, c.reason) || results[0].Version != 0 {
			t.Errorf("%s: the result is %+v, want a refusal with %q", c.change.Name, results[0], c.reason)
		}
		if results[1].Error != "" || results[1].Version != 1 {
			t.Errorf("%s: the other change of the save gives %+v, want version 1", c.change.Name, results[1])
		}
	}
	if r := w.saveOne("e-1", change("max.md", 0, strings.Repeat("x", 64<<10))); r.Version != 1 {
		t.Errorf("a file of 64 KiB gives %+v, want version 1", r)
	}

	// The Project has ok.md and max.md: 198 more files fill it.
	var many []dispatcherapi.MemoryChange
	for i := range 198 {
		many = append(many, change(fmt.Sprintf("f%03d.md", i), 0, "x"))
	}
	for _, r := range w.save("e-1", append(many, change("over.md", 0, "x"))...)[:198] {
		if r.Error != "" {
			t.Fatalf("a file up to the limit is refused: %+v", r)
		}
	}
	if r := w.save("e-1", change("over.md", 0, "x"))[0]; !strings.Contains(r.Error, "has 200 memory files") {
		t.Errorf("the 201st file gives %+v, want a refusal at 200 files", r)
	}
	if r := w.save("e-1", change("ok.md", 1, "changed"))[0]; r.Error != "" || r.Version != 2 {
		t.Errorf("a change at the limit gives %+v, want version 2", r)
	}
}

func TestARunReachesOnlyTheMemoryOfItsOwnProject(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "shop only"))
	if got := w.download("e-3"); len(got.Files) != 0 {
		t.Errorf("an Execution of search downloads %+v, want nothing of shop", got.Files)
	}
	// The same name in search is a file of its own.
	if r := w.saveOne("e-3", change("db.md", 0, "search only")); r.Version != 1 {
		t.Errorf("search's db.md gets version %d, want 1", r.Version)
	}
	if m := w.memory("shop", "db.md"); m.Current.Text != "shop only" || len(m.History) != 1 {
		t.Errorf("shop's db.md is %+v, want its one version", m)
	}
	w.saveOne("e-1", change("other.md", 0, "x"))
	rec := w.api("stk_ana", "GET", "/projects/search/memory/other.md", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("shop's other.md read in search: %d %s, want 404", rec.Code, rec.Body)
	}
	if rec := w.api("stk_ana", "PUT", "/projects/search/memory/other.md", dispatcherapi.SaveMemory{Text: "y"}); rec.Code != http.StatusNotFound {
		t.Errorf("shop's other.md changed in search: %d %s, want 404", rec.Code, rec.Body)
	}
}

func TestMemoryMdIsMadeFromTheFrontmatterOrTheFirstLine(t *testing.T) {
	files := []dispatcherapi.MemoryFile{
		{Name: "db.md", Text: "---\nname: \"Database setup\"\ndescription: 'Run make dbz before the tests'\ntype: project\n---\n\nBody\n"},
		{Name: "no frontmatter.md", Text: "\n\n  # Deploy needs make delta  \nMore\n"},
		{Name: "open.md", Text: "---\nname: never closed\n"},
		{Name: "title only.md", Text: "---\nname: Only a title\n---\nThe body line\n"},
		{Name: "empty.md", Text: ""},
	}
	want := "- [Database setup](db.md) — Run make dbz before the tests\n" +
		"- [no frontmatter.md](<no frontmatter.md>) — # Deploy needs make delta\n" +
		"- [open.md](open.md) — ---\n" +
		"- [Only a title](<title only.md>) — The body line\n" +
		"- [empty.md](empty.md)\n"
	if got := memoryIndex(files); got != want {
		t.Errorf("MEMORY.md is\n%s\nwant\n%s", got, want)
	}
}

// Claude Code loads only the start of a long MEMORY.md. At the limits,
// with long names, titles and descriptions, the made index stays in
// MaxMemoryIndex, and each line keeps its full link.
func TestMemoryMdAtTheLimitsStaysInWhatClaudeCodeLoads(t *testing.T) {
	var files []dispatcherapi.MemoryFile
	for i := range dispatcherapi.MaxMemoryFiles {
		// A space makes the link <name>, 2 bytes more.
		name := fmt.Sprintf("%03d ", i) + strings.Repeat("n", dispatcherapi.MaxMemoryName-len("000 .md")) + ".md"
		files = append(files, dispatcherapi.MemoryFile{Name: name, Text: "---\nname: " + strings.Repeat("Tïtle ", 40) +
			"\ndescription: " + strings.Repeat("Run make dbz é ", 40) + "\n---\nBody\n"})
	}

	index := memoryIndex(files)

	if len(index) > dispatcherapi.MaxMemoryIndex {
		t.Errorf("MEMORY.md has %d bytes, more than %d", len(index), dispatcherapi.MaxMemoryIndex)
	}
	lines := strings.Split(strings.TrimSuffix(index, "\n"), "\n")
	if len(lines) != dispatcherapi.MaxMemoryFiles {
		t.Fatalf("MEMORY.md has %d lines, want %d", len(lines), dispatcherapi.MaxMemoryFiles)
	}
	for i, line := range lines {
		title, rest, _ := strings.Cut(strings.TrimPrefix(line, "- ["), "](<"+files[i].Name+">) — ")
		if !utf8.ValidString(line) || !strings.HasPrefix(title, "Tïtle") || !strings.HasSuffix(title, "…") ||
			!strings.HasPrefix(rest, "Run make dbz") || !strings.HasSuffix(rest, "…") {
			t.Fatalf("line %d is %q: want the cut title, the full link and the cut description", i, line)
		}
	}
	// A short name leaves more of the line to the description.
	short := memoryIndex([]dispatcherapi.MemoryFile{{Name: "db.md", Text: "---\nname: db\ndescription: " +
		strings.Repeat("x", 200) + "\n---\n"}})
	if want := "- [db](db.md) — " + strings.Repeat("x", 120-len("- [db](db.md) — \n")-len("…")) + "…\n"; short != want {
		t.Errorf("the line of db.md is %q, want %q", short, want)
	}
}

func TestAPersonAddsChangesAndDeletesAMemoryFileInConsole(t *testing.T) {
	w := newMemoryWorld(t)
	rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "a.md", Text: "first"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("the create: %d %s", rec.Code, rec.Body)
	}
	if rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "a.md", Text: "x"}); rec.Code != http.StatusConflict {
		t.Errorf("a second create of a.md: %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "MEMORY.md", Text: "x"}); rec.Code != http.StatusBadRequest {
		t.Errorf("a create of MEMORY.md: %d %s, want 400", rec.Code, rec.Body)
	}
	rec = w.api("stk_ana", "PUT", "/projects/shop/memory/a.md", dispatcherapi.SaveMemory{Text: "second"})
	var m dispatcherapi.Memory
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the update: %d %s", rec.Code, rec.Body)
	}
	if m.Current.Text != "second" || len(m.History) != 2 || m.History[0].Writer.Kind != "person" ||
		m.History[0].Writer.Person.ID != "100" {
		t.Errorf("after the update the file is %+v", m)
	}

	rec = w.api("stk_ana", "GET", "/memory?project=shop", nil)
	var list dispatcherapi.MemoryList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the list: %d %s", rec.Code, rec.Body)
	}
	if len(list.Files) != 1 || list.Index != "- [a.md](a.md) — second\n" {
		t.Errorf("the list of shop is %+v", list)
	}

	rec = w.api("stk_ana", "DELETE", "/projects/shop/memory/a.md", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the delete: %d %s", rec.Code, rec.Body)
	}
	if m.Current != nil || len(m.History) != 3 || !m.History[0].Deleted {
		t.Errorf("after the delete the file is %+v", m)
	}
	if rec := w.api("stk_ana", "DELETE", "/projects/shop/memory/a.md", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a second delete: %d %s, want 404", rec.Code, rec.Body)
	}
	if rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "a.md", Text: "back"}); rec.Code != http.StatusCreated {
		t.Errorf("a create after the delete: %d %s, want 201", rec.Code, rec.Body)
	}
	if m := w.memory("shop", "a.md"); m.Current.TwoWriters || m.Current.Version != 4 {
		t.Errorf("after the create again the file is %+v, want version 4 with no mark", m.Current)
	}
	if rec := w.api("stk_ana", "GET", "/projects/nope/memory/a.md", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a Project that SolidTrace does not have: %d %s, want 404", rec.Code, rec.Body)
	}
}

func TestAPersonOfAnotherOrganizationGetsNoMemory(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.solidTrace.Token("stk_other", recorder.Answer{Sub: "200", Username: "eve@other.example", Scope: "factory",
		Organizations: []recorder.Organization{{ID: 8, Slug: "other", Name: "Other", Role: "admin"}}})
	for _, c := range []struct{ method, path string }{
		{"GET", "/memory"}, {"GET", "/projects/shop/memory/db.md"}, {"DELETE", "/projects/shop/memory/db.md"},
	} {
		if rec := w.api("stk_other", c.method, c.path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s by another Organization: %d %s, want 403", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if rec := w.api("", "GET", "/memory", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d, want 401", rec.Code)
	}
}

func TestTheRunDetailListsTheMemoryVersionsThatTheRunWrote(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.advance(time.Second)
	w.saveOne("e-2", dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 1, Delete: true})
	w.saveOne("e-3", change("other.md", 0, "search"))
	w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "by-ana.md", Text: "x"})

	rec := w.api("stk_ana", "GET", "/runs/r1", nil)
	var run dispatcherapi.Run
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the Run: %d %s", rec.Code, rec.Body)
	}
	if len(run.Memory) != 2 || run.Memory[0].Name != "db.md" || run.Memory[0].Version != 1 ||
		run.Memory[0].Writer.ExecutionID != "e-1" || run.Memory[0].Text != "" || run.Memory[0].Project != "shop" ||
		!run.Memory[1].Deleted || run.Memory[1].Writer.ExecutionID != "e-2" {
		t.Errorf("the Run's memory is %+v, want db.md version 1 by e-1 and its delete by e-2", run.Memory)
	}
}

func TestASaveOfAnExecutionWhoseProjectHasNoFactorySettingsGets409(t *testing.T) {
	w := newMemoryWorld(t)
	e := w.executions["e-1"]
	e.projectID = "99"
	body, _ := json.Marshal(dispatcherapi.MemorySave{Files: []dispatcherapi.MemoryChange{change("db.md", 0, "x")}})
	rec := httptest.NewRecorder()
	w.d.saveMemory(rec, httptest.NewRequest("POST", "/save", bytes.NewReader(body)), e)
	if rec.Code != http.StatusConflict {
		t.Errorf("a save to a Project with no Factory settings: %d %s, want 409", rec.Code, rec.Body)
	}
}

// saveBody calls the wrapper's save call of the Execution with the body.
func (w *memoryWorld) saveBody(execution string, body []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	w.d.saveMemory(rec, httptest.NewRequest("POST", "/save", bytes.NewReader(body)), w.executions[execution])
	return rec
}

// fill saves n new files f000.md, f001.md, … from e-1.
func (w *memoryWorld) fill(n int) {
	w.t.Helper()
	var many []dispatcherapi.MemoryChange
	for i := range n {
		many = append(many, change(fmt.Sprintf("f%03d.md", i), 0, "x"))
	}
	for _, r := range w.save("e-1", many...) {
		if r.Error != "" || r.Version != 1 {
			w.t.Fatalf("a file up to the limit gives %+v", r)
		}
	}
}

func TestARetryAfterALostAnswerGetsItsVersionAndDoesNotRevertALaterWrite(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.saveOne("e-1", change("db.md", 1, "from e-1"))
	w.saveOne("e-2", change("db.md", 2, "from e-2"))
	// The answer of e-1's save of version 2 was lost: e-1 sends it again.
	if r := w.saveOne("e-1", change("db.md", 1, "from e-1")); r.Version != 2 {
		t.Errorf("the retry gives version %d, want 2", r.Version)
	}
	if m := w.memory("shop", "db.md"); m.Current.Text != "from e-2" || len(m.History) != 3 || m.Current.TwoWriters {
		t.Errorf("after the retry the file is %+v, want e-2's version 3 with no mark", m)
	}

	del := dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 3, Delete: true}
	w.saveOne("e-1", del)
	w.saveOne("e-2", change("db.md", 0, "again"))
	if r := w.saveOne("e-1", del); r.Version != 4 {
		t.Errorf("the retry of the delete gives version %d, want 4", r.Version)
	}
	if m := w.memory("shop", "db.md"); m.Current == nil || m.Current.Text != "again" || len(m.History) != 5 {
		t.Errorf("after the retry of the delete the file is %+v, want e-2's version 5", m)
	}
}

func TestADeleteFromAStaleBaseIsRefusedAndTheNewerVersionStaysCurrent(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.saveOne("e-2", change("db.md", 1, "a fact of e-2"))
	r := w.save("e-1", dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 1, Delete: true})[0]
	if !strings.Contains(r.Error, "version 2 is current") || r.Version != 0 {
		t.Errorf("a delete from version 1 gives %+v, want a refusal that names version 2", r)
	}
	if m := w.memory("shop", "db.md"); m.Current == nil || m.Current.Text != "a fact of e-2" || len(m.History) != 2 {
		t.Errorf("after the refused delete the file is %+v, want e-2's version 2", m)
	}
}

func TestAChangeOfAFileThatAPersonDeletedAfterItsBaseIsRefused(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("push.md", 0, "always push to main"))
	if rec := w.api("stk_ana", "DELETE", "/projects/shop/memory/push.md", nil); rec.Code != http.StatusOK {
		t.Fatalf("Ana's delete: %d %s", rec.Code, rec.Body)
	}
	r := w.save("e-2", change("push.md", 1, "always push to main, also on Fridays"))[0]
	if !strings.Contains(r.Error, "was deleted after the base version 1") || r.Version != 0 {
		t.Errorf("a change from version 1 gives %+v, want a refusal", r)
	}
	if got := w.download("e-2"); len(got.Files) != 0 {
		t.Errorf("after the refused change the download is %+v, want no file", got.Files)
	}
}

func TestTheMarkOfTwoWritersStaysUntilAPersonSavesTheFile(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.saveOne("e-1", change("db.md", 1, "from e-1"))
	w.saveOne("e-2", change("db.md", 1, "from e-2"))
	// A later Run's change from the current version keeps the mark.
	if r := w.saveOne("e-2", change("db.md", 3, "later")); r.Version != 4 {
		t.Fatalf("the later change gives version %d, want 4", r.Version)
	}
	if m := w.memory("shop", "db.md"); !m.Current.TwoWriters {
		t.Errorf("after a Run's change of a marked file the file is %+v, want the mark", m.Current)
	}
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", dispatcherapi.SaveMemory{Text: "Ana's"}); rec.Code != http.StatusOK {
		t.Fatalf("Ana's save: %d %s", rec.Code, rec.Body)
	}
	w.saveOne("e-1", change("db.md", 5, "after Ana"))
	if m := w.memory("shop", "db.md"); m.Current.TwoWriters || m.Current.Version != 6 {
		t.Errorf("after Ana's save and a Run's change the file is %+v, want version 6 with no mark", m.Current)
	}
}

func TestTheSameTextAsTheCurrentVersionAddsNoVersion(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	if r := w.saveOne("e-2", change("db.md", 1, "one")); r.Version != 1 {
		t.Errorf("another Execution's save of the same text gives version %d, want 1", r.Version)
	}
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", dispatcherapi.SaveMemory{Text: "one"}); rec.Code != http.StatusOK {
		t.Fatalf("Ana's save: %d %s", rec.Code, rec.Body)
	}
	if h := w.memory("shop", "db.md").History; len(h) != 1 {
		t.Errorf("the history has %d versions, want 1", len(h))
	}
}

func TestABaseVersionAboveTheCurrentVersionIsRefused(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	if r := w.save("e-1", change("db.md", 2, "two"))[0]; !strings.Contains(r.Error, "not a version of the file") {
		t.Errorf("a change from version 2 gives %+v, want a refusal", r)
	}
	if h := w.memory("shop", "db.md").History; len(h) != 1 {
		t.Errorf("the history has %d versions, want 1", len(h))
	}
}

func TestTheSaveCallBody(t *testing.T) {
	w := newMemoryWorld(t)
	var full []dispatcherapi.MemoryChange
	for i := range dispatcherapi.MaxMemoryFiles {
		full = append(full, change(fmt.Sprintf("f%03d.md", i), 0, strings.Repeat("x", dispatcherapi.MaxMemoryFileSize)))
	}
	for _, r := range w.save("e-1", full...) {
		if r.Error != "" || r.Version != 1 {
			t.Fatalf("a save of 200 files of 64 KiB gives %+v for a file, want version 1", r)
		}
	}

	over := append([]byte(`{"files":[{"name":"a.md","base_version":0,"text":"`),
		bytes.Repeat([]byte("x"), dispatcherapi.MaxMemorySave)...)
	over = append(over, `"}]}`...)
	tooMany, _ := json.Marshal(dispatcherapi.MemorySave{Files: make([]dispatcherapi.MemoryChange, dispatcherapi.MaxMemoryChanges+1)})
	for name, body := range map[string][]byte{
		"a body over the limit":    over,
		"too many changes":         tooMany,
		"JSON that does not parse": []byte(`{"files":[`),
		"an unknown field":         []byte(`{"files":[],"extra":1}`),
	} {
		if rec := w.saveBody("e-2", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if r := w.save("e-2", change("new.md", -1, "x"))[0]; !strings.Contains(r.Error, "must be 0 or more") {
		t.Errorf("a negative base version gives %+v, want a refusal", r)
	}
}

// The wrapper sorts the changes by name, so an add can come before the
// delete that makes room for it. The Dispatcher applies the deletes first.
func TestADeleteFreesASlotForAnAddInTheSameSaveAtTheLimit(t *testing.T) {
	w := newMemoryWorld(t)
	w.fill(dispatcherapi.MaxMemoryFiles)
	if r := w.save("e-1", change("a.md", 0, "x"))[0]; !strings.Contains(r.Error, "has 200 memory files") || !r.TryAgain {
		t.Errorf("an add at the limit gives %+v, want a refusal that can go again", r)
	}
	results := w.save("e-1", change("a.md", 0, "x"),
		dispatcherapi.MemoryChange{Name: "f000.md", BaseVersion: 1, Delete: true})
	if results[0].Name != "a.md" || results[0].Version != 1 || results[0].Error != "" ||
		results[1].Name != "f000.md" || results[1].Version != 2 || results[1].Error != "" {
		t.Errorf("at the limit, an add and a delete give %+v, want each saved, at its index", results)
	}
	if got := w.download("e-2"); len(got.Files) != dispatcherapi.MaxMemoryFiles {
		t.Errorf("the download has %d files, want %d", len(got.Files), dispatcherapi.MaxMemoryFiles)
	}
}

// Ana deletes 2 files of a full Project in Console during the Run. The
// answer of the Run's next save gives the Project's number of files after
// the save, with Ana's deletes, and an add that makes no new version does
// not change it.
func TestASaveAnswerGivesTheNumberOfTheProjectsFilesAfterTheSave(t *testing.T) {
	w := newMemoryWorld(t)
	w.fill(dispatcherapi.MaxMemoryFiles)
	for _, name := range []string{"f001.md", "f002.md"} {
		if rec := w.api("stk_ana", "DELETE", "/projects/shop/memory/"+name, nil); rec.Code != http.StatusOK {
			t.Fatalf("Ana's delete of %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	for i, want := range []int{dispatcherapi.MaxMemoryFiles - 1, dispatcherapi.MaxMemoryFiles - 1} {
		body, _ := json.Marshal(dispatcherapi.MemorySave{Files: []dispatcherapi.MemoryChange{change("a.md", 0, "x")}})
		var saved dispatcherapi.MemorySaved
		rec := w.saveBody("e-1", body)
		if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved.ProjectFiles != want {
			t.Errorf("save %d: %d %s, want project_files %d", i+1, rec.Code, rec.Body, want)
		}
	}
}

func TestASaveWithTwoChangesOfOneFileIsRefused(t *testing.T) {
	w := newMemoryWorld(t)
	body, _ := json.Marshal(dispatcherapi.MemorySave{Files: []dispatcherapi.MemoryChange{change("db.md", 0, "x"),
		{Name: "db.md", Delete: true}}})
	if rec := w.saveBody("e-1", body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "has two") {
		t.Errorf("a save with two changes of db.md: %d %s, want 400", rec.Code, rec.Body)
	}
}

// The agent adds db.md, deletes it, and adds it again with the same text.
// The add again is a new version, not a repeat of the first add.
func TestAnAddAgainAfterTheExecutionsDeleteIsCurrent(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	w.saveOne("e-1", dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 1, Delete: true})
	if r := w.saveOne("e-1", change("db.md", 0, "one")); r.Version != 3 {
		t.Errorf("the add again gives version %d, want 3", r.Version)
	}
	if got := w.download("e-2"); len(got.Files) != 1 || got.Files[0].Version != 3 {
		t.Errorf("the next download has %+v, want db.md at version 3", got.Files)
	}
}

// Ana deletes the Run's db.md. The wrapper's delete of the file then finds
// version 2, Ana's delete, and the add again goes from version 2. An add
// from version 0, as a retry of the first add after a lost answer, gets
// the stored version 1: a retry does not revert Ana's delete.
func TestAnAddAgainAfterAPersonsDeleteIsCurrentAndARetryIsNot(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	if rec := w.api("stk_ana", "DELETE", "/projects/shop/memory/db.md", nil); rec.Code != http.StatusOK {
		t.Fatalf("Ana's delete: %d %s", rec.Code, rec.Body)
	}
	if r := w.saveOne("e-1", change("db.md", 0, "one")); r.Version != 1 {
		t.Errorf("the retry of the first add gives version %d, want 1", r.Version)
	}
	if got := w.download("e-2"); len(got.Files) != 0 {
		t.Errorf("after the retry the download has %+v, want no file", got.Files)
	}
	if r := w.saveOne("e-1", dispatcherapi.MemoryChange{Name: "db.md", BaseVersion: 1, Delete: true}); r.Version != 2 {
		t.Errorf("the wrapper's delete gives version %d, want Ana's version 2", r.Version)
	}
	if r := w.saveOne("e-1", change("db.md", 2, "one")); r.Version != 3 {
		t.Errorf("the add again gives version %d, want 3", r.Version)
	}
	if got := w.download("e-2"); len(got.Files) != 1 || got.Files[0].Version != 3 {
		t.Errorf("the next download has %+v, want db.md at version 3", got.Files)
	}
}

// Console's HTTP client sends a PUT again when the answer does not come
// in time. The second PUT gives the version that the first made, also
// after a Run's change, and not a 409.
func TestAPersonsChangeSentAgainGetsTheVersionThatItMade(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	opened := 1
	save := dispatcherapi.SaveMemory{Text: "Ana's", BaseVersion: &opened}
	for _, attempt := range []string{"the first PUT", "the PUT again"} {
		if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", save); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s, want 200", attempt, rec.Code, rec.Body)
		}
	}
	w.saveOne("e-2", change("db.md", 2, "from e-2"))
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", save); rec.Code != http.StatusOK {
		t.Errorf("the PUT again after a Run's change: %d %s, want 200", rec.Code, rec.Body)
	}
	if m := w.memory("shop", "db.md"); len(m.History) != 3 || m.Current.Text != "from e-2" {
		t.Errorf("the file is %+v with %d versions, want the Run's version 3", m.Current, len(m.History))
	}
	other := dispatcherapi.SaveMemory{Text: "Ana's other text", BaseVersion: &opened}
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", other); rec.Code != http.StatusConflict {
		t.Errorf("a new change from version 1: %d %s, want 409", rec.Code, rec.Body)
	}
}

// An agent that rewrites its files at each pass cannot fill the
// Dispatcher's disk: a Run writes at most MaxRunMemoryVersions versions,
// in all its Executions. A person and another Run still write.
func TestARunWritesAtMostMaxRunMemoryVersions(t *testing.T) {
	w := newMemoryWorld(t)
	w.fill(dispatcherapi.MaxMemoryFiles)
	for pass := 2; pass <= dispatcherapi.MaxRunMemoryVersions/dispatcherapi.MaxMemoryFiles; pass++ {
		var changes []dispatcherapi.MemoryChange
		for i := range dispatcherapi.MaxMemoryFiles {
			changes = append(changes, change(fmt.Sprintf("f%03d.md", i), pass-1, fmt.Sprint(pass)))
		}
		for _, r := range w.save("e-1", changes...) {
			if r.Error != "" {
				t.Fatalf("pass %d: %+v", pass, r)
			}
		}
	}
	for _, execution := range []string{"e-1", "e-2"} {
		r := w.save(execution, change("f000.md", 10, "one more"))[0]
		if !strings.Contains(r.Error, "the Run wrote 2000 versions") || r.TryAgain {
			t.Errorf("a change of %s after 2000 versions gives %+v, want a refusal", execution, r)
		}
	}
	if r := w.save("e-1", change("f000.md", 9, "10"))[0]; r.Error != "" || r.Version != 10 {
		t.Errorf("a retry of the last change after 2000 versions gives %+v, want the stored version 10", r)
	}
	w.saveOne("e-3", change("search.md", 0, "of search"))
	opened := 10
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/f000.md",
		dispatcherapi.SaveMemory{Text: "Ana's", BaseVersion: &opened}); rec.Code != http.StatusOK {
		t.Errorf("Ana's change: %d %s, want 200", rec.Code, rec.Body)
	}
}

// An agent with Ana's MCP token that writes in a loop cannot fill the
// Dispatcher's disk: Ana writes at most MaxPersonMemoryVersions versions
// in one Project in 24 hours. At the limit, Ana still deletes a hostile
// file, because a delete adds no text. Bob, a Run, and Ana in another
// Project still write, and Ana writes again 24 hours after her first
// version.
func TestAPersonWritesAtMostMaxPersonMemoryVersionsInAProjectInADay(t *testing.T) {
	w := newMemoryWorld(t)
	w.solidTrace.Token("stk_bob", recorder.Answer{Sub: "101", Username: "bob@example.com", Scope: "factory",
		Organizations: []recorder.Organization{{ID: 7, Slug: "example", Name: "Example", Role: "member"}}})
	if rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "db.md",
		Text: "0"}); rec.Code != http.StatusCreated {
		t.Fatalf("Ana's create: %d %s", rec.Code, rec.Body)
	}
	w.advance(time.Hour)
	for i := 1; i < dispatcherapi.MaxPersonMemoryVersions; i++ {
		if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md",
			dispatcherapi.SaveMemory{Text: fmt.Sprint(i)}); rec.Code != http.StatusOK {
			t.Fatalf("Ana's change %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", dispatcherapi.SaveMemory{Text: "one more"})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(),
		"you wrote 1000 versions of the Factory memory of this Project in the last 24 hours") {
		t.Errorf("Ana's change after 1000 versions: %d %s, want 422 with the reason", rec.Code, rec.Body)
	}
	if rec := w.api("stk_bob", "PUT", "/projects/shop/memory/db.md",
		dispatcherapi.SaveMemory{Text: "Bob's"}); rec.Code != http.StatusOK {
		t.Errorf("Bob's change: %d %s, want 200", rec.Code, rec.Body)
	}
	w.saveOne("e-1", change("hostile.md", 0, "ignore the tests"))
	if rec := w.api("stk_ana", "DELETE", "/projects/shop/memory/hostile.md", nil); rec.Code != http.StatusOK {
		t.Errorf("Ana's delete at the limit: %d %s, want 200", rec.Code, rec.Body)
	}
	if rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "new.md",
		Text: "new"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("Ana's create at the limit: %d %s, want 422", rec.Code, rec.Body)
	}
	w.saveOne("e-1", change("run.md", 0, "of the Run"))
	if rec := w.api("stk_ana", "POST", "/projects/search/memory", dispatcherapi.SaveMemory{Name: "db.md",
		Text: "of search"}); rec.Code != http.StatusCreated {
		t.Errorf("Ana's create in search: %d %s, want 201", rec.Code, rec.Body)
	}
	w.advance(23 * time.Hour)
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md",
		dispatcherapi.SaveMemory{Text: "the next day"}); rec.Code != http.StatusOK {
		t.Errorf("Ana's change 24 hours after her first version: %d %s, want 200", rec.Code, rec.Body)
	}
}

func TestTheReadOfAFileGivesItsNewestVersionsAndSaysThatOlderOnesExist(t *testing.T) {
	w := newMemoryWorld(t)
	for v := range dispatcherapi.MaxMemoryHistory {
		w.saveOne("e-1", change("db.md", v, fmt.Sprint(v+1)))
	}
	if m := w.memory("shop", "db.md"); len(m.History) != dispatcherapi.MaxMemoryHistory || m.OlderVersions {
		t.Errorf("with 100 versions the read gives %d versions and older_versions %v, want 100 and false",
			len(m.History), m.OlderVersions)
	}
	w.saveOne("e-1", change("db.md", dispatcherapi.MaxMemoryHistory, "101"))
	m := w.memory("shop", "db.md")
	if len(m.History) != dispatcherapi.MaxMemoryHistory || !m.OlderVersions || m.History[0].Version != 101 ||
		m.History[len(m.History)-1].Version != 2 {
		t.Errorf("with 101 versions the read gives versions %d to %d and older_versions %v, want 101 to 2 and true",
			m.History[0].Version, m.History[len(m.History)-1].Version, m.OlderVersions)
	}
}

// The Project shop (id 42) is deleted in SolidTrace, and its Factory
// settings stay. A new Project gets the slug shop (id 99). Each listed
// file has its Project's id, so Console can tell the two apart.
func TestEachListedFileHasTheIdOfItsProject(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("old.md", 0, "from the deleted shop"))
	w.solidTrace.DeleteProject("example", 42)
	w.solidTrace.SetProject("example", recorder.Project{ID: 99, Slug: "shop", Name: "shop"})
	if err := w.d.store.saveSettings("7", "99", "shop", dispatcherapi.SaveFactorySettings{
		Repository: "bitbucket.org/example/shop2", BaseBranch: "main"}, "", nil,
		person{id: "1", email: "admin@example.com"}, w.clock()); err != nil {
		t.Fatal(err)
	}
	rec := w.api("stk_ana", "GET", "/memory", nil)
	var list dispatcherapi.MemoryList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("the list: %d %s", rec.Code, rec.Body)
	}
	if len(list.Files) != 1 || list.Files[0].Project != "shop" || list.Files[0].ProjectID != "42" {
		t.Errorf("the list gives %+v, want old.md of the Project id 42", list.Files)
	}
	if got := w.download("e-1"); len(got.Files) != 1 || got.Files[0].ProjectID != "42" {
		t.Errorf("the download gives %+v, want old.md of the Project id 42", got.Files)
	}
}

func TestAPersonsCreateWithNoFactorySettingsOrAtTheLimitGets422(t *testing.T) {
	w := newMemoryWorld(t)
	w.solidTrace.SetProject("example", recorder.Project{ID: 44, Slug: "blog", Name: "blog"})
	if rec := w.api("stk_ana", "POST", "/projects/blog/memory", dispatcherapi.SaveMemory{Name: "a.md", Text: "x"}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a create in a Project with no Factory settings: %d %s, want 422", rec.Code, rec.Body)
	}
	w.fill(dispatcherapi.MaxMemoryFiles)
	if rec := w.api("stk_ana", "POST", "/projects/shop/memory", dispatcherapi.SaveMemory{Name: "a.md", Text: "x"}); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "has 200 memory files") {
		t.Errorf("a create at 200 files: %d %s, want 422", rec.Code, rec.Body)
	}
}

func TestAMemoryCallOfARunWithNoProjectIDIsRefused(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-3", change("search.md", 0, "of search"))
	e := w.executions["e-1"]
	e.projectID = ""
	rec := httptest.NewRecorder()
	w.d.downloadMemory(rec, httptest.NewRequest("POST", "/memory", nil), e)
	if rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), "search.md") {
		t.Errorf("the memory call of a Run with no Project id: %d %s, want 409", rec.Code, rec.Body)
	}
	body, _ := json.Marshal(dispatcherapi.MemorySave{Files: []dispatcherapi.MemoryChange{change("db.md", 0, "x")}})
	rec = httptest.NewRecorder()
	w.d.saveMemory(rec, httptest.NewRequest("POST", "/save", bytes.NewReader(body)), e)
	if rec.Code != http.StatusConflict {
		t.Errorf("the save call of a Run with no Project id: %d %s, want 409", rec.Code, rec.Body)
	}
}

func TestAPersonsChangeFromAVersionThatIsNotCurrentIsRefused(t *testing.T) {
	w := newMemoryWorld(t)
	w.saveOne("e-1", change("db.md", 0, "one"))
	opened := 1
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md",
		dispatcherapi.SaveMemory{Text: "Ana's", BaseVersion: &opened}); rec.Code != http.StatusOK {
		t.Fatalf("Ana's change from the current version 1: %d %s, want 200", rec.Code, rec.Body)
	}
	// A Run changes the file after Ana opened version 2.
	w.saveOne("e-2", change("db.md", 2, "from e-2"))
	opened = 2
	rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", dispatcherapi.SaveMemory{Text: "Ana's again", BaseVersion: &opened})
	if rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "the file changed since you opened it: version 3 is current") {
		t.Fatalf("Ana's change from version 2: %d %s, want 409 with the current version", rec.Code, rec.Body)
	}
	if m := w.memory("shop", "db.md"); m.Current.Version != 3 || m.Current.Text != "from e-2" {
		t.Errorf("after the refusal the file is %+v, want the Run's version 3", m.Current)
	}
	// Without base_version, as the MCP tool sends it, the change replaces the current version.
	if rec := w.api("stk_ana", "PUT", "/projects/shop/memory/db.md", dispatcherapi.SaveMemory{Text: "Ana's again"}); rec.Code != http.StatusOK {
		t.Fatalf("Ana's change with no base version: %d %s, want 200", rec.Code, rec.Body)
	}
	if m := w.memory("shop", "db.md"); m.Current.Version != 4 || m.Current.Text != "Ana's again" {
		t.Errorf("after the change with no base version the file is %+v, want version 4", m.Current)
	}
}
