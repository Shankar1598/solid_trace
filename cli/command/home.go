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

const gitWait = 5 * time.Second

const openTaskLimit = 20

type home struct {
	bin        string
	signedIn   *signedIn
	signIns    []signInRow
	repository *repository
	uploads    *uploadCounts
	session    string
	tasks      []agenttask.Task
	dispatcher string
}

type signedIn struct {
	instance, organization string
}

// signInRow is one kept sign-in, or the dev environment's token.
type signInRow struct {
	organization, console string
	isDefault, signedIn   bool
}

type repository struct {
	name                         string
	listKept, captured, taskList bool
}

type uploadCounts struct {
	uploaded, failed, notCaptured, unchecked int
	err                                      error
}

func readHome(ctx context.Context, env Env, dir string) home {
	h := home{bin: homeBin()}
	var list capture.CachedList
	listKept := false
	file, _ := env.store().Read()
	if creds, err := env.Source().Credentials(); err == nil {
		row := signInRow{console: creds.InstanceURL, isDefault: true, signedIn: true}
		if creds.Organization != nil {
			row.organization = creds.Organization.Slug
			h.signedIn = &signedIn{instance: creds.InstanceURL, organization: creds.Organization.Slug}
			list, listKept = capture.ReadCachedList(env.ConfigDir,
				signinName(creds.InstanceURL, creds.IngestURL, creds.Organization.Slug))
		}
		h.signIns = append(h.signIns, row)
	} else if c, ok := file.SignIns[file.Default]; ok {
		h.signIns = append(h.signIns, signInRow{organization: file.Default, console: c.InstanceURL, isDefault: true,
			signedIn: c.SignedIn()})
	}
	for _, slug := range file.Slugs() {
		if len(h.signIns) == 0 || slug != h.signIns[0].organization {
			c := file.SignIns[slug]
			h.signIns = append(h.signIns, signInRow{organization: slug, console: c.InstanceURL, signedIn: c.SignedIn()})
		}
	}
	ctx, cancel := context.WithTimeout(ctx, gitWait)
	defer cancel()
	h.repository = readRepository(ctx, dir, list, listKept)
	h.dispatcher = list.DispatcherURL
	return h
}

// keepDefaultSignIn removes each sign-in but the default. The capture
// uploads the SessionStart context to the default Organization, so the
// context names no other sign-in.
func (h *home) keepDefaultSignIn() {
	h.signIns = slices.DeleteFunc(h.signIns, func(s signInRow) bool { return !s.isDefault })
}

func (h *home) readTasks(env Env, sessionID string) {
	h.session = sessionID
	if sessionID == "" {
		return
	}
	if transcript, err := newestTranscript(env.ClaudeProjectsDir, sessionID); err == nil {
		if l, err := agenttask.Read(agenttask.File(transcript, sessionID)); err == nil {
			h.tasks = l.Tasks
		}
	}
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

func (h home) write(w io.Writer) {
	axi.Field(w, "bin", h.bin)
	axi.Field(w, "description", homeDescription)
	var help []string
	if len(h.signIns) == 0 {
		axi.Field(w, "signed_in", "no")
	} else {
		rows := make([][]string, len(h.signIns))
		for i, s := range h.signIns {
			rows[i] = []string{s.organization, s.console, "no", "signed out"}
			if s.isDefault {
				rows[i][2] = "yes"
			}
			if s.signedIn {
				rows[i][3] = "signed in"
			}
		}
		axi.Table(w, "signed_in", []string{"organization", "console", "default", "state"}, rows)
	}
	if h.signedIn == nil {
		help = append(help, "Run the `solidtrace login` command that Console gives in Settings → Agent sessions → Capture setup")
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

	if u := h.uploads; u != nil {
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
	}

	taskList := r != nil && r.taskList
	if h.session != "" && (taskList || len(h.tasks) > 0) {
		if writeOpenTasks(w, h.tasks) {
			help = append(help, "Run `solidtrace task list` to list all the Agent tasks")
		}
		help = append(help, taskAddHelp)
	}

	if h.dispatcher != "" {
		axi.Field(w, "dispatcher", h.dispatcher)
		help = append(help, "Run `solidtrace runs list` to list the Runs of your Organization")
	}
	help = append(help, "Run `solidtrace --help` for the commands, and `solidtrace <command> --help` for one")
	axi.Help(w, help...)
}

func writeOpenTasks(w io.Writer, tasks []agenttask.Task) (notListed bool) {
	var open []agenttask.Task
	done, dropped := 0, 0
	for _, t := range tasks {
		switch t.State {
		case agenttask.Done:
			done++
		case agenttask.Dropped:
			dropped++
		default:
			open = append(open, t)
		}
	}
	more := max(0, len(open)-openTaskLimit)
	writeTasks(w, open[:len(open)-more])
	if more > 0 {
		axi.Field(w, "tasks_not_listed", strconv.Itoa(more)+" open")
	}
	if done+dropped > 0 {
		axi.Field(w, "tasks_closed", fmt.Sprintf("%d done, %d dropped", done, dropped))
	}
	return more > 0 || done+dropped > 0
}

func writeHomeView(ctx context.Context, env Env) {
	env.Org = ""
	dir := env.Dir
	if dir == "" {
		dir, _ = os.Getwd()
	}
	h := readHome(ctx, env, dir)
	uploads := countUploads(machineSessions(env))
	h.uploads = &uploads
	h.readTasks(env, strings.TrimSpace(env.ClaudeSessionID))
	h.write(env.Stdout)
}
