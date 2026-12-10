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

const memoryTries = 3

const (
	passMemoryWait = 10 * time.Second
	endMemoryWait  = time.Minute
)

const noMemoryIndex = "The Factory memory did not load in this Execution. The Factory memory can have files " +
	"that are not in this folder.\n"

const maxMemoryAnswer = dispatcherapi.JSONEscapeMost*
	(dispatcherapi.MaxMemoryFiles*dispatcherapi.MaxMemoryFileSize+dispatcherapi.MaxMemoryIndex) + 1<<20

const maxMemoryNotes = 20

const deleteHash = "delete"

var errMemoryEnded = errors.New("the Dispatcher refuses the memory calls of this Execution")

var fileLimit = fmt.Sprintf("the Project has %d memory files, the most that it can have",
	dispatcherapi.MaxMemoryFiles)

type memoryFileState struct {
	version    int
	hash       string
	refused    string
	unanswered string
	note       string
}

func (s *memoryFileState) added() bool { return s.version == 0 || s.hash == deleteHash }

type memorySync struct {
	client  *client
	runUser runUser
	dir     string
	log     io.Writer

	mu           sync.Mutex
	root         *os.Root
	files        map[string]*memoryFileState
	projectFiles int
	restoreNotes []string
	saveNote     string
	ended        bool
}

func newMemorySync(cfg config, c *client, r runUser, log io.Writer) *memorySync {
	return &memorySync{client: c, runUser: r, dir: cfg.memoryDir(), log: log}
}

func (m *memorySync) restore(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.root != nil {
		m.root.Close()
		m.root = nil
	}
	m.files, m.restoreNotes, m.saveNote, m.ended = map[string]*memoryFileState{}, nil, "", false
	m.projectFiles = 0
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

func (m *memorySync) maskedAsTheDispatcherStoresIt(text string) string {
	return string(m.client.mask.bytes([]byte(text)))
}

func (m *memorySync) writeIndex(text string) {
	if err := m.write(dispatcherapi.MemoryIndex, text); err != nil {
		m.noteRestore(dispatcherapi.MemoryIndex + ": not restored: " + err.Error())
	}
}

func (m *memorySync) noteRestore(text string) {
	fmt.Fprintln(m.log, "wrapper: memory:", text)
	m.restoreNotes = append(m.restoreNotes, text)
}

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

func plainName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

type memoryChange struct {
	dispatcherapi.MemoryChange
	hash string
}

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

func (m *memorySync) noteNoTime(batches [][]memoryChange) {
	for _, batch := range batches {
		for _, c := range batch {
			m.setNote(&m.files[c.Name].note, c.Name+": not saved: the time for the save of the Factory memory ended")
		}
	}
}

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
		return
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
		if strings.EqualFold(name, dispatcherapi.MemoryIndex) || strings.HasPrefix(name, ".") {
			continue
		}
		s := m.file(name)
		text, err := m.read(entry)
		if err != nil {
			m.setNote(&s.note, name+": not saved: "+err.Error())
			continue
		}
		text = m.maskedAsTheDispatcherStoresIt(text)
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

func memoryBatches(changes []memoryChange) [][]memoryChange {
	const frame = len(`{"files":[]}`)
	var batches [][]memoryChange
	var batch []memoryChange
	size := frame
	for _, c := range changes {
		b, _ := json.Marshal(c.MemoryChange)
		next := len(b)
		if len(batch) > 0 {
			next++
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
		return err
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

func (m *memorySync) setNote(note *string, text string) {
	if text != "" && *note != text {
		fmt.Fprintln(m.log, "wrapper: memory:", text)
	}
	*note = text
}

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

func (c *client) memory(ctx context.Context, tries int) (dispatcherapi.MemoryDownload, error) {
	var download dispatcherapi.MemoryDownload
	a, err := c.memoryCall(ctx, "memory", struct{}{}, tries)
	if err == nil {
		err = json.Unmarshal(a.body, &download)
	}
	return download, err
}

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
