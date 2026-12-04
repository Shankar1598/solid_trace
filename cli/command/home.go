package command

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/solidtrace/cli/agenttask"
	"github.com/solidtrace/cli/capture"
	"github.com/solidtrace/cli/internal/axi"
)

const homeDescription = "SolidTrace agent CLI. Captures Agent sessions and steers factory Runs."

// gitWait is the longest time that the home view waits for git.
const gitWait = 5 * time.Second

// home is the state of this machine that bare `solidtrace` shows, and that
// the SessionStart hook gives the agent. It comes from local files and git
// only, with no request, so that the hook stays fast.
type home struct {
	// bin is the path of this solidtrace, with the home folder as ~.
	bin string
	// signedIn is nil when this machine has no sign-in.
	signedIn *signedIn
	// repository is nil when the folder is not in a git repository with a
	// remote.
	repository *repository
	uploads    uploadCounts
	// session is the Agent session ("" outside one), and tasks are its
	// Agent tasks.
	session string
	tasks   []agenttask.Task
	// dispatcher is the kept Dispatcher URL ("" when there is none).
	dispatcher string
}

type signedIn struct {
	instance, organization string
}

// repository is the git repository of the folder, as the captured
// repositories list kept on this machine names it. listKept is false when
// the machine keeps no list for its sign-in, so captured is not known.
type repository struct {
	name                         string
	listKept, captured, taskList bool
}

// uploadCounts are the Agent sessions on this machine by the state of
// their last capture, as `capture status` counts them.
type uploadCounts struct {
	uploaded, failed, notCaptured, unchecked int
	err                                      error
}

// readHome reads the home view of the folder dir and of the Agent session
// sessionID ("" for none).
func readHome(ctx context.Context, env Env, dir, sessionID string) home {
	h := home{bin: homeBin(), session: sessionID}
	var list capture.CachedList
	listKept := false
	if creds, err := env.Source().Credentials(); err == nil && creds.Organization != nil {
		h.signedIn = &signedIn{instance: creds.InstanceURL, organization: creds.Organization.Slug}
		list, listKept = capture.ReadCachedList(env.ConfigDir,
			signinName(creds.InstanceURL, creds.IngestURL, creds.Organization.Slug))
	}
	ctx, cancel := context.WithTimeout(ctx, gitWait)
	defer cancel()
	h.repository = readRepository(ctx, dir, list, listKept)
	h.uploads = countUploads(machineSessions(env))
	if sessionID != "" {
		if transcript, err := newestTranscript(env.ClaudeProjectsDir, sessionID); err == nil {
			if l, err := agenttask.Read(agenttask.File(transcript, sessionID)); err == nil {
				h.tasks = l.Tasks
			}
		}
	}
	h.dispatcher, _ = keptDispatcherURL(env.ConfigDir)
	return h
}

func homeBin() string {
	bin, err := os.Executable()
	if err != nil {
		return "solidtrace"
	}
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(bin, home+string(filepath.Separator)) {
		return "~" + bin[len(home):]
	}
	return bin
}

// readRepository finds the remote of the git repository of dir that the
// list captures, else gives its first remote ("origin" first).
func readRepository(ctx context.Context, dir string, list capture.CachedList, listKept bool) *repository {
	names, _, ok, err := capture.Remotes(ctx, dir)
	if err != nil || !ok || len(names) == 0 {
		return nil
	}
	r := &repository{name: names[0], listKept: listKept}
	for _, name := range names {
		if slices.ContainsFunc(list.Repositories, func(entry string) bool { return capture.Matches(entry, name) }) {
			r.name, r.captured = name, true
			break
		}
	}
	r.taskList = r.captured && slices.ContainsFunc(list.TaskListRepositories,
		func(entry string) bool { return capture.Matches(entry, r.name) })
	return r
}

func countUploads(sessions []session, err error) uploadCounts {
	c := uploadCounts{err: err}
	for _, s := range sessions {
		switch {
		case !s.ok:
			c.unchecked++
		case s.record.Status == capture.Uploaded:
			c.uploaded++
		case s.record.Status == capture.NotInList:
			c.notCaptured++
		default:
			c.failed++
		}
	}
	return c
}

// write writes the home view, with the next steps that its state gives.
func (h home) write(w io.Writer) {
	axi.Field(w, "bin", h.bin)
	axi.Field(w, "description", homeDescription)
	var help []string
	if h.signedIn == nil {
		axi.Field(w, "signed_in", "no")
		help = append(help, "Run the `solidtrace login` command that Console gives in Settings → Agent sessions → Capture setup")
	} else {
		axi.Field(w, "signed_in", fmt.Sprintf("%s (%s)", h.signedIn.instance, h.signedIn.organization))
	}

	r := h.repository
	switch {
	case r == nil:
		axi.Field(w, "repository", "none (this folder is not in a git repository with a remote)")
	case h.signedIn == nil:
		axi.Field(w, "repository", r.name)
	case !r.listKept:
		axi.Field(w, "repository", r.name+", not checked yet (no captured repositories list on this machine)")
	case !r.captured:
		axi.Field(w, "repository", r.name+", not captured")
		help = append(help, "Ask an Admin to add "+r.name+" in Console: Settings → Agent sessions, to capture its Agent sessions")
	case r.taskList:
		axi.Field(w, "repository", r.name+", captured, task list on")
	default:
		axi.Field(w, "repository", r.name+", captured, task list off")
	}

	u := h.uploads
	if u.err != nil {
		axi.Field(w, "uploads", "not known: "+u.err.Error())
	} else {
		text := fmt.Sprintf("%d uploaded, %d failed, %d not captured", u.uploaded, u.failed, u.notCaptured)
		if u.unchecked > 0 {
			text += fmt.Sprintf(", %d not checked yet", u.unchecked)
		}
		axi.Field(w, "uploads", text)
	}
	if u.failed > 0 {
		help = append(help, "Run `solidtrace capture status` to see why "+strconv.Itoa(u.failed)+" Agent sessions failed")
	}

	taskList := r != nil && r.taskList
	if h.session != "" && (taskList || len(h.tasks) > 0) {
		rows := make([][]string, len(h.tasks))
		for i, t := range h.tasks {
			rows[i] = []string{t.ID, t.State, t.Title}
		}
		axi.Table(w, "tasks", []string{"id", "state", "title"}, rows)
		help = append(help, "Run `solidtrace task add <title>` to add an Agent task")
	}

	if h.dispatcher != "" {
		axi.Field(w, "dispatcher", h.dispatcher)
		help = append(help, "Run `solidtrace runs list` to list the Runs of your Organization")
	}
	help = append(help, "Run `solidtrace --help` for the commands, and `solidtrace <command> --help` for one")
	axi.Help(w, help...)
}

// writeHomeView writes the home view of the current folder and of the
// Agent session that Claude Code names.
func writeHomeView(ctx context.Context, env Env) {
	dir := env.Dir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	readHome(ctx, env, dir, strings.TrimSpace(env.ClaudeSessionID)).write(env.Stdout)
}
