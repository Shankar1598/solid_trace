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

// memoryTries is how many times the wrapper sends a memory call when the
// Dispatcher cannot be reached or answers 5xx. A save is idempotent, so a
// retry makes no second version.
const memoryTries = 3

// maxMemoryAnswer is the largest answer of a memory call: each file at
// its limit and its line of MEMORY.md, which JSON can make 6 times larger
// (a < is \u003c), and the rest of the answer.
const maxMemoryAnswer = 2*6*dispatcherapi.MaxMemoryFiles*dispatcherapi.MaxMemoryFileSize + 1<<20

// maxMemoryNotes is the most problems that the end call lists.
const maxMemoryNotes = 20

// The keys of the notes that are not of one file.
const (
	noteDownload = "\x00download"
	noteSave     = "\x00save"
)

// errMemoryEnded is the Dispatcher's 409: the Execution ended, or its Run
// has no Factory memory. No later call can work.
var errMemoryEnded = errors.New("the Dispatcher refuses the memory calls of this Execution")

// memoryVersion is what the Dispatcher has of one memory file, as this
// Execution knows it: the version that it restored or saved last, and
// the hash of its text.
type memoryVersion struct {
	version int
	hash    string
}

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
	// known is each file of the Dispatcher by name.
	known map[string]memoryVersion
	// refused is the hash of each file whose save the wrapper or the
	// Dispatcher refused ("" for a delete): it goes again only when it
	// changes.
	refused map[string]string
	// notes are the problems, by file name or note key.
	notes map[string]string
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
// stops the Execution: with no download the folder stays empty.
func (m *memorySync) restore(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root != nil {
		m.root.Close()
		m.root = nil
	}
	m.known, m.refused, m.notes, m.ended = map[string]memoryVersion{}, map[string]string{}, map[string]string{}, false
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
	download, err := m.client.memory(ctx)
	if err != nil {
		m.note(noteDownload, "the download of the Factory memory failed, so the harness started with no memory: "+
			err.Error())
		m.ended = errors.Is(err, errMemoryEnded)
		return nil
	}
	for _, f := range download.Files {
		if err := m.write(f.Name, f.Text); err != nil {
			m.note(f.Name, "not restored: "+err.Error())
			continue
		}
		m.known[f.Name] = memoryVersion{version: f.Version, hash: f.Hash}
	}
	if download.Index != "" {
		if err := m.write(dispatcherapi.MemoryIndex, download.Index); err != nil {
			m.note(dispatcherapi.MemoryIndex, "not restored: "+err.Error())
		}
	}
	return nil
}

// write writes a file of the memory folder for the run user: a new
// temporary file, then a rename over the name.
func (m *memorySync) write(name, text string) error {
	if !plainName(name) {
		return fmt.Errorf("%q is not a plain file name", name)
	}
	temp := "." + name + "." + newUUID() + ".tmp"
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

// memoryChange is a change to send, with the hash of its text.
type memoryChange struct {
	dispatcherapi.MemoryChange
	hash string
}

// save sends each memory file that changed since the restore or the last
// save, and a delete of each file that is gone. It never sends MEMORY.md.
// Before the restore, and after a 409, it does nothing.
func (m *memorySync) save(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root == nil || m.ended {
		return
	}
	changes := m.changes()
	for _, batch := range memoryBatches(changes) {
		if ctx.Err() != nil {
			return
		}
		if err := m.send(ctx, batch); err != nil {
			m.note(noteSave, "a save of the Factory memory failed: "+err.Error())
			m.ended = errors.Is(err, errMemoryEnded)
			return
		}
	}
	delete(m.notes, noteSave)
}

// changes reads the folder, and gives the changes to send. A file that
// the wrapper cannot send gets a note.
func (m *memorySync) changes() []memoryChange {
	entries, err := fs.ReadDir(m.root.FS(), ".")
	if err != nil {
		m.note(noteSave, "read the memory folder: "+err.Error())
		return nil
	}
	var changes []memoryChange
	present := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		present[name] = true
		// The index that the Dispatcher makes, and a hidden file, such as
		// a temporary file of a write, are not memory files.
		if strings.EqualFold(name, dispatcherapi.MemoryIndex) || strings.HasPrefix(name, ".") {
			continue
		}
		text, err := m.read(entry)
		if err != nil {
			m.note(name, "not saved: "+err.Error())
			continue
		}
		hash := dispatcherapi.TextSHA256(text)
		if known, ok := m.known[name]; ok && known.hash == hash {
			delete(m.notes, name)
			continue
		}
		if refused, ok := m.refused[name]; ok && refused == hash {
			continue
		}
		changes = append(changes, memoryChange{dispatcherapi.MemoryChange{Name: name,
			BaseVersion: m.known[name].version, Text: text}, hash})
	}
	for name, known := range m.known {
		if present[name] {
			continue
		}
		if refused, ok := m.refused[name]; ok && refused == "" {
			continue
		}
		changes = append(changes, memoryChange{dispatcherapi.MemoryChange{Name: name, BaseVersion: known.version,
			Delete: true}, ""})
	}
	slices.SortFunc(changes, func(a, b memoryChange) int { return strings.Compare(a.Name, b.Name) })
	return changes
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
// changes. JSON writes < > & as 6 bytes each, so the size is the encoded
// size, not the size of the text.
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

// send is one save call, and records its results.
func (m *memorySync) send(ctx context.Context, batch []memoryChange) error {
	save := dispatcherapi.MemorySave{Files: make([]dispatcherapi.MemoryChange, len(batch))}
	for i, c := range batch {
		save.Files[i] = c.MemoryChange
	}
	saved, err := m.client.saveMemory(ctx, save)
	if err != nil {
		return err
	}
	if len(saved.Files) != len(batch) {
		return fmt.Errorf("the Dispatcher gave %d results for %d changes", len(saved.Files), len(batch))
	}
	for i, r := range saved.Files {
		c := batch[i]
		switch {
		case r.Error != "":
			m.refused[c.Name] = c.hash
			m.note(c.Name, "not saved: "+r.Error)
		case c.Delete:
			delete(m.known, c.Name)
			delete(m.refused, c.Name)
			delete(m.notes, c.Name)
		default:
			m.known[c.Name] = memoryVersion{version: r.Version, hash: c.hash}
			delete(m.refused, c.Name)
			delete(m.notes, c.Name)
		}
	}
	return nil
}

// note records a problem, and logs it when it is new.
func (m *memorySync) note(key, text string) {
	if !strings.HasPrefix(key, "\x00") {
		text = key + ": " + text
	}
	if m.notes[key] != text {
		fmt.Fprintln(m.log, "wrapper: memory:", text)
	}
	m.notes[key] = text
}

// problems are the notes for the end call, in order, at most
// maxMemoryNotes.
func (m *memorySync) problems() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var list []string
	for _, text := range m.notes {
		list = append(list, text)
	}
	slices.Sort(list)
	if len(list) > maxMemoryNotes {
		more := len(list) - maxMemoryNotes + 1
		list = append(list[:maxMemoryNotes-1], fmt.Sprintf("%d more memory files were not saved", more))
	}
	return list
}

// close closes the memory folder.
func (m *memorySync) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root != nil {
		m.root.Close()
		m.root = nil
	}
}

// memory is the download call: the Project's current memory.
func (c *client) memory(ctx context.Context) (dispatcherapi.MemoryDownload, error) {
	var download dispatcherapi.MemoryDownload
	a, err := c.memoryCall(ctx, "memory", struct{}{})
	if err == nil {
		err = json.Unmarshal(a.body, &download)
	}
	return download, err
}

// saveMemory is one save call.
func (c *client) saveMemory(ctx context.Context, save dispatcherapi.MemorySave) (dispatcherapi.MemorySaved, error) {
	var saved dispatcherapi.MemorySaved
	a, err := c.memoryCall(ctx, "memory/save", save)
	if err == nil {
		err = json.Unmarshal(a.body, &saved)
	}
	return saved, err
}

func (c *client) memoryCall(ctx context.Context, verb string, body any) (answer, error) {
	a, err := c.callAgainWithin(ctx, verb, body, memoryTries, maxMemoryAnswer)
	if a.status == http.StatusConflict {
		return a, fmt.Errorf("%w: %s", errMemoryEnded, a.message)
	}
	return a, err
}
