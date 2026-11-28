package dispatcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Factory memory: one memory for each Project, which all its Runs
// read and write. Each memory file is a version history. The wrapper of
// an Execution downloads the current files before the harness starts and
// saves the files that the agent changed. A person reads, adds, changes
// and deletes them in Console. The Dispatcher makes MEMORY.md, the
// index, from the files at each read, so no two writers change one
// index.

// maxMemoryBody is the largest body of the wrapper's save call: each
// file at its limit with JSON escapes, and the deletes.
const maxMemoryBody = dispatcherapi.MaxMemoryFiles*(2*dispatcherapi.MaxMemoryFileSize) + maxBody

// memoryOp is the kind of a write.
type memoryOp int

const (
	// opChange is the wrapper's change from its base version.
	opChange memoryOp = iota
	// opCreate is a person's new file: the file has no current version.
	opCreate
	// opUpdate and opDelete are a person's change and delete of the
	// current version.
	opUpdate
	opDelete
)

// memoryWrite is one write of a memory file.
type memoryWrite struct {
	name string
	op   memoryOp
	// base is the version that the wrapper started from (opChange only:
	// a person starts from the current version).
	base   int
	text   string
	delete bool
	writer dispatcherapi.MemoryWriter
}

// memoryResult is the current version after a write, or the problem
// that refused it.
type memoryResult struct {
	version int
	hash    string
	problem error
}

// decideMemoryWrite applies the rules of a write to the file whose
// highest version is head (nil for none), with files current files in
// the Project. It gives the version to add (nil for none) and the result:
//
//   - A write never waits and is never lost. A write from a base that is
//     not the current version still becomes the current version, and the
//     file gets the mark of two writers (see twoWriters).
//   - A write with the same hash as the current version, from the current
//     version or from its base, adds nothing: a retry after a lost answer
//     gets the same version. A person's save of a file with the mark of
//     two writers always adds a version, which clears the mark.
//   - A delete of a deleted file adds nothing.
func decideMemoryWrite(head *memoryHead, w memoryWrite, files int) (*memoryHead, memoryResult) {
	refuse := func(err error) (*memoryHead, memoryResult) { return nil, memoryResult{problem: err} }
	live := head != nil && !head.deleted()
	base := w.base
	switch {
	case w.op == opCreate && live:
		return refuse(errMemoryExists)
	case (w.op == opUpdate || w.op == opDelete) && !live:
		return refuse(errNotFound)
	case w.op != opChange && head != nil:
		base = head.version
	case head == nil && base != 0, head != nil && base > head.version:
		return refuse(problem(fmt.Sprintf("the base version %d of %s is not a version of the file", base, w.name)))
	}
	hash := ""
	if !w.delete {
		hash = dispatcherapi.TextSHA256(w.text)
	}
	if w.delete && head == nil {
		return refuse(errNotFound)
	}
	if w.delete && head.deleted() {
		return nil, memoryResult{version: head.version}
	}
	if head != nil && head.hash == hash && (base == head.version || base == head.base) &&
		(w.op == opChange || !twoWriters(*head)) {
		return nil, memoryResult{version: head.version, hash: hash}
	}
	if !w.delete && !live && files >= dispatcherapi.MaxMemoryFiles {
		return refuse(problem(fmt.Sprintf("the Project has %d memory files, the most that it can have",
			dispatcherapi.MaxMemoryFiles)))
	}
	next := memoryHead{version: 1, base: base, hash: hash}
	if head != nil {
		next.version = head.version + 1
	}
	return &next, memoryResult{version: next.version, hash: hash}
}

// twoWriters is true when the writer of version h did not start from the
// version before it. A writer that did not have the file (base 0) after
// a delete started from the delete.
func twoWriters(h memoryHead) bool {
	return h.base < h.version-1 && !(h.base == 0 && h.afterDelete)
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

// checkMemoryText says what is wrong with the text of a memory file (""
// for nothing).
func checkMemoryText(name, text string) string {
	if len(text) > dispatcherapi.MaxMemoryFileSize {
		return fmt.Sprintf("the memory file %s has %d bytes, more than the limit of %d", name, len(text),
			dispatcherapi.MaxMemoryFileSize)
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
// name order: one line for each file.
func memoryIndex(files []dispatcherapi.MemoryFile) string {
	var b strings.Builder
	for _, f := range files {
		title, description := describeMemory(f.Name, f.Text)
		link := f.Name
		if strings.Contains(link, " ") {
			link = "<" + link + ">"
		}
		b.WriteString("- [" + title + "](" + link + ")")
		if description != "" {
			b.WriteString(" — " + description)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// downloadMemory is the wrapper's memory call: the current memory of the
// Execution's Project, and the made MEMORY.md.
func (d *Dispatcher) downloadMemory(w http.ResponseWriter, _ *http.Request, e storedExecution) {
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
	var save dispatcherapi.MemorySave
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMemoryBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&save); err != nil {
		writeProblem(w, http.StatusBadRequest, "the body must be a JSON object with files, each with name, "+
			"base_version, and text or delete")
		return
	}
	if len(save.Files) > 2*dispatcherapi.MaxMemoryFiles {
		writeProblem(w, http.StatusBadRequest, fmt.Sprintf("a save has at most %d changes",
			2*dispatcherapi.MaxMemoryFiles))
		return
	}
	writer := dispatcherapi.MemoryWriter{Kind: dispatcherapi.MemoryWriterRun, RunID: e.runID, ExecutionID: e.id}
	answer := dispatcherapi.MemorySaved{Files: make([]dispatcherapi.MemorySaveResult, len(save.Files))}
	var writes []memoryWrite
	var at []int
	for i, change := range save.Files {
		answer.Files[i].Name = change.Name
		why := checkMemoryName(change.Name)
		switch {
		case why != "":
		case change.Delete && change.Text != "":
			why = "a delete of " + change.Name + " has no text"
		case change.BaseVersion < 0:
			why = "the base version of " + change.Name + " must be 0 or more"
		default:
			why = checkMemoryText(change.Name, change.Text)
		}
		if why != "" {
			answer.Files[i].Error = why
			continue
		}
		writes = append(writes, memoryWrite{name: change.Name, op: opChange, base: change.BaseVersion,
			text: change.Text, delete: change.Delete, writer: writer})
		at = append(at, i)
	}
	results, err := d.store.saveMemory(e.organizationID, e.projectID, writes, d.now().UTC().Truncate(time.Microsecond))
	if errors.Is(err, errNoSettings) {
		writeProblem(w, http.StatusConflict, errNoSettings.Error())
		return
	}
	if err != nil {
		d.serverError(w, "save the Factory memory", err)
		return
	}
	for j, result := range results {
		f := &answer.Files[at[j]]
		switch {
		case errors.Is(result.problem, errNotFound):
			f.Error = "the Factory memory has no file " + f.Name
		case result.problem != nil:
			f.Error = result.problem.Error()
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
	d.writeMemory(w, r, p, http.StatusCreated, memoryWrite{name: save.Name, op: opCreate, text: save.Text})
}

func (d *Dispatcher) updateMemory(w http.ResponseWriter, r *http.Request, p person) {
	var save dispatcherapi.SaveMemory
	if !decode(w, r, &save, "the body must be a JSON object with text") {
		return
	}
	if save.Name != "" && save.Name != r.PathValue("name") {
		writeProblem(w, http.StatusBadRequest, "a change cannot give a memory file a new name")
		return
	}
	d.writeMemory(w, r, p, http.StatusOK, memoryWrite{name: r.PathValue("name"), op: opUpdate, text: save.Text})
}

func (d *Dispatcher) deleteMemory(w http.ResponseWriter, r *http.Request, p person) {
	d.writeMemory(w, r, p, http.StatusOK, memoryWrite{name: r.PathValue("name"), op: opDelete, delete: true})
}

// writeMemory applies a person's write to the request's {project}, and
// answers with the file.
func (d *Dispatcher) writeMemory(w http.ResponseWriter, r *http.Request, p person, status int, write memoryWrite) {
	why := checkMemoryName(write.name)
	if why == "" {
		why = checkMemoryText(write.name, write.text)
	}
	if why != "" {
		writeProblem(w, http.StatusBadRequest, why)
		return
	}
	project, ok := d.project(w, r, p)
	if !ok {
		return
	}
	write.writer = dispatcherapi.MemoryWriter{Kind: dispatcherapi.MemoryWriterPerson,
		Person: &dispatcherapi.Person{ID: p.id, Name: p.name}}
	results, err := d.store.saveMemory(p.organization.id, project.id, []memoryWrite{write},
		d.now().UTC().Truncate(time.Microsecond))
	if err == nil {
		err = results[0].problem
	}
	var wrong problem
	switch {
	case errors.Is(err, errNoSettings):
		writeProblem(w, http.StatusUnprocessableEntity, noSettings(project.slug))
	case errors.Is(err, errMemoryExists):
		writeProblem(w, http.StatusConflict, "the Factory memory of "+project.slug+" has a file "+write.name+
			": change it instead")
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
	history, err := d.store.memoryHistory(p.organization.id, project.id, name)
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
	memory := dispatcherapi.Memory{History: history}
	if len(files) == 1 {
		memory.Current = &files[0]
	}
	writeJSON(w, status, memory)
}

func noMemory(project, name string) string {
	return "the Factory memory of " + project + " has no file " + quote(name)
}
