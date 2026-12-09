package wrapper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/solidtrace/cli/dispatcherapi"
)

// The Factory memory: one memory for each Project, which all its Runs
// read and write. Claude Code keeps its auto memory in the folder that
// autoMemoryDirectory in the harness's settings names (memoryDir). Before
// the harness starts, the wrapper fills the folder from the Dispatcher
// (restore). At each upload pass and before the end call, it sends each
// file that changed and each file that is gone (save). The Dispatcher
// makes MEMORY.md, the index, so the wrapper never sends it.
//
// A file that the wrapper does not save, and a download that fails, do
// not stop the Execution: the end call lists them (ExecutionEnd.Memory),
// and the Run's execution_ended event shows them.

// memoryTries is how many times the wrapper sends a memory call of the
// restore, of the end and of the preemption when the Dispatcher cannot be
// reached or answers 5xx. A save is idempotent, so a retry makes no
// second version.
const memoryTries = 3

// During the Execution, the save of an upload pass has one try and
// passMemoryWait: a Dispatcher that does not answer then stops the
// uploads of the transcript for at most passMemoryWait, and what the save
// does not send goes at the next pass. A save usually takes much less
// than a second. The save of the end has endMemoryWait, after the last
// upload: time for a slow answer and a second try after a call that
// timed out (30 s).
const (
	passMemoryWait = 10 * time.Second
	endMemoryWait  = time.Minute
)

// noMemoryIndex is MEMORY.md when the download of the Factory memory
// failed: the agent then knows that the empty folder is not an empty
// memory.
const noMemoryIndex = "The Factory memory did not load in this Execution. The Factory memory can have files " +
	"that are not in this folder.\n"

// maxMemoryAnswer is the largest answer of a memory call: the download
// of each file at its limit and of the made MEMORY.md at its limit, as
// JSON writes them at the most (dispatcherapi.JSONEscapeMost bytes for
// each byte of text), and 1 MB for the names, the hashes and the
// versions.
const maxMemoryAnswer = dispatcherapi.JSONEscapeMost*
	(dispatcherapi.MaxMemoryFiles*dispatcherapi.MaxMemoryFileSize+dispatcherapi.MaxMemoryIndex) + 1<<20

// maxMemoryNotes is the most problems that the end call lists.
const maxMemoryNotes = 20

// deleteHash is the hash of a delete in memoryFileState: no hash of a
// text is this.
const deleteHash = "delete"

// errMemoryEnded is the Dispatcher's 409: the Execution ended, or its Run
// has no Factory memory. No later call can work.
var errMemoryEnded = errors.New("the Dispatcher refuses the memory calls of this Execution")

// fileLimit is the problem of an add when the Project has the most
// files: the Dispatcher's refusal, which the wrapper also gives to an add
// that it does not send.
var fileLimit = fmt.Sprintf("the Project has %d memory files, the most that it can have",
	dispatcherapi.MaxMemoryFiles)

// memoryFileState is what the wrapper knows of one memory file.
type memoryFileState struct {
	// version and hash are the Dispatcher's current version of the file,
	// as this Execution knows it: the version that it restored or saved
	// last, and the hash of its text ("delete" after a delete). Version 0
	// is no version. An add after a delete goes from the version of the
	// delete, so the Dispatcher does not take it as a repeat of an add
	// before the delete.
	version int
	hash    string
	// refused is the hash of the change ("delete" for a delete) whose
	// save the wrapper or the Dispatcher refused ("" for none): the file
	// goes again only when it changes.
	refused string
	// unanswered is the hash of the change of a save call that got no
	// answer ("" for none). The Dispatcher can have stored it.
	unanswered string
	// note is the problem of the file ("" for none).
	note string
}

// added tells if a change of the file adds a file to the Project: the
// Dispatcher has no current version of it.
func (s *memoryFileState) added() bool { return s.version == 0 || s.hash == deleteHash }

// memorySync syncs the memory folder with the Dispatcher.
type memorySync struct {
	client  *client
	runUser runUser
	dir     string
	log     io.Writer

	// mu holds one restore or save at a time.
	mu sync.Mutex
	// root is the memory folder, open from before the run user's first
	// process (nil before the restore): a link that the agent puts in
	// the folder does not move a read or a write out of it.
	root *os.Root
	// files are the files of the folder and of the Dispatcher, by name.
	files map[string]*memoryFileState
	// projectFiles is the number of current files of the Project, as the
	// last download or save answer tells. Another writer can change the
	// number. A save sends at most the adds that the Project has room
	// for, and at least one add as a probe, so a hostile agent that writes
	// many files does not send them at each save, and room that another
	// writer makes is found.
	projectFiles int
	// restoreNotes are the problems of the restore, and saveNote the
	// problem of the last save ("" for none).
	restoreNotes []string
	saveNote     string
	// ended is true after a 409.
	ended bool
}

func newMemorySync(cfg config, c *client, r runUser, log io.Writer) *memorySync {
	return &memorySync{client: c, runUser: r, dir: cfg.memoryDir(), log: log}
}

// restore makes the memory folder again for the run user, opens it, and
// writes the Project's current memory and MEMORY.md into it. It runs
// when no process of the run user runs: before the first one, or after
// the end of the Execution that a take-over follows. So the agent cannot
// change the folder while root writes in it. Only an error of the folder
// stops the Execution: with no download the folder has only a MEMORY.md
// that says so (noMemoryIndex).
func (m *memorySync) restore(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root != nil {
		m.root.Close()
		m.root = nil
	}
	m.files, m.restoreNotes, m.saveNote, m.ended = map[string]*memoryFileState{}, nil, "", false
	m.projectFiles = 0
	// What an earlier Execution left, or a link that the agent put in
	// place of the folder, goes.
	if err := removeAll(m.dir); err != nil {
		return fmt.Errorf("delete the memory folder of the Execution before: %w", err)
	}
	if err := m.runUser.mkdirAll(m.dir); err != nil {
		return fmt.Errorf("make the memory folder: %w", err)
	}
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return fmt.Errorf("open the memory folder: %w", err)
	}
	m.root = root
	download, err := m.client.memory(ctx, memoryTries)
	if err != nil {
		m.noteRestore("the download of the Factory memory failed, so the harness started with no memory: " +
			err.Error())
		m.ended = errors.Is(err, errMemoryEnded)
		if !m.ended {
			m.writeIndex(noMemoryIndex)
		}
		return nil
	}
	m.projectFiles = len(download.Files)
	for _, f := range download.Files {
		if err := m.write(f.Name, f.Text); err != nil {
			m.noteRestore(f.Name + ": not restored: " + err.Error())
			continue
		}
		s := m.file(f.Name)
		s.version, s.hash = f.Version, f.Hash
	}
	if download.Index != "" {
		m.writeIndex(download.Index)
	}
	return nil
}

// writeIndex writes MEMORY.md, which the wrapper never sends.
func (m *memorySync) writeIndex(text string) {
	if err := m.write(dispatcherapi.MemoryIndex, text); err != nil {
		m.noteRestore(dispatcherapi.MemoryIndex + ": not restored: " + err.Error())
	}
}

// noteRestore adds a problem of the restore, and logs it.
func (m *memorySync) noteRestore(text string) {
	fmt.Fprintln(m.log, "wrapper: memory:", text)
	m.restoreNotes = append(m.restoreNotes, text)
}

// file is the state of the file name, which it adds when there is none.
func (m *memorySync) file(name string) *memoryFileState {
	s, ok := m.files[name]
	if !ok {
		s = &memoryFileState{}
		m.files[name] = s
	}
	return s
}

// write writes a file of the memory folder for the run user: a new
// temporary file, then a rename over the name. The temporary name is
// short, so that a name at the file system's limit of 255 bytes works.
func (m *memorySync) write(name, text string) error {
	if !plainName(name) {
		return fmt.Errorf("%q is not a plain file name", name)
	}
	temp := ".tmp-" + newUUID()
	f, err := m.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && m.runUser.changes() {
		err = m.root.Lchown(temp, m.runUser.uid, m.runUser.gid)
	}
	if err == nil {
		err = m.root.Rename(temp, name)
	}
	if err != nil {
		_ = m.root.Remove(temp)
	}
	return err
}

// plainName tells if name is one file name of the folder.
func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// memoryChange is a change to send, with the hash of its text. The text
// has the values of the Run secrets masked, as the Dispatcher stores it.
type memoryChange struct {
	dispatcherapi.MemoryChange
	hash string
}

// save sends each memory file that changed since the restore or the last
// save, and a delete of each file that is gone, with tries for each call.
// It never sends MEMORY.md. Each change that it does not send before ctx
// ends gets a note. Before the restore, after a 409, and with no memory
// sync (nil), it does nothing.
func (m *memorySync) save(ctx context.Context, tries int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root == nil || m.ended {
		return
	}
	m.learnUnanswered(ctx, tries)
	changes, err := m.changes()
	if err != nil {
		m.setNote(&m.saveNote, "read the memory folder: "+err.Error())
		return
	}
	batches := memoryBatches(changes)
	for i, batch := range batches {
		if ctx.Err() != nil {
			m.noteNoTime(batches[i:])
			return
		}
		if err := m.send(ctx, batch, tries); err != nil {
			m.setNote(&m.saveNote, "a save of the Factory memory failed: "+err.Error())
			m.ended = errors.Is(err, errMemoryEnded)
			if ctx.Err() != nil {
				m.noteNoTime(batches[i:])
			}
			return
		}
	}
	m.setNote(&m.saveNote, "")
}

// noteNoTime gives each change of the batches the note that the save had
// no time for it.
func (m *memorySync) noteNoTime(batches [][]memoryChange) {
	for _, batch := range batches {
		for _, c := range batch {
			m.setNote(&m.files[c.Name].note, c.Name+": not saved: the time for the save of the Factory memory ended")
		}
	}
}

// learnUnanswered finds the result of each change of a save call that got
// no answer: it downloads the memory again, and takes the current version
// of each file whose hash is the hash that the wrapper sent. Else the next
// change of the file goes from an old base: the Dispatcher marks it as a
// change of two writers, and refuses a delete.
func (m *memorySync) learnUnanswered(ctx context.Context, tries int) {
	unanswered := false
	for _, s := range m.files {
		unanswered = unanswered || s.unanswered != ""
	}
	if !unanswered {
		return
	}
	download, err := m.client.memory(ctx, tries)
	if err != nil {
		return // The next save tries again.
	}
	m.projectFiles = len(download.Files)
	current := map[string]dispatcherapi.MemoryFile{}
	for _, f := range download.Files {
		current[f.Name] = f
	}
	for name, s := range m.files {
		if s.unanswered == "" {
			continue
		}
		f, ok := current[name]
		switch {
		case ok && f.Hash == s.unanswered:
			s.version, s.hash = f.Version, f.Hash
		case !ok && s.unanswered == deleteHash:
			s.version, s.hash = 0, ""
		}
		s.unanswered = ""
	}
}

// changes reads the folder, and gives the changes to send: the deletes
// first, so that a delete makes room for an add at the limit of files,
// then by name. The adds are at most the room of the Project
// (projectFiles) and of the deletes, and at least one: an add above them
// gets the note of the limit, and goes at a save that has room for it. A
// file that the wrapper cannot send gets a note, and a file that leaves
// the folder loses its note.
func (m *memorySync) changes() ([]memoryChange, error) {
	entries, err := fs.ReadDir(m.root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var changes []memoryChange
	present := map[string]bool{}
	for _, entry := range entries {
		present[entry.Name()] = true
	}
	for name, s := range m.files {
		switch {
		case present[name] || s.refused == deleteHash:
		case s.added():
			m.setNote(&s.note, "")
		default:
			changes = append(changes, memoryChange{dispatcherapi.MemoryChange{Name: name, BaseVersion: s.version,
				Delete: true}, deleteHash})
		}
	}
	room := max(dispatcherapi.MaxMemoryFiles-m.projectFiles+len(changes), 1)
	for _, entry := range entries {
		name := entry.Name()
		// The index that the Dispatcher makes, and a hidden file, such as
		// a temporary file of a write, are not memory files.
		if strings.EqualFold(name, dispatcherapi.MemoryIndex) || strings.HasPrefix(name, ".") {
			continue
		}
		s := m.file(name)
		text, err := m.read(entry)
		if err != nil {
			m.setNote(&s.note, name+": not saved: "+err.Error())
			continue
		}
		// The Dispatcher stores the text with the values of the Run
		// secrets masked (client.send). Each hash is of that text, so that
		// it compares with the Dispatcher's hash.
		text = string(m.client.mask.bytes([]byte(text)))
		hash := dispatcherapi.TextSHA256(text)
		switch {
		case hash == s.hash:
			m.setNote(&s.note, "")
		case hash == s.refused:
		case s.added() && room <= 0:
			m.setNote(&s.note, name+": not saved: "+fileLimit)
		default:
			if s.added() {
				room--
			}
			changes = append(changes, memoryChange{dispatcherapi.MemoryChange{Name: name, BaseVersion: s.version,
				Text: text}, hash})
		}
	}
	slices.SortFunc(changes, func(a, b memoryChange) int {
		switch {
		case a.Delete && !b.Delete:
			return -1
		case b.Delete && !a.Delete:
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return changes, nil
}

// read reads a memory file of the folder. It reads only a regular file
// with one link, of at most MaxMemoryFileSize bytes of UTF-8 text.
func (m *memorySync) read(entry fs.DirEntry) (string, error) {
	switch {
	case !strings.HasSuffix(entry.Name(), ".md"):
		return "", errors.New("a memory file is a .md file")
	case !entry.Type().IsRegular():
		return "", errors.New("a memory file is a regular file, not a link or a folder")
	}
	f, err := m.root.OpenFile(entry.Name(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	st, _ := info.Sys().(*syscall.Stat_t)
	switch {
	case !info.Mode().IsRegular() || st == nil || st.Nlink != 1:
		return "", errors.New("a memory file is a regular file with one link")
	case info.Size() > dispatcherapi.MaxMemoryFileSize:
		return "", fmt.Errorf("it has %d bytes, more than the limit of %d", info.Size(), dispatcherapi.MaxMemoryFileSize)
	}
	b, err := io.ReadAll(io.LimitReader(f, dispatcherapi.MaxMemoryFileSize+1))
	switch {
	case err != nil:
		return "", err
	case len(b) > dispatcherapi.MaxMemoryFileSize:
		return "", fmt.Errorf("it has more than the limit of %d bytes", dispatcherapi.MaxMemoryFileSize)
	case !utf8.Valid(b):
		return "", errors.New("it is not UTF-8 text")
	}
	return string(b), nil
}

// memoryBatches splits the changes into save calls: each body, as JSON
// encodes it, stays in MaxMemorySave, with at most MaxMemoryChanges
// changes. JSON can write a byte of text as up to JSONEscapeMost bytes,
// so the size is the encoded size, not the size of the text.
func memoryBatches(changes []memoryChange) [][]memoryChange {
	const frame = len(`{"files":[]}`)
	var batches [][]memoryChange
	var batch []memoryChange
	size := frame
	for _, c := range changes {
		b, _ := json.Marshal(c.MemoryChange)
		next := len(b)
		if len(batch) > 0 {
			next++ // the comma
		}
		if len(batch) > 0 && (size+next > dispatcherapi.MaxMemorySave || len(batch) == dispatcherapi.MaxMemoryChanges) {
			batches = append(batches, batch)
			batch, size, next = nil, frame, len(b)
		}
		batch = append(batch, c)
		size += next
	}
	if len(batch) > 0 {
		batches = append(batches, batch)
	}
	return batches
}

// send is one save call, and records its results. A change that the
// Dispatcher refuses goes again only when it changes, except a change
// that the Dispatcher can take later (TryAgain), which goes at a save
// that has room for it. The answer gives the number of the Project's
// files.
func (m *memorySync) send(ctx context.Context, batch []memoryChange, tries int) error {
	save := dispatcherapi.MemorySave{Files: make([]dispatcherapi.MemoryChange, len(batch))}
	for i, c := range batch {
		save.Files[i] = c.MemoryChange
	}
	for _, c := range batch {
		m.files[c.Name].unanswered = c.hash
	}
	saved, err := m.client.saveMemory(ctx, save, tries)
	if errors.Is(err, errMemoryEnded) {
		return err
	}
	if err == nil && len(saved.Files) != len(batch) {
		err = fmt.Errorf("the Dispatcher gave %d results for %d changes", len(saved.Files), len(batch))
	}
	if err != nil {
		return err // The next save learns the results (learnUnanswered).
	}
	for i, r := range saved.Files {
		c, s := batch[i], m.files[batch[i].Name]
		s.unanswered = ""
		switch {
		case r.Error != "":
			if !r.TryAgain {
				s.refused = c.hash
			}
			m.setNote(&s.note, c.Name+": not saved: "+r.Error)
		case c.Delete:
			s.version, s.hash, s.refused = r.Version, deleteHash, ""
			m.setNote(&s.note, "")
		default:
			s.version, s.hash, s.refused = r.Version, c.hash, ""
			m.setNote(&s.note, "")
		}
	}
	m.projectFiles = saved.ProjectFiles
	return nil
}

// setNote sets a problem ("" for none), and logs it when it is new.
func (m *memorySync) setNote(note *string, text string) {
	if text != "" && *note != text {
		fmt.Fprintln(m.log, "wrapper: memory:", text)
	}
	*note = text
}

// problems are the notes for the end call, in order, at most
// maxMemoryNotes.
func (m *memorySync) problems() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := slices.Clone(m.restoreNotes)
	if m.saveNote != "" {
		list = append(list, m.saveNote)
	}
	for _, s := range m.files {
		if s.note != "" {
			list = append(list, s.note)
		}
	}
	slices.Sort(list)
	if len(list) > maxMemoryNotes {
		more := len(list) - maxMemoryNotes + 1
		list = append(list[:maxMemoryNotes-1], fmt.Sprintf("%d more memory files were not saved", more))
	}
	return list
}

func (m *memorySync) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root != nil {
		m.root.Close()
		m.root = nil
	}
}

// memory is the download call: the Project's current memory.
func (c *client) memory(ctx context.Context, tries int) (dispatcherapi.MemoryDownload, error) {
	var download dispatcherapi.MemoryDownload
	a, err := c.memoryCall(ctx, "memory", struct{}{}, tries)
	if err == nil {
		err = json.Unmarshal(a.body, &download)
	}
	return download, err
}

// saveMemory is one save call.
func (c *client) saveMemory(ctx context.Context, save dispatcherapi.MemorySave, tries int) (dispatcherapi.MemorySaved, error) {
	var saved dispatcherapi.MemorySaved
	a, err := c.memoryCall(ctx, "memory/save", save, tries)
	if err == nil {
		err = json.Unmarshal(a.body, &saved)
	}
	return saved, err
}

func (c *client) memoryCall(ctx context.Context, verb string, body any, tries int) (answer, error) {
	a, err := c.callAgainWithin(ctx, verb, body, tries, maxMemoryAnswer)
	if a.status == http.StatusConflict {
		return a, fmt.Errorf("%w: %s", errMemoryEnded, a.message)
	}
	return a, err
}
