package dispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Factory memory: one memory for each Project, which all its Runs
// read and write. Each memory file is a version history. The wrapper of
// an Execution downloads the current files before the harness starts and
// saves the files that the agent changed. A person reads, adds, changes
// and deletes them in Console. The Dispatcher makes MEMORY.md, the
// index, from the files at each read, so no two writers change one
// index.

// memoryWrite is one write of a memory file: a new text, or a delete.
type memoryWrite struct {
	name   string
	text   string
	delete bool
	// base is the version that the wrapper started from. A person's
	// write starts from the current version.
	base int
	// create is a person's new file: the file must have no current
	// version. A person's change and delete need a current version.
	create bool
	// opened is the version that a person opened for a change (nil when
	// not given). A change is refused when it is not the current version.
	opened *int
	writer dispatcherapi.MemoryWriter
}

func (w memoryWrite) byPerson() bool { return w.writer.Kind == dispatcherapi.MemoryWriterPerson }

// hash is the hash of the version that the write makes ("" for a delete).
func (w memoryWrite) hash() string {
	if w.delete {
		return ""
	}
	return dispatcherapi.TextSHA256(w.text)
}

// check says what is wrong with the name, the text or the base of the
// write ("" for nothing). The wrapper's save and a person's write use
// this one check.
func (w memoryWrite) check() string {
	if why := checkMemoryName(w.name); why != "" {
		return why
	}
	switch {
	case w.delete && w.text != "":
		return "a delete of " + w.name + " has no text"
	case w.base < 0:
		return "the base version of " + w.name + " must be 0 or more"
	case len(w.text) > dispatcherapi.MaxMemoryFileSize:
		return fmt.Sprintf("the memory file %s has %d bytes, more than the limit of %d", w.name, len(w.text),
			dispatcherapi.MaxMemoryFileSize)
	}
	return ""
}

// invalidMemory refuses a write whose name, text or base is not valid.
type invalidMemory string

func (i invalidMemory) Error() string { return string(i) }

// changedSinceOpened refuses a person's change of a file whose current
// version is not the version that the person opened: the current version.
type changedSinceOpened int

func (c changedSinceOpened) Error() string {
	return fmt.Sprintf("the file changed since you opened it: version %d is current", int(c))
}

// memoryResult is the version that a write made or found, or the refusal
// of the write.
type memoryResult struct {
	version int
	hash    string
	refusal error
}

// errFileLimit refuses a new file of a Project that has the most files.
// The change can go again after a delete.
var errFileLimit = problem(fmt.Sprintf("the Project has %d memory files, the most that it can have",
	dispatcherapi.MaxMemoryFiles))

// errRunVersions refuses a version of a Run that wrote the most versions.
var errRunVersions = problem(fmt.Sprintf("the Run wrote %d versions of the Factory memory, the most that "+
	"one Run can write", dispatcherapi.MaxRunMemoryVersions))

// errPersonVersions refuses a version with text of a person who wrote the
// most versions of the Project in the last day. A delete adds no text, so
// the limit does not refuse it: a person can always delete a hostile
// memory.
var errPersonVersions = problem(fmt.Sprintf("you wrote %d versions of the Factory memory of this Project in "+
	"the last 24 hours, the most that one person can write in a day: try again later",
	dispatcherapi.MaxPersonMemoryVersions))

// decideMemoryWrite applies the rules of a write to the file whose
// highest version is head (nil for none). hash is the write's hash.
// repeat is the version that the write repeats (memoryRepeat, 0 for
// none). files is the number of current files of the Project, and written
// the number of versions that the writer wrote: a Run's writer in all
// the Run, a person in the Project in the last day. It gives the version
// to add (nil for none) and the result.
func decideMemoryWrite(head *memoryHead, w memoryWrite, hash string, repeat, files, written int) (*memoryHead, memoryResult) {
	refuse := func(err error) (*memoryHead, memoryResult) { return nil, memoryResult{refusal: err} }

	// 1. The checks. A repeat of a stored write gets the stored version
	// and adds nothing, also when other versions came after it. Thus a
	// retry after a lost answer does not revert the change of another
	// writer.
	if why := w.check(); why != "" {
		return refuse(invalidMemory(why))
	}
	if repeat != 0 {
		return nil, memoryResult{version: repeat, hash: hash}
	}

	// 2. The base. A person starts from the current version, thus a
	// person's base is never stale.
	current, live := 0, false
	if head != nil {
		current, live = head.version, !head.deleted()
	}
	base := w.base
	if w.byPerson() {
		switch {
		case w.create && live:
			return refuse(errMemoryExists)
		case !w.create && !live:
			return refuse(errNotFound)
		case w.opened != nil && *w.opened != current:
			return refuse(changedSinceOpened(current))
		}
		base = current
	}
	if base > current {
		return refuse(problem(fmt.Sprintf("the base version %d of %s is not a version of the file", base, w.name)))
	}
	stale := base != current

	// 3. The writes that add nothing, and the refusals that keep a newer
	// version current.
	switch {
	case w.delete && head == nil:
		return refuse(errNotFound)
	case w.delete && !live:
		return nil, memoryResult{version: current}
	case w.delete && stale:
		return refuse(problem(fmt.Sprintf("%s changed after the base version %d: version %d is current, "+
			"and a delete would hide that change", w.name, base, current)))
	case head != nil && !live && stale && base != 0:
		return refuse(problem(fmt.Sprintf("%s was deleted after the base version %d, in version %d",
			w.name, base, current)))
	case live && hash == head.hash && !(w.byPerson() && head.twoWriters):
		// The text of the current version. A person's save of a file with
		// the mark of two writers adds a version, which clears the mark.
		return nil, memoryResult{version: current, hash: hash}
	case !w.delete && !live && files >= dispatcherapi.MaxMemoryFiles:
		return refuse(errFileLimit)
	case w.byPerson() && !w.delete && written >= dispatcherapi.MaxPersonMemoryVersions:
		return refuse(errPersonVersions)
	case !w.byPerson() && written >= dispatcherapi.MaxRunMemoryVersions:
		return refuse(errRunVersions)
	}

	// 4. The new version. A change from a stale base gets the mark of two
	// writers. A Run's change of a file with the mark keeps the mark, until
	// a person saves the file. A delete has no mark, because the file is
	// not current.
	next := memoryHead{version: current + 1, base: base, hash: hash,
		twoWriters: live && !w.delete && (stale || head.twoWriters && !w.byPerson())}
	return &next, memoryResult{version: next.version, hash: hash}
}

// checkMemoryName says what is wrong with a memory file's name ("" for
// nothing): it is one plain file name that ends in .md, of letters,
// digits, spaces and . _ -, and is not the index.
func checkMemoryName(name string) string {
	switch {
	case !strings.HasSuffix(name, ".md") || len(name) == len(".md"):
		return "the name " + quote(name) + " of a memory file must end in .md, such as testing.md"
	case len(name) > dispatcherapi.MaxMemoryName:
		return fmt.Sprintf("the name of a memory file must be at most %d bytes", dispatcherapi.MaxMemoryName)
	case strings.EqualFold(name, dispatcherapi.MemoryIndex):
		return dispatcherapi.MemoryIndex + " is the index, which the Dispatcher makes from the memory files"
	case strings.HasPrefix(name, ".") || strings.HasPrefix(name, " ") ||
		strings.ContainsFunc(name, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-", r)
		}):
		return "the name " + quote(name) + " of a memory file must be one plain file name, of letters, digits, " +
			"spaces and . _ -, that does not start with . or a space"
	}
	return ""
}

// describeMemory gives the title and the description of a memory file:
// the name and the description of its frontmatter, else the file name and
// the first line that is not empty.
func describeMemory(name, text string) (string, string) {
	fields, body := frontmatter(text)
	title, description := fields["name"], fields["description"]
	if title == "" {
		title = name
	}
	if description == "" {
		for line := range strings.Lines(body) {
			if line = strings.TrimSpace(line); line != "" {
				description = line
				break
			}
		}
	}
	return title, description
}

// frontmatter reads the "key: value" lines between the --- lines at the
// start of text, and gives the text after them. A text with no closed
// frontmatter has none.
func frontmatter(text string) (map[string]string, string) {
	fields := map[string]string{}
	first, rest, ok := strings.Cut(text, "\n")
	if !ok || strings.TrimSpace(first) != "---" {
		return fields, text
	}
	read := 0
	for line := range strings.Lines(rest) {
		read += len(line)
		if strings.TrimSpace(line) == "---" {
			return fields, rest[read:]
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		fields[strings.TrimSpace(key)] = value
	}
	return map[string]string{}, text
}

// memoryIndex makes MEMORY.md from the current files of one Project, in
// name order: one line for each file. Each line has at most
// memoryLineSize bytes, so the index stays in MaxMemoryIndex. The link is
// never cut. The title gets at most half of the bytes that the link
// leaves, and the description gets the rest.
func memoryIndex(files []dispatcherapi.MemoryFile) string {
	var b strings.Builder
	for _, f := range files {
		title, description := describeMemory(f.Name, f.Text)
		link := f.Name
		if strings.Contains(link, " ") {
			link = "<" + link + ">"
		}
		room := memoryLineSize - len("- []() — \n") - len(link)
		title = cutText(title, room/2)
		b.WriteString("- [" + title + "](" + link + ")")
		if description != "" {
			b.WriteString(" — " + cutText(description, room-len(title)))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// memoryLineSize is the most bytes of one line of the made MEMORY.md.
const memoryLineSize = dispatcherapi.MaxMemoryIndex / dispatcherapi.MaxMemoryFiles

// cutText gives the start of s in at most size bytes, at a rune boundary.
// A cut text ends in "…".
func cutText(s string, size int) string {
	if len(s) <= size {
		return s
	}
	size -= len("…")
	for size > 0 && !utf8.RuneStart(s[size]) {
		size--
	}
	return s[:max(size, 0)] + "…"
}

// memoryExecution refuses a memory call of an Execution that ended, or of
// a Run with no SolidTrace Project id: with no Project id, the read of
// the memory would give each Project of the Organization. It answers the
// request itself when it refuses.
func memoryExecution(w http.ResponseWriter, e storedExecution) bool {
	switch {
	case e.state == dispatcherapi.ExecutionEnded:
		writeProblem(w, http.StatusConflict, errEnded.Error())
	case e.projectID == "":
		writeProblem(w, http.StatusConflict, "the Run has no SolidTrace Project id")
	default:
		return true
	}
	return false
}

// downloadMemory is the wrapper's memory call: the current memory of the
// Execution's Project, and the made MEMORY.md.
func (d *Dispatcher) downloadMemory(w http.ResponseWriter, _ *http.Request, e storedExecution) {
	if !memoryExecution(w, e) {
		return
	}
	files, err := d.store.memoryFiles(e.organizationID, e.projectID, "")
	if err != nil {
		d.serverError(w, "read the Factory memory", err)
		return
	}
	writeJSON(w, http.StatusOK, dispatcherapi.MemoryDownload{Files: files, Index: memoryIndex(files)})
}

// saveMemory is the wrapper's save call: the files of the Factory memory
// that the agent changed or deleted, each from its base version. Each
// change gets its result.
func (d *Dispatcher) saveMemory(w http.ResponseWriter, r *http.Request, e storedExecution) {
	if !memoryExecution(w, e) {
		return
	}
	var save dispatcherapi.MemorySave
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, dispatcherapi.MaxMemorySave))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&save); err != nil {
		writeProblem(w, http.StatusBadRequest, "the body must be a JSON object with files, each with name, "+
			"base_version, and text or delete")
		return
	}
	if len(save.Files) > dispatcherapi.MaxMemoryChanges {
		writeProblem(w, http.StatusBadRequest, fmt.Sprintf("a save has at most %d changes",
			dispatcherapi.MaxMemoryChanges))
		return
	}
	writer := dispatcherapi.MemoryWriter{Kind: dispatcherapi.MemoryWriterRun, RunID: e.runID, ExecutionID: e.id}
	writes := make([]memoryWrite, len(save.Files))
	names := map[string]bool{}
	for i, change := range save.Files {
		if names[change.Name] {
			writeProblem(w, http.StatusBadRequest, "a save has at most one change of each file: "+
				quote(change.Name)+" has two")
			return
		}
		names[change.Name] = true
		writes[i] = memoryWrite{name: change.Name, text: change.Text, delete: change.Delete,
			base: change.BaseVersion, writer: writer}
	}
	results, files, err := d.store.saveMemory(e.organizationID, e.projectID, writes, d.now().UTC().Truncate(time.Microsecond))
	if errors.Is(err, errNoSettings) {
		writeProblem(w, http.StatusConflict, errNoSettings.Error())
		return
	}
	if err != nil {
		d.serverError(w, "save the Factory memory", err)
		return
	}
	answer := dispatcherapi.MemorySaved{Files: make([]dispatcherapi.MemorySaveResult, len(results)), ProjectFiles: files}
	for i, result := range results {
		f := &answer.Files[i]
		f.Name = writes[i].name
		switch {
		case errors.Is(result.refusal, errNotFound):
			f.Error = "the Factory memory has no file " + f.Name
		case result.refusal != nil:
			f.Error, f.TryAgain = result.refusal.Error(), errors.Is(result.refusal, errFileLimit)
		default:
			f.Version, f.Hash = result.version, result.hash
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// listMemory gives the current memory files of the Organization's
// Projects, or of the Project of the ?project= slug with its made
// MEMORY.md.
func (d *Dispatcher) listMemory(w http.ResponseWriter, r *http.Request, p person) {
	var projectID string
	slug := r.URL.Query().Get("project")
	if slug != "" {
		project, ok := d.projectBySlug(w, r, p, slug)
		if !ok {
			return
		}
		projectID = project.id
	}
	files, err := d.store.memoryFiles(p.organization.id, projectID, "")
	if err != nil {
		d.serverError(w, "list the Factory memory", err)
		return
	}
	list := dispatcherapi.MemoryList{Files: files}
	if slug != "" {
		list.Index = memoryIndex(files)
	}
	for i := range list.Files {
		list.Files[i].Text = ""
	}
	writeJSON(w, http.StatusOK, list)
}

// getMemory gives a memory file of the Project: its current version and
// its history. A deleted file still has its history.
func (d *Dispatcher) getMemory(w http.ResponseWriter, r *http.Request, p person) {
	project, ok := d.project(w, r, p)
	if ok {
		d.answerMemory(w, http.StatusOK, p, project, r.PathValue("name"))
	}
}

func (d *Dispatcher) createMemory(w http.ResponseWriter, r *http.Request, p person) {
	var save dispatcherapi.SaveMemory
	if !decode(w, r, &save, "the body must be a JSON object with name and text") {
		return
	}
	d.writeMemory(w, r, p, http.StatusCreated, memoryWrite{name: save.Name, text: save.Text, create: true})
}

func (d *Dispatcher) updateMemory(w http.ResponseWriter, r *http.Request, p person) {
	var save dispatcherapi.SaveMemory
	if !decode(w, r, &save, "the body must be a JSON object with text, and base_version if given") {
		return
	}
	if save.Name != "" && save.Name != r.PathValue("name") {
		writeProblem(w, http.StatusBadRequest, "a change cannot give a memory file a new name")
		return
	}
	d.writeMemory(w, r, p, http.StatusOK, memoryWrite{name: r.PathValue("name"), text: save.Text,
		opened: save.BaseVersion})
}

func (d *Dispatcher) deleteMemory(w http.ResponseWriter, r *http.Request, p person) {
	d.writeMemory(w, r, p, http.StatusOK, memoryWrite{name: r.PathValue("name"), delete: true})
}

// writeMemory applies a person's write to the request's {project}, and
// answers with the file.
func (d *Dispatcher) writeMemory(w http.ResponseWriter, r *http.Request, p person, status int, write memoryWrite) {
	project, ok := d.project(w, r, p)
	if !ok {
		return
	}
	write.writer = dispatcherapi.MemoryWriter{Kind: dispatcherapi.MemoryWriterPerson,
		Person: &dispatcherapi.Person{ID: p.id, Name: p.email}}
	results, _, err := d.store.saveMemory(p.organization.id, project.id, []memoryWrite{write},
		d.now().UTC().Truncate(time.Microsecond))
	if err == nil {
		err = results[0].refusal
	}
	var invalid invalidMemory
	var wrong problem
	var changed changedSinceOpened
	switch {
	case errors.Is(err, errNoSettings):
		writeProblem(w, http.StatusUnprocessableEntity, noSettings(project.slug))
	case errors.As(err, &invalid):
		writeProblem(w, http.StatusBadRequest, string(invalid))
	case errors.Is(err, errMemoryExists):
		writeProblem(w, http.StatusConflict, "the Factory memory of "+project.slug+" has a file "+write.name+
			": change it instead")
	case errors.As(err, &changed):
		writeProblem(w, http.StatusConflict, changed.Error())
	case errors.Is(err, errNotFound):
		writeProblem(w, http.StatusNotFound, noMemory(project.slug, write.name))
	case errors.As(err, &wrong):
		writeProblem(w, http.StatusUnprocessableEntity, string(wrong))
	case err != nil:
		d.serverError(w, "save the Factory memory", err)
	default:
		d.answerMemory(w, status, p, project, write.name)
	}
}

func (d *Dispatcher) answerMemory(w http.ResponseWriter, status int, p person, project solidTraceProject, name string) {
	history, older, err := d.store.memoryHistory(p.organization.id, project.id, name)
	var files []dispatcherapi.MemoryFile
	if err == nil {
		files, err = d.store.memoryFiles(p.organization.id, project.id, name)
	}
	if err != nil {
		d.serverError(w, "read the Factory memory", err)
		return
	}
	if len(history) == 0 {
		writeProblem(w, http.StatusNotFound, noMemory(project.slug, name))
		return
	}
	memory := dispatcherapi.Memory{History: history, OlderVersions: older}
	if len(files) == 1 {
		memory.Current = &files[0]
	}
	writeJSON(w, status, memory)
}

func noMemory(project, name string) string {
	return "the Factory memory of " + project + " has no file " + quote(name)
}
